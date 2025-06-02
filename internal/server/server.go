package server

import (
	"encoding/json"
	"fmt"
	"io/ioutil"
	"net/http"
	"strings"

	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/auction"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/config"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/dsp"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/geoip"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/openrtb"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/utils"
)

// Run поднимает HTTP-сервер на указанном в конфигурации порту и регистрирует хендлер /bid.
func Run(cfg *config.Config) error {
	// Открываем GeoIP-базу
	geoSvc, err := geoip.NewGeoIPService(cfg.GeoIPDatabase)
	if err != nil {
		return fmt.Errorf("cannot open GeoIP DB: %w", err)
	}
	defer geoSvc.Close()

	// Регистрируем хендлер
	http.HandleFunc("/bid", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
			return
		}

		rawBody, err := ioutil.ReadAll(r.Body)
		if err != nil {
			utils.Error("read request body error: %v", err)
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		defer r.Body.Close()

		// Парсим OpenRTBRequest
		var bidReq openrtb.OpenRTBRequest
		if err := json.Unmarshal(rawBody, &bidReq); err != nil {
			utils.Error("cannot unmarshal OpenRTB JSON: %v", err)
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		utils.Info("Received OpenRTB request ID=%s", bidReq.ID)

		// Определяем IP-адрес (IPv4 или IPv6)
		ipStr := ""
		if bidReq.Device != nil {
			if bidReq.Device.IP != "" {
				ipStr = bidReq.Device.IP
			} else if bidReq.Device.IPv6 != "" {
				ipStr = bidReq.Device.IPv6
			}
		}
		if ipStr == "" {
			utils.Info("No IP in request ID=%s", bidReq.ID)
		}

		// Получаем ISO-код страны
		countryCode := ""
		if ipStr != "" {
			code, err := geoSvc.GetCountryISO(ipStr)
			if err != nil {
				utils.Error("GeoIP lookup error for IP %s: %v", ipStr, err)
			} else {
				countryCode = code
				utils.Info("IP %s country: %s", ipStr, countryCode)
			}
		}

		// Определяем строковый тип устройства (mobile/desktop/tv)
		deviceTypeLabel := detectDeviceType(bidReq.Device)

		// Фильтруем DSP по стране и типу устройства
		eligibleDSPs := filterDSPs(cfg.DSPs, countryCode, deviceTypeLabel)

		if len(eligibleDSPs) == 0 {
			utils.Info("No eligible DSPs for request ID=%s (country=%s, device=%s)", bidReq.ID, countryCode, deviceTypeLabel)
			w.WriteHeader(http.StatusNoContent) // 204 No Content
			return
		}

		// Отправляем запрос параллельно всем eligibileDSPs
		// Но здесь нужен тип DSPConfig из config, а функция SendBids принимает []config.DSPConfig.
		dspResults := dsp.SendBids(r.Context(), rawBody, eligibleDSPs)

		// Преобразуем dspResults в []openrtb.DSPResult (сам тип совпадает по полям)
		var ortbResults []openrtb.DSPResult
		for _, dr := range dspResults {
			ortbResults = append(ortbResults, openrtb.DSPResult{
				DSP: openrtb.DSPConfig{
					Name:     dr.DSP.Name,
					Endpoint: dr.DSP.Endpoint,
					Filters: struct {
						Countries   []string
						DeviceTypes []string
					}{
						Countries:   dr.DSP.Filters.Countries,
						DeviceTypes: dr.DSP.Filters.DeviceTypes,
					},
				},
				BidResp: dr.BidResp,
				Err:     dr.Err,
			})
		}

		// Выбираем победителя
		winningBid, winnerName := auction.FindHighestBid(ortbResults)
		if winningBid.Price == 0 {
			utils.Info("No bids returned for request ID=%s", bidReq.ID)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		utils.Info("Winning bid from DSP %s: price=%.3f", winnerName, winningBid.Price)

		// Формируем OpenRTB-ответ
		winningResp := openrtb.BidResponse{
			ID: bidReq.ID,
			SeatBid: []openrtb.SeatBid{
				{
					Bid:  []openrtb.Bid{winningBid},
					Seat: winnerName,
				},
			},
			Cur: "USD",
		}

		respBytes, err := json.Marshal(winningResp)
		if err != nil {
			utils.Error("cannot marshal OpenRTB response: %v", err)
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.Write(respBytes)
	})

	addr := fmt.Sprintf(":%d", cfg.Server.Port)
	utils.Info("Starting server on port %d", cfg.Server.Port)
	return http.ListenAndServe(addr, nil)
}

// detectDeviceType определяет строковое значение deviceTypeLabel: "desktop"/"mobile"/"tv"/"unknown".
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
		// Примитивное определение по User-Agent, если не задан devicetype
		ua := strings.ToLower(dev.UA)
		if strings.Contains(ua, "mobile") || strings.Contains(ua, "android") || strings.Contains(ua, "iphone") {
			return "mobile"
		}
		return "desktop"
	}
}

// filterDSPs проверяет каждый DSP из cfg.DSPs на соответствие countryCode и deviceTypeLabel.
func filterDSPs(allDSPS []config.DSPConfig, countryCode, deviceTypeLabel string) []config.DSPConfig {
	var res []config.DSPConfig
	for _, dspCfg := range allDSPS {
		countryAllowed := false
		if len(dspCfg.Filters.Countries) == 0 {
			countryAllowed = true
		} else {
			for _, c := range dspCfg.Filters.Countries {
				if strings.EqualFold(c, countryCode) {
					countryAllowed = true
					break
				}
			}
		}

		deviceAllowed := false
		if len(dspCfg.Filters.DeviceTypes) == 0 {
			deviceAllowed = true
		} else {
			for _, dt := range dspCfg.Filters.DeviceTypes {
				if strings.EqualFold(dt, deviceTypeLabel) {
					deviceAllowed = true
					break
				}
			}
		}

		if countryAllowed && deviceAllowed {
			res = append(res, dspCfg)
			utils.Info("DSP %s passed filters (country=%s, device=%s)", dspCfg.Name, countryCode, deviceTypeLabel)
		} else {
			utils.Info("DSP %s filtered out (countryOK=%t, deviceOK=%t)", dspCfg.Name, countryAllowed, deviceAllowed)
		}
	}
	return res
}
