package server

import (
	"context"
	"encoding/base64"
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
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/config"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/dsp"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/geoip"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/iprep"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/openrtb"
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

func Run(cfg *config.Config) error {
	// Redis
	rdb := redis.NewClient(&redis.Options{
		Addr:     cfg.Redis.Addr,
		DB:       cfg.Redis.DB,
		Password: cfg.Redis.Password,
	})
	defer rdb.Close()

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

		// вызовы DSP
		raw, _ := json.Marshal(req)
		results := dsp.SendBids(ctx, raw, cfg.DSP)
		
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

		// используем первый imp как основной (частый кейс)
		imp := openrtb.Impression{}
		if len(req.Imp) > 0 {
			imp = req.Imp[0]
		}

		// second-price + фильтры валют/bidfloor
		winBid, winner := auction.FindWinnerSecondPrice(
			convertDSP(results), imp, cfg.Server.BaseCurrency, cfg.Server.FXRates, allow,
		)
		if winner == "" || winBid.Price <= 0 {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		// wrap creative + NURL proxy
		winBid.AdM = wrapCreative(winBid.AdM, winner, winBid.ImpID, cfg.Server.PublicBaseURL, logf)
		if winBid.NURL != "" {
			enc := base64.URLEncoding.EncodeToString([]byte(winBid.NURL))
			winBid.NURL = fmt.Sprintf("%s/win?dsp=%s&impid=%s&orig=%s",
				strings.TrimRight(cfg.Server.PublicBaseURL, "/"), winner, winBid.ImpID, enc)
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
		w.Header().Set("Content-Type", "image/gif")
		w.Write(onePxGif)
	})

	// /clk — редирект с учётом TTL
	http.HandleFunc("/clk", func(w http.ResponseWriter, r *http.Request) {
		dsp := r.URL.Query().Get("dsp")
		imp := r.URL.Query().Get("impid")
		enc := r.URL.Query().Get("orig")
		dstBytes, _ := base64.URLEncoding.DecodeString(enc)
		dst := string(dstBytes)
		key := "CLK:" + dsp + ":" + imp
		cnt := rdb.Incr(r.Context(), key)
		if cfg.Redis.TTL.ClkTTL > 0 {
			rdb.Expire(r.Context(), key, time.Duration(cfg.Redis.TTL.ClkTTL)*time.Second)
		}
		logf("track.clk dsp=%s imp=%s cnt=%v url=%s", dsp, imp, cnt.Val(), dst)
		http.Redirect(w, r, dst, http.StatusFound)
	})

	// /win — прокси win-notice (без TTL, как событие)
	http.HandleFunc("/win", func(w http.ResponseWriter, r *http.Request) {
		dsp := r.URL.Query().Get("dsp")
		imp := r.URL.Query().Get("impid")
		origB64 := r.URL.Query().Get("orig")
		if dsp == "" || origB64 == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		rdb.Incr(r.Context(), "WIN:"+dsp+":"+imp)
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
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok"})
	})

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
		_ = json.NewEncoder(w).Encode(map[string]any{
			"redis_dbsize":          dbsize,
			"qps_last_1s":           qps,
			"active_dsp_configured": len(cfg.DSP),
			"af_ip_ttls":            ttls,
		})
	})

	addr := cfg.Server.Addr
	if addr == "" {
		addr = ":8080"
	}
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
