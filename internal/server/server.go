package server

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"

	"github.com/redis/go-redis/v9"

	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/antifraud"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/auction"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/config"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/dsp"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/geoip"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/iprep"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/openrtb"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/utils"
)

// ---------- helpers ----------

// clientIP извлекает IP из X-Forwarded-For или RemoteAddr.
func clientIP(r *http.Request) string {
	if xf := r.Header.Get("X-Forwarded-For"); xf != "" {
		parts := strings.Split(xf, ",")
		return strings.TrimSpace(parts[0])
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	return host
}

// detectDeviceType возвращает desktop/mobile/unknown.
func detectDeviceType(dev *openrtb.Device) string {
	if dev == nil {
		return "unknown"
	}
	switch dev.DeviceType {
	case 2:
		return "desktop"
	case 1, 4, 5:
		return "mobile"
	case 3:
		return "tv"
	default:
		ua := strings.ToLower(dev.UA)
		if strings.Contains(ua, "mobile") || strings.Contains(ua, "android") || strings.Contains(ua, "iphone") {
			return "mobile"
		}
		return "desktop"
	}
}

// filterDSPs отбрасывает DSP, не подходящие по стране/устройству.
func filterDSPs(all []config.DSPConfig, country, dType string) []config.DSPConfig {
	var res []config.DSPConfig
	for _, d := range all {
		okCountry := len(d.Filters.Countries) == 0
		for _, c := range d.Filters.Countries {
			if strings.EqualFold(c, country) {
				okCountry = true
				break
			}
		}
		okType := len(d.Filters.DeviceTypes) == 0
		for _, t := range d.Filters.DeviceTypes {
			if strings.EqualFold(t, dType) {
				okType = true
				break
			}
		}
		if okCountry && okType {
			res = append(res, d)
		}
	}
	return res
}

// ---------- трекинг-пиксель 1×1 ----------
var onePxGif = []byte{
	0x47, 0x49, 0x46, 0x38, 0x39, 0x61, 0x01, 0x00, 0x01, 0x00,
	0x80, 0x00, 0x00, 0x00, 0x00, 0x00, 0xff, 0xff, 0xff, 0x21,
	0xf9, 0x04, 0x01, 0x00, 0x00, 0x00, 0x00, 0x2c, 0x00, 0x00,
	0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0x02, 0x02, 0x44,
	0x01, 0x00, 0x3b,
}

// ---------- Run ----------

func Run(cfg *config.Config) error {
	// GeoIP Country
	geoSvc, err := geoip.NewGeoIPService(cfg.GeoIPDatabase)
	if err != nil {
		return fmt.Errorf("open geoip: %w", err)
	}
	defer geoSvc.Close()

	// Redis
	rdb := redis.NewClient(&redis.Options{
		Addr:     cfg.Redis.Addr,
		DB:       cfg.Redis.DB,
		Password: cfg.Redis.Password,
	})
	defer rdb.Close()

	// IP-репутация
	repSvc, err := iprep.New(cfg.AnonymousIPDatabase)
	if err != nil {
		return fmt.Errorf("open anonymous-ip db: %w", err)
	}
	defer repSvc.Close()

	// Антифрод
	af := antifraud.New(
		rdb,
		cfg.AntiFraud.IPRatePerMinute,
		cfg.AntiFraud.BlockBotUA,
		repSvc,
		cfg.AntiFraud.BlockAnonymousIP,
	)

	// ---------- handlers ----------

	// /bid — основной RTB-эндпоинт
	http.HandleFunc("/bid", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
			return
		}

		ipStr := clientIP(r)
		ok, reason := af.Allow(r.Context(), ipStr, r.UserAgent())
		if !ok {
			utils.Info("blocked %s (%s)", ipStr, reason)
			w.WriteHeader(http.StatusNoContent)
			return
		}

		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		defer r.Body.Close()

		var bidReq openrtb.OpenRTBRequest
		if err := json.Unmarshal(body, &bidReq); err != nil {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}

		country := ""
		if ip := bidReq.Device; ip != nil {
			if ip.IP != "" {
				if c, _ := geoSvc.GetCountryISO(ip.IP); c != "" {
					country = c
				}
			} else if ip.IPv6 != "" {
				if c, _ := geoSvc.GetCountryISO(ip.IPv6); c != "" {
					country = c
				}
			}
		}

		devType := detectDeviceType(bidReq.Device)
		eligible := filterDSPs(cfg.DSPs, country, devType)
		if len(eligible) == 0 {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		// параллельно вызываем DSP
		dspResults := dsp.SendBids(r.Context(), body, eligible)

		// конвертация
		var ortbRes []openrtb.DSPResult
		for _, dr := range dspResults {
			ortbRes = append(ortbRes, openrtb.DSPResult{
				DSP: openrtb.DSPConfig{
					Name:     dr.DSP.Name,
					Endpoint: dr.DSP.Endpoint,
					Filters: struct {
						Countries   []string
						DeviceTypes []string
					}{dr.DSP.Filters.Countries, dr.DSP.Filters.DeviceTypes},
				},
				BidResp: dr.BidResp,
				Err:     dr.Err,
			})
		}

		winningBid, winner := auction.FindHighestBid(ortbRes)
		if winningBid.Price == 0 {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		// --- обёртка креатива + nurl ---
		winningBid.AdM = wrapCreative(winningBid.AdM, winner, winningBid.ImpID)
		if winningBid.NURL != "" {
			enc := base64.URLEncoding.EncodeToString([]byte(winningBid.NURL))
			winningBid.NURL = fmt.Sprintf("https://mediator.example.com/win?dsp=%s&impid=%s&orig=%s",
				winner, winningBid.ImpID, enc)
		}

		resp := openrtb.BidResponse{
			ID: bidReq.ID,
			SeatBid: []openrtb.SeatBid{{
				Seat: winner,
				Bid:  []openrtb.Bid{winningBid},
			}},
			Cur: "USD",
		}

		out, _ := json.Marshal(resp)
		w.Header().Set("Content-Type", "application/json")
		w.Write(out)
	})

	// /win — прокси уведомления о победе
	http.HandleFunc("/win", func(w http.ResponseWriter, r *http.Request) {
		dsp := r.URL.Query().Get("dsp")
		imp := r.URL.Query().Get("impid")
		origB64 := r.URL.Query().Get("orig")

		if dsp == "" || origB64 == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		// учёт победы
		rdb.Incr(r.Context(), "WIN:"+dsp+":"+imp)

		// форвард DSP-у
		origURLBytes, _ := base64.URLEncoding.DecodeString(origB64)
		go http.Get(string(origURLBytes)) // fire-and-forget

		// tiny gif, чтобы SSP довольна
		w.Header().Set("Content-Type", "image/gif")
		w.Write(onePxGif)
	})

	// /imp — пиксель-показ
	http.HandleFunc("/imp", func(w http.ResponseWriter, r *http.Request) {
		dsp := r.URL.Query().Get("dsp")
		imp := r.URL.Query().Get("impid")
		rdb.Incr(r.Context(), "IMP:"+dsp+":"+imp)
		w.Header().Set("Content-Type", "image/gif")
		w.Write(onePxGif)
	})

	// /clk — кликовый редирект
	http.HandleFunc("/clk", func(w http.ResponseWriter, r *http.Request) {
		dsp := r.URL.Query().Get("dsp")
		imp := r.URL.Query().Get("impid")
		enc := r.URL.Query().Get("orig")
		dstBytes, _ := base64.URLEncoding.DecodeString(enc)
		dst := string(dstBytes)

		rdb.Incr(r.Context(), "CLK:"+dsp+":"+imp)
		http.Redirect(w, r, dst, http.StatusFound)
	})

	addr := fmt.Sprintf(":%d", cfg.Server.Port)
	utils.Info("RTB-server started on %s", addr)
	return http.ListenAndServe(addr, nil)
}

// ---------- creative wrapping ----------

// wrapCreative вставляет <img src="/imp"> и оборачивает href на /clk.
func wrapCreative(adm, dspName, impid string) string {
	if adm == "" {
		return adm
	}
	impURL := fmt.Sprintf(`https://mediator.example.com/imp?dsp=%s&impid=%s`, dspName, impid)

	// вставляем пиксель
	if strings.Contains(strings.ToLower(adm), "</body>") {
		adm = regexp.MustCompile(`(?i)</body>`).
			ReplaceAllString(adm,
				fmt.Sprintf(`<img src="%s" style="display:none" /></body>`, impURL))
	} else {
		adm += fmt.Sprintf(`<img src="%s" style="display:none" />`, impURL)
	}

	// подмена первой ссылки
	hrefRe := regexp.MustCompile(`href="([^"]+)"`)
	adm = hrefRe.ReplaceAllStringFunc(adm, func(in string) string {
		m := hrefRe.FindStringSubmatch(in)
		if len(m) < 2 {
			return in
		}
		enc := base64.URLEncoding.EncodeToString([]byte(m[1]))
		clk := fmt.Sprintf(`href="https://mediator.example.com/clk?dsp=%s&impid=%s&orig=%s"`,
			dspName, impid, enc)
		return clk
	})

	return adm
}
