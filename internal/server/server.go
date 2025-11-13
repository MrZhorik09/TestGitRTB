package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/antifraud"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/auction"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/billing"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/config"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/dsp"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/dspmanager"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/geoip"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/iprep"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/openrtb"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/payment"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/storage"
)

// ---- tiny gif 1x1 ----
var onePxGif = []byte{0x47, 0x49, 0x46, 0x38, 0x39, 0x61, 0x01, 0x00, 0x01, 0x00, 0x80, 0x00, 0x00, 0x00, 0x00, 0x00, 0xff, 0xff, 0xff, 0x21, 0xf9, 0x04, 0x01, 0x00, 0x00, 0x00, 0x00, 0x2c, 0x00, 0x00, 0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0x02, 0x02, 0x44, 0x01, 0x00, 0x3b}

func clientIP(r *http.Request) string {
	if xf := r.Header.Get("X-Forwarded-For"); xf != "" {
		parts := strings.Split(xf, ",")
		return strings.TrimSpace(parts[0])
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if host == "" {
		return r.RemoteAddr
	}
	return host
}

func osFromUA(ua string) string {
	l := strings.ToLower(ua)
	switch {
	case strings.Contains(l, "android"):
		return "Android"
	case strings.Contains(l, "iphone"), strings.Contains(l, "ipad"), strings.Contains(l, "ios"):
		return "iOS"
	case strings.Contains(l, "windows"):
		return "Windows"
	case strings.Contains(l, "mac os"), strings.Contains(l, "macintosh"):
		return "macOS"
	case strings.Contains(l, "linux"):
		return "Linux"
	default:
		return "Other"
	}
}
func ageVerified(r *http.Request) bool {
	c, err := r.Cookie("age_verified")
	return err == nil && c.Value == "1"
}

func setAgeCookie(w http.ResponseWriter, days int) {
	maxAge := days * 24 * 3600
	http.SetCookie(w, &http.Cookie{
		Name:     "age_verified",
		Value:    "1",
		Path:     "/",
		MaxAge:   maxAge,
		SameSite: http.SameSiteLaxMode,
	})
}

func randNonce(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	return hex.EncodeToString(b)
}

func Run(cfg *config.Config) error {

	// Redis
	rdb := redis.NewClient(&redis.Options{
		Addr:     cfg.Redis.Addr,
		DB:       cfg.Redis.DB,
		Password: cfg.Redis.Password,
	})
	defer rdb.Close()

	// ClickHouse storage (опционально)
	var chStore *storage.ClickHouseStorage
	var billingTracker *billing.Tracker
	if cfg.ClickHouse.Enabled {
		batchSize := cfg.ClickHouse.BatchSize
		if batchSize <= 0 {
			batchSize = 1000 // по умолчанию
		}
		flushInterval := time.Duration(cfg.ClickHouse.FlushInterval) * time.Second
		if flushInterval <= 0 {
			flushInterval = 5 * time.Second
		}

		var err error
		chStore, err = storage.NewClickHouseStorage(
			cfg.ClickHouse.Addr,
			cfg.ClickHouse.User,
			cfg.ClickHouse.Password,
			cfg.ClickHouse.Database,
			batchSize,
			flushInterval,
		)
		if err != nil {
			log.Printf("WARNING: clickhouse storage init failed: %v", err)
		} else {
			defer chStore.Close()

			// Инициализируем billing tracker
			billingTracker = billing.NewTracker(rdb, chStore.GetConn())
			log.Printf("Billing tracker initialized successfully")

			// Регистрируем HTTP handlers для биллинга
			billingTracker.RegisterHTTPHandlers(http.DefaultServeMux)
			log.Printf("Billing API handlers registered")
		}
	}

	// GeoIP
	geoSvc, err := geoip.NewGeoIPService(cfg.Data.GeoIPDB)
	if err != nil {
		return fmt.Errorf("geoip open: %w", err)
	}
	defer geoSvc.Close()

	// Anonymous IP db
	repSvc, err := iprep.New(cfg.Data.AnonymousIPDB)
	if err != nil {
		return fmt.Errorf("anonymous-ip open: %w", err)
	}
	defer repSvc.Close()

	// AF
	af := antifraud.New(
		rdb,
		cfg.AntiFraud.IPRatePerMinute,
		cfg.AntiFraud.BlockBotUA,
		repSvc,
		cfg.AntiFraud.BlockAnonymousIP,
	)

	// DSP Manager - динамическое управление DSP
	ctx := context.Background()
	dspMgr, err := dspmanager.NewDSPManager(
		ctx,
		rdb,
		cfg.ClickHouse.Addr,
		cfg.ClickHouse.User,
		cfg.ClickHouse.Password,
		cfg.ClickHouse.Database,
	)
	if err != nil {
		log.Printf("WARNING: DSP manager init failed: %v. Using config DSPs only.", err)
		// Продолжаем работу с DSP из конфига
	} else {
		defer dspMgr.Close()

		// Импортируем DSP из конфига (для первого запуска)
		if len(cfg.DSP) > 0 {
			log.Printf("Importing %d DSPs from config...", len(cfg.DSP))
			if err := dspMgr.ImportFromConfig(cfg.DSP); err != nil {
				log.Printf("WARNING: Failed to import config DSPs: %v", err)
			}
		}

		// Регистрируем HTTP handlers для управления DSP напрямую
		log.Printf("Registering DSP management HTTP handlers...")
		dspMgr.RegisterHandlers(http.DefaultServeMux)
		log.Printf("DSP management handlers registered successfully")
	}

	// Payment system - Robokassa integration
	var paymentHandler *payment.PaymentHandler
	if cfg.Robokassa.Enabled && chStore != nil && billingTracker != nil {
		log.Printf("Initializing Robokassa payment integration...")
		robokassaClient := payment.NewRobokassaClient(
			cfg.Robokassa.MerchantLogin,
			cfg.Robokassa.Password1,
			cfg.Robokassa.Password2,
			cfg.Robokassa.TestMode,
			rdb,
			chStore.GetConn(),
		)

		paymentHandler = payment.NewPaymentHandler(robokassaClient, billingTracker)

		// Регистрируем HTTP handlers для платежей
		http.HandleFunc("/payment/create", paymentHandler.HandleCreatePayment)
		http.HandleFunc("/payment/robokassa/result", paymentHandler.HandleRobokassaResult)
		http.HandleFunc("/payment/robokassa/success", paymentHandler.HandleRobokassaSuccess)
		http.HandleFunc("/payment/robokassa/fail", paymentHandler.HandleRobokassaFail)
		http.HandleFunc("/payment/info", paymentHandler.HandleGetPayment)
		http.HandleFunc("/payment/stats/daily", paymentHandler.HandleGetDailyStats)

		log.Printf("Robokassa payment handlers registered successfully")
		log.Printf("  - POST /payment/create - create payment link")
		log.Printf("  - POST /payment/robokassa/result - callback from Robokassa")
		log.Printf("  - GET  /payment/robokassa/success - user redirect after success")
		log.Printf("  - GET  /payment/robokassa/fail - user redirect after fail")
		log.Printf("  - GET  /payment/info?invoice_id=XXX - get payment info")
		log.Printf("  - GET  /payment/stats/daily?date=YYYY-MM-DD - daily stats")
	} else {
		if !cfg.Robokassa.Enabled {
			log.Printf("Robokassa payment integration disabled in config")
		} else if chStore == nil {
			log.Printf("WARNING: Robokassa disabled - ClickHouse storage required")
		} else if billingTracker == nil {
			log.Printf("WARNING: Robokassa disabled - Billing tracker required")
		}
	}

	allow := map[string]bool{}
	for _, c := range cfg.Server.AllowCurrencies {
		allow[strings.ToUpper(c)] = true
	}
	if !allow[strings.ToUpper(cfg.Server.BaseCurrency)] {
		allow[strings.ToUpper(cfg.Server.BaseCurrency)] = true
	}

	// лог-функция с флагом
	logOn := cfg.Server.LogBids
	logf := func(format string, args ...any) {
		if logOn {
			log.Printf(format, args...)
		}
	}

	// /bid
	http.HandleFunc("/bid", func(w http.ResponseWriter, r *http.Request) {
		startTime := time.Now()
		if r.Method != http.MethodPost {
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), time.Duration(cfg.Server.RequestTimeoutMs)*time.Millisecond)
		defer cancel()

		// QPS счётчик на 1с (async)
		go func() {
			rdb.Incr(context.Background(), "STAT:QPS")
			rdb.Expire(context.Background(), "STAT:QPS", time.Second)
		}()

		ip := clientIP(r)
		ua := r.UserAgent()
		osName := osFromUA(ua)

		ok, reason := af.Allow(ctx, ip, ua)
		if !ok {
			logf("AF block ip=%s reason=%s", ip, reason)
			// Логируем заблокированный аукцион в ClickHouse
			if chStore != nil {
				go chStore.AddAuctionEvent(storage.AuctionEvent{
					AuctionTime:      startTime,
					DeviceIP:         ip,
					OS:               osName,
					AntifraudBlocked: true,
					AntifraudReason:  reason,
				})
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}

		var req openrtb.OpenRTBRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		_ = r.Body.Close()

		// страна из Device.IP/IPv6, fallback — пусто (async GeoIP lookup)
		country := ""
		countryCh := make(chan string, 1)
		go func() {
			defer close(countryCh)
			if req.Device != nil {
				if v := req.Device.IP; v != "" {
					if c, _ := geoSvc.GetCountryISO(v); c != "" {
						countryCh <- c
						return
					}
				} else if v := req.Device.IPv6; v != "" {
					if c, _ := geoSvc.GetCountryISO(v); c != "" {
						countryCh <- c
						return
					}
				}
			}
			countryCh <- ""
		}()

		// фильтр по OS из глобального dsp_filters.os
		if len(cfg.DSPFilters.OS) > 0 {
			allowedOS := false
			for _, o := range cfg.DSPFilters.OS {
				if strings.EqualFold(o, osName) {
					allowedOS = true
					break
				}
			}
			if !allowedOS {
				logf("drop by OS filter os=%s", osName)
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}

		// лог входящего запроса
		var impIDs []string
		for _, im := range req.Imp {
			impIDs = append(impIDs, im.ID)
		}
		logf("bid.in ip=%s ua=%s country=%s req_id=%s imp=%v", ip, ua, country, req.ID, impIDs)

		// используем первый imp как основной (частый кейс)
		imp := openrtb.Impression{}
		if len(req.Imp) > 0 {
			imp = req.Imp[0]
		}

		// вызовы DSP - используем динамический список если доступен
		raw, _ := json.Marshal(req)
		var activeDSPs []config.DSPConfig
		if dspMgr != nil {
			activeDSPs = dspMgr.GetActiveDSPs()
		} else {
			activeDSPs = cfg.DSP
		}
		results := dsp.SendBids(ctx, raw, activeDSPs)

		// получаем country из goroutine
		country = <-countryCh

		// лог ответов DSP (async)
		if logOn {
			go func() {
				for _, res := range results {
					if res.Err != nil {
						logf("dsp.err name=%s err=%v", res.DSP.Name, res.Err)
						continue
					}
					var price float64
					var bidid string
					if len(res.BidResp.SeatBid) > 0 && len(res.BidResp.SeatBid[0].Bid) > 0 {
						price = res.BidResp.SeatBid[0].Bid[0].Price
						bidid = res.BidResp.BidID
					}
					logf("dsp.ok name=%s cur=%s price=%.4f bidid=%s", res.DSP.Name, res.BidResp.Cur, price, bidid)
				}
			}()
		}

		// Логируем ответы DSP в ClickHouse (async)
		if chStore != nil {
			// Копируем данные для замыкания
			impID := imp.ID
			bidFloor := imp.BidFloor
			deviceIP := ip
			countryCode := country
			osType := osName
			requestID := req.ID

			go func() {
				for _, res := range results {
					errStr := ""
					if res.Err != nil {
						errStr = res.Err.Error()
					}
					var price float64
					var bidid, creativeID string
					if len(res.BidResp.SeatBid) > 0 && len(res.BidResp.SeatBid[0].Bid) > 0 {
						price = res.BidResp.SeatBid[0].Bid[0].Price
						bidid = res.BidResp.BidID
						creativeID = res.BidResp.SeatBid[0].Bid[0].ID
					}
					chStore.AddDSPResponse(storage.DSPResponse{
						ResponseTime: time.Now(),
						RequestID:    requestID,
						DSPName:      res.DSP.Name,
						DSPEndpoint:  res.DSP.Endpoint,
						Price:        price,
						Currency:     res.BidResp.Cur,
						CreativeID:   creativeID,
						BidID:        bidid,
						LatencyMs:    0, // TODO: добавить замер латентности
						Error:        errStr,
						Won:          false, // обновится позже при победе
					})

					// Логируем историю ставки
					lossReason := ""
					if res.Err != nil {
						lossReason = "error: " + errStr
					} else if price <= 0 {
						lossReason = "no_bid"
					}

					chStore.AddBidHistory(storage.BidHistory{
						BidTime:      time.Now(),
						RequestID:    requestID,
						ImpID:        impID,
						DSPName:      res.DSP.Name,
						DSPEndpoint:  res.DSP.Endpoint,
						BidID:        bidid,
						BidPrice:     price,
						Currency:     res.BidResp.Cur,
						CreativeID:   creativeID,
						BidFloor:     bidFloor,
						Won:          false, // обновится при определении победителя
						LossReason:   lossReason,
						ErrorMessage: errStr,
						DeviceIP:     deviceIP,
						Country:      countryCode,
						OS:           osType,
					})
				}
			}()
		}

		// second-price + фильтры валют/bidfloor
		winBid, winner := auction.FindWinnerSecondPrice(
			convertDSP(results), imp, cfg.Server.BaseCurrency, cfg.Server.FXRates, allow,
		)

		// Логируем участников аукциона (DSP)
		if chStore != nil {
			go func() {
				for _, res := range results {
					statusCode := int16(200)
					healthStatus := "healthy"
					errMsg := ""

					if res.Err != nil {
						statusCode = 500
						healthStatus = "error"
						errMsg = res.Err.Error()
					} else if len(res.BidResp.SeatBid) == 0 {
						statusCode = 204
						healthStatus = "no_bid"
					}

					chStore.AddParticipantLog(storage.ParticipantLog{
						LogTime:         time.Now(),
						ParticipantType: "DSP",
						ParticipantID:   res.DSP.Endpoint,
						ParticipantName: res.DSP.Name,
						ActionType:      "bid_response",
						RequestID:       req.ID,
						StatusCode:      statusCode,
						ErrorMessage:    errMsg,
						HealthStatus:    healthStatus,
					})
				}
			}()
		}

		// Логируем аукцион в ClickHouse
		if chStore != nil {
			var siteDomain string
			if req.Site != nil {
				siteDomain = req.Site.Domain
			}
				var w, h int32
			// Banner dimensions are not tracked in current implementation
			w = 0
			h = 0
			go chStore.AddAuctionEvent(storage.AuctionEvent{
				AuctionTime:      startTime,
				RequestID:        req.ID,
				SSPID:            req.App.ID, // или req.Site.ID
				SiteDomain:       siteDomain,
				DeviceIP:         ip,
				Country:          country,
				OS:               osName,
				BidFloor:         imp.BidFloor,
				BannerWidth:      w,
				BannerHeight:     h,
				WinnerDSP:        winner,
				WinnerPrice:      winBid.Price,
				Currency:         cfg.Server.BaseCurrency,
				DSPCount:         int8(len(results)),
				ResponseTimeMs:   int32(time.Since(startTime).Milliseconds()),
				AntifraudBlocked: false,
				AntifraudReason:  "",
			})
		}

		if winner == "" || winBid.Price <= 0 {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		// Детальное логирование выигрыша в аукционе
		if chStore != nil {
			var siteDomain string
			if req.Site != nil {
				siteDomain = req.Site.Domain
			}

			// Расчёт финансовых показателей
			// SSP Cost = BidFloor (сколько мы платим SSP)
			// DSP Revenue = WinnerPrice (сколько получаем от DSP)
			// Margin = Revenue - Cost
			sspCost := imp.BidFloor
			if sspCost <= 0 {
				sspCost = winBid.Price * 0.7 // Если floor не задан, предполагаем 70% от winning price
			}
			dspRevenue := winBid.Price
			margin := dspRevenue - sspCost
			marginPercent := 0.0
			if dspRevenue > 0 {
				marginPercent = (margin / dspRevenue) * 100
			}

			go chStore.AddWinLog(storage.WinLog{
				WinTime:           time.Now(),
				RequestID:         req.ID,
				AuctionID:         req.ID,
				WinnerDSP:         winner,
				WinnerBidID:       winBid.ID,
				WinnerPrice:       winBid.Price,
				Currency:          cfg.Server.BaseCurrency,
				BidFloor:          imp.BidFloor,
				SecondPrice:       winBid.Price, // second-price уже применён в аукционе
				TotalBidders:      int8(len(results)),
				ImpID:             winBid.ImpID,
				CreativeID:        winBid.ID,
				RevenueUSD:        dspRevenue,
				CostUSD:           sspCost,
				MarginUSD:         margin,
				DeviceIP:          ip,
				UserAgent:         ua,
				Country:           country,
				OS:                osName,
				SSPID:             req.App.ID,
				SiteDomain:        siteDomain,
				AuctionDurationMs: int32(time.Since(startTime).Milliseconds()),
			})

			// Записываем финансовые данные через billing tracker
			if billingTracker != nil {
				sspName := req.App.ID
				if req.Site != nil && req.Site.Domain != "" {
					sspName = req.Site.Domain
				}

				auctionFinancials := &billing.AuctionFinancials{
					RequestID:     req.ID,
					ImpID:         winBid.ImpID,
					Timestamp:     startTime,
					SSPName:       sspName,
					SSPFloorUSD:   sspCost,
					SSPCurrency:   cfg.Server.BaseCurrency,
					DSPName:       winner,
					DSPBidUSD:     dspRevenue,
					DSPCurrency:   cfg.Server.BaseCurrency,
					BidID:         winBid.ID,
					CreativeID:    winBid.ID,
					RevenueUSD:    dspRevenue,
					CostUSD:       sspCost,
					MarginUSD:     margin,
					MarginPercent: marginPercent,
					Country:       country,
					DeviceIP:      ip,
					WinConfirmed:  false, // Будет подтверждено через /win
				}

				go func() {
					if err := billingTracker.RecordAuction(context.Background(), auctionFinancials); err != nil {
						log.Printf("ERROR: Failed to record auction financials: %v", err)
					}
				}()
			}
		}

		// wrap creative + NURL proxy
		winBid.AdM = wrapCreative(winBid.AdM, winner, winBid.ImpID, cfg.Server.PublicBaseURL, logf)
		if winBid.NURL != "" {
			enc := base64.URLEncoding.EncodeToString([]byte(winBid.NURL))
			// Добавляем req_id для подтверждения платежа
			winBid.NURL = fmt.Sprintf("%s/win?dsp=%s&impid=%s&req_id=%s&orig=%s",
				strings.TrimRight(cfg.Server.PublicBaseURL, "/"), winner, winBid.ImpID, req.ID, enc)
		}

		resp := openrtb.BidResponse{
			ID: req.ID,
			SeatBid: []openrtb.SeatBid{{
				Seat: winner,
				Bid:  []openrtb.Bid{winBid},
			}},
			Cur: cfg.Server.BaseCurrency, // цена отдана уже в базовой валюте (USD)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	})

	// /imp — учёт показов с TTL
	http.HandleFunc("/imp", func(w http.ResponseWriter, r *http.Request) {
		dsp := r.URL.Query().Get("dsp")
		imp := r.URL.Query().Get("impid")
		key := "IMP:" + dsp + ":" + imp
		cnt := rdb.Incr(r.Context(), key)
		if cfg.Redis.TTL.ImpTTL > 0 {
			rdb.Expire(r.Context(), key, time.Duration(cfg.Redis.TTL.ImpTTL)*time.Second)
		}
		logf("track.imp dsp=%s imp=%s cnt=%v", dsp, imp, cnt.Val())

		// Логируем просмотр в ClickHouse
		if chStore != nil {
			ip := clientIP(r)
			ua := r.UserAgent()
			go chStore.AddUserEvent(storage.UserEvent{
				EventTime: time.Now(),
				UserID:    "", // можно извлечь из куки
				EventType: "view",
				IP:        ip,
				UserAgent: ua,
				Country:   "",
				OS:        osFromUA(ua),
				DSPName:   dsp,
				ImpID:     imp,
			})
		}

		w.Header().Set("Content-Type", "image/gif")
		w.Write(onePxGif)
	})


	// /win — прокси win-notice (без TTL, как событие) + подтверждение платежа
	http.HandleFunc("/win", func(w http.ResponseWriter, r *http.Request) {
		dsp := r.URL.Query().Get("dsp")
		imp := r.URL.Query().Get("impid")
		origB64 := r.URL.Query().Get("orig")
		requestID := r.URL.Query().Get("req_id") // Добавляем request_id для подтверждения платежа

		if dsp == "" || origB64 == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		ctx := r.Context()

		// Fix: добавляем TTL для предотвращения memory leak
		pipe := rdb.Pipeline()
		pipe.Incr(ctx, "WIN:"+dsp+":"+imp)
		pipe.Expire(ctx, "WIN:"+dsp+":"+imp, 24*time.Hour)
		if _, err := pipe.Exec(ctx); err != nil {
			log.Printf("ERROR: redis pipeline WIN: %v", err)
		}

		// Логируем выигрыш в ClickHouse
		if chStore != nil {
			ip := clientIP(r)
			ua := r.UserAgent()
			go chStore.AddWinLog(storage.WinLog{
				WinTime:           time.Now(),
				ImpID:             imp,
				WinnerDSP:         dsp,
				DeviceIP:          ip,
				UserAgent:         ua,
				OS:                osFromUA(ua),
				ImpressionTracked: true,
			})
		}

		// ВАЖНО: Подтверждаем платёж через billing tracker
		if billingTracker != nil && requestID != "" {
			go func() {
				if err := billingTracker.HandleWinNotice(requestID, imp, dsp); err != nil {
					log.Printf("ERROR: Failed to confirm win payment: request_id=%s imp=%s dsp=%s err=%v",
						requestID, imp, dsp, err)
				} else {
					logf("billing.win.confirmed request_id=%s dsp=%s imp=%s", requestID, dsp, imp)
				}
			}()
		}

		logf("track.win dsp=%s imp=%s request_id=%s", dsp, imp, requestID)

		origURL, _ := base64.URLEncoding.DecodeString(origB64)
		go http.Get(string(origURL)) // fire-and-forget
		w.Header().Set("Content-Type", "image/gif")
		w.Write(onePxGif)
	})

	// /usersync — сохраняем сопоставление uid<->ext_uid по DSP
	http.HandleFunc("/usersync", func(w http.ResponseWriter, r *http.Request) {
		type in struct{ UID, DSP, ExtUID string }
		var p in
		if r.Method == http.MethodPost {
			if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
				http.Error(w, "bad json", http.StatusBadRequest)
				return
			}
		} else {
			p.UID = r.URL.Query().Get("uid")
			p.DSP = r.URL.Query().Get("dsp")
			p.ExtUID = r.URL.Query().Get("ext_uid")
		}
		if p.UID == "" || p.DSP == "" || p.ExtUID == "" {
			http.Error(w, "missing uid/dsp/ext_uid", http.StatusBadRequest)
			return
		}
		key := fmt.Sprintf("SYNC:%s:%s", p.UID, p.DSP)
		if err := rdb.Set(r.Context(), key, p.ExtUID, 30*24*time.Hour).Err(); err != nil {
			http.Error(w, "redis error", http.StatusInternalServerError)
			return
		}

		// Логируем синхронизацию пользователя в ClickHouse
		if chStore != nil {
			ip := clientIP(r)
			ua := r.UserAgent()
			go chStore.AddUserEvent(storage.UserEvent{
				EventTime: time.Now(),
				UserID:    p.UID,
				EventType: "sync",
				IP:        ip,
				UserAgent: ua,
				Country:   "",
				OS:        osFromUA(ua),
				DSPName:   p.DSP,
			})
		}

		_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok"})
	})

	// /admin/ui — веб-интерфейс для управления DSP
	http.HandleFunc("/admin/ui", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "dsp-admin.html")
	})

	// /metrics — Prometheus метрики из ClickHouse
	http.HandleFunc("/metrics", MetricsHandler(chStore))

	// /debug/status — лёгкий срез метрик Redis/AF
	http.HandleFunc("/debug/status", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		dbsize, _ := rdb.DBSize(ctx).Result()
		qps, _ := rdb.Get(ctx, "STAT:QPS").Int64()

		// берём ограниченно TTL по AF-ключам
		type kttl struct {
			Key string
			TTL int64
		}
		var ttls []kttl
		iter := rdb.Scan(ctx, 0, "AF:IP:*", 100).Iterator()
		for iter.Next(ctx) {
			key := iter.Val()
			ttl, _ := rdb.TTL(ctx, key).Result()
			ttls = append(ttls, kttl{Key: key, TTL: int64(ttl.Seconds())})
		}
		activeDSPCount := len(cfg.DSP)
		if dspMgr != nil {
			activeDSPCount = len(dspMgr.GetActiveDSPs())
		}

		_ = json.NewEncoder(w).Encode(map[string]any{
			"redis_dbsize":          dbsize,
			"qps_last_1s":           qps,
			"active_dsp_configured": activeDSPCount,
			"af_ip_ttls":            ttls,
		})
	})

	addr := cfg.Server.Addr
	if addr == "" {
		addr = ":8080"
	}
	// /clk — вход клика: либо гейт, либо пролет в креатив (если уже верифицирован)
	http.HandleFunc("/clk", func(w http.ResponseWriter, r *http.Request) {
		dsp := r.URL.Query().Get("dsp")
		imp := r.URL.Query().Get("impid")
		enc := r.URL.Query().Get("orig")
		dstBytes, _ := base64.URLEncoding.DecodeString(enc)
		dst := string(dstBytes)

		ctx := r.Context()

		// Логируем попытку (pre-click)
		if dsp != "" && imp != "" {
			rdb.Incr(ctx, "CLK_ATTEMPT:"+dsp+":"+imp)
			rdb.Expire(ctx, "CLK_ATTEMPT:"+dsp+":"+imp, time.Duration(cfg.Redis.TTL.ClkTTL)*time.Second)
		}

		// Если включён age-gate и нет куки — уводим на страницу 18+
		if cfg.Server.Age.Enabled && !ageVerified(r) {
			type payload struct {
				Dst string `json:"dst"`
				DSP string `json:"dsp"`
				Imp string `json:"imp"`
			}
			nonce := randNonce(16)
			if nonce == "" {
				http.Error(w, "nonce error", http.StatusInternalServerError)
				return
			}
			b, _ := json.Marshal(payload{Dst: dst, DSP: dsp, Imp: imp})
			key := "AGE:N:" + nonce
			rdb.Set(ctx, key, string(b), 15*time.Minute)

			// Учтём просмотр age-страницы будущий (пока только лог)
			logf("age.gate redirect dsp=%s imp=%s nonce=%s", dsp, imp, nonce)
			http.Redirect(w, r, "/age?nonce="+nonce, http.StatusFound)
			return
		}

		// Иначе — возраст подтверждён, считаем «чистый» клик и редиректим
		if dsp != "" && imp != "" {
			rdb.Incr(ctx, "CLK:"+dsp+":"+imp)
			rdb.Expire(ctx, "CLK:"+dsp+":"+imp, time.Duration(cfg.Redis.TTL.ClkTTL)*time.Second)
		}

		// Логируем клик в ClickHouse
		if chStore != nil && dsp != "" && imp != "" {
			ip := clientIP(r)
			ua := r.UserAgent()
			go chStore.AddUserEvent(storage.UserEvent{
				EventTime: time.Now(),
				UserID:    "", // можно извлечь из куки
				EventType: "click",
				IP:        ip,
				UserAgent: ua,
				Country:   "",
				OS:        osFromUA(ua),
				DSPName:   dsp,
				ImpID:     imp,
			})
		}

		logf("track.clk dsp=%s imp=%s url=%s (verified=%v)", dsp, imp, dst, true)
		http.Redirect(w, r, dst, http.StatusFound)
	})
	// /age — страница подтверждения возраста
	http.HandleFunc("/age", func(w http.ResponseWriter, r *http.Request) {
		nonce := r.URL.Query().Get("nonce")
		if nonce == "" {
			http.Error(w, "missing nonce", http.StatusBadRequest)
			return
		}
		// Лёгкая метрика просмотров (с TTL по часам)
		hour := time.Now().Format("2006010215") // YYYYMMDDHH
		pipe := rdb.Pipeline()
		pipe.Incr(r.Context(), "AGE:VIEW:"+hour)
		pipe.Expire(r.Context(), "AGE:VIEW:"+hour, 48*time.Hour)
		pipe.Exec(r.Context())
		w.Header().Set("Content-Type", "text/html; charset=utf-8")

		minAge := cfg.Server.Age.MinAge
		if minAge <= 0 {
			minAge = 18
		}

		fmt.Fprintf(w, `<!doctype html>
<html>
<head>
  <meta charset="utf-8">
  <title>Age verification</title>
  <meta name="viewport" content="width=device-width,initial-scale=1">
  <style>
    body{font-family:system-ui,-apple-system,Segoe UI,Roboto,Arial,sans-serif;display:flex;align-items:center;justify-content:center;height:100vh;margin:0;background:#0f1115;color:#eaecef}
    .card{background:#171a21;padding:28px 24px;border-radius:16px;box-shadow:0 8px 30px rgba(0,0,0,.35);max-width:420px;text-align:center}
    h1{font-size:20px;margin:0 0 10px}
    p{opacity:.85;margin:0 0 16px}
    .btns{display:flex;gap:12px;justify-content:center;margin-top:8px}
    a.btn{display:inline-block;padding:10px 16px;border-radius:10px;text-decoration:none;color:#111;font-weight:600;background:#eaecef}
    a.btn.alt{background:#353b48;color:#eaecef}
    small{opacity:.65}
  </style>
</head>
<body>
  <div class="card">
    <h1>Are you %d or older?</h1>
    <p>This content is intended for adults only.</p>
    <div class="btns">
      <a class="btn" href="/age/ok?nonce=%s">Yes, I am</a>
      <a class="btn alt" href="/age/no?nonce=%s">No</a>
    </div>
    <p><small>By continuing you confirm you meet the minimum age requirement.</small></p>
  </div>
</body>
</html>`, minAge, nonce, nonce)
	})
	// /age/ok — ставим cookie и пускаем дальше (учитываем «чистый» клик)
	http.HandleFunc("/age/ok", func(w http.ResponseWriter, r *http.Request) {
		nonce := r.URL.Query().Get("nonce")
		if nonce == "" {
			http.Error(w, "missing nonce", http.StatusBadRequest)
			return
		}

		key := "AGE:N:" + nonce
		ctx := r.Context()
		raw, err := rdb.Get(ctx, key).Result()
		if err != nil || raw == "" {
			http.Error(w, "expired", http.StatusGone)
			return
		}
		_ = rdb.Del(ctx, key)

		var p struct {
			Dst string `json:"dst"`
			DSP string `json:"dsp"`
			Imp string `json:"imp"`
		}
		_ = json.Unmarshal([]byte(raw), &p)

		// Cookie «age_verified=1» на RememberDays
		days := cfg.Server.Age.RememberDays
		if days <= 0 {
			days = 30
		}
		setAgeCookie(w, days)

		// «Чистый» клик после возрастной проверки
		if p.DSP != "" && p.Imp != "" {
			hour := time.Now().Format("2006010215")
			pipe := rdb.Pipeline()
			pipe.Incr(ctx, "AGE:YES:"+hour)
			pipe.Expire(ctx, "AGE:YES:"+hour, 48*time.Hour)
			pipe.Incr(ctx, "CLK:"+p.DSP+":"+p.Imp)
			pipe.Expire(ctx, "CLK:"+p.DSP+":"+p.Imp, time.Duration(cfg.Redis.TTL.ClkTTL)*time.Second)
			if _, err := pipe.Exec(ctx); err != nil {
				log.Printf("ERROR: redis pipeline AGE:YES: %v", err)
			}
		}
		logf("age.ok dsp=%s imp=%s redirect=%s", p.DSP, p.Imp, p.Dst)
		http.Redirect(w, r, p.Dst, http.StatusFound)
	})

	// /age/no — блокируем доступ
	http.HandleFunc("/age/no", func(w http.ResponseWriter, r *http.Request) {
		nonce := r.URL.Query().Get("nonce")
		if nonce != "" {
			// удалим сохранённую цель, чтобы ключ не висел
			rdb.Del(r.Context(), "AGE:N:"+nonce)
		}
		hour := time.Now().Format("2006010215")
		pipe := rdb.Pipeline()
		pipe.Incr(r.Context(), "AGE:NO:"+hour)
		pipe.Expire(r.Context(), "AGE:NO:"+hour, 48*time.Hour)
		pipe.Exec(r.Context())
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html>
<html><head><meta charset="utf-8"><title>Access denied</title>
<meta name="viewport" content="width=device-width,initial-scale=1">
<style>body{font-family:system-ui,-apple-system,Segoe UI,Roboto,Arial,sans-serif;display:flex;align-items:center;justify-content:center;height:100vh;background:#0f1115;color:#eaecef} .box{background:#171a21;padding:24px 20px;border-radius:14px;max-width:420px;text-align:center}</style>
</head><body><div class="box">
<h1>Access denied</h1>
<p>This content is available only for users who meet the minimum age requirement.</p>
</div></body></html>`)
	})
	log.Printf("RTB exchange listening on %s", addr)
	return http.ListenAndServe(addr, nil)
}

func convertDSP(in []dsp.DSPResult) []openrtb.DSPResult {
	out := make([]openrtb.DSPResult, 0, len(in))
	for _, d := range in {
		out = append(out, openrtb.DSPResult{
			DSP:     openrtb.DSPConfig{Name: d.DSP.Name, Endpoint: d.DSP.Endpoint},
			BidResp: d.BidResp,
			Err:     d.Err,
		})
	}
	return out
}

// wrapCreative вставляет /imp-пиксель и переписывает первую ссылку через /clk.
// Пишет логи через logf.
func wrapCreative(adm, dspName, impid, base string, logf func(string, ...any)) string {
	if adm == "" {
		return adm
	}
	base = strings.TrimRight(base, "/")
	impURL := fmt.Sprintf(`%s/imp?dsp=%s&impid=%s`, base, dspName, impid)
	logf("wrap.imp url=%s", impURL)

	// <img> пиксель
	if strings.Contains(strings.ToLower(adm), "</body>") {
		adm = regexp.MustCompile(`(?i)</body>`).
			ReplaceAllString(adm, fmt.Sprintf(`<img src="%s" style="display:none" /></body>`, impURL))
	} else {
		adm += fmt.Sprintf(`<img src="%s" style="display:none" />`, impURL)
	}

	// переписываем первый href
	hrefRe := regexp.MustCompile(`href="([^"]+)"`)
	first := true
	adm = hrefRe.ReplaceAllStringFunc(adm, func(in string) string {
		if !first {
			return in
		}
		first = false
		m := hrefRe.FindStringSubmatch(in)
		if len(m) < 2 {
			return in
		}
		enc := base64.URLEncoding.EncodeToString([]byte(m[1]))
		clk := fmt.Sprintf(`href="%s/clk?dsp=%s&impid=%s&orig=%s"`, base, dspName, impid, enc)
		logf("wrap.clk redirect=%s", clk)
		return clk
	})

	return adm
}
