package arbitrage

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"time"

	"rtb-exchange/internal/arbitrage/policy"
	"rtb-exchange/internal/openrtb"
)

// SSPBidHandler обрабатывает запросы от SSP и выполняет арбитраж
type SSPBidHandler struct {
	Arbiter      *Arbiter
	DSPClient    DSPClient
	ProfitTracker ProfitTracker
	MinMargin    float64 // Минимальная маржа (0.1 = 10%)
}

// DSPClient интерфейс для вызова DSP
type DSPClient interface {
	// SendBidRequest отправляет запрос в DSP с заданным таймаутом
	SendBidRequest(ctx context.Context, dsp string, req *openrtb.OpenRTBRequest, timeoutMS int) (*openrtb.Bid, error)
}

// ProfitTracker интерфейс для трекинга прибыли
type ProfitTracker interface {
	// Track записывает информацию о сделке
	Track(ctx context.Context, trade *Trade) error
}

// Trade представляет одну арбитражную сделку
type Trade struct {
	Timestamp   time.Time
	RequestID   string
	Segment     string
	SSP         string
	DSP         string
	FloorUSD    float64 // Цена покупки у SSP
	BidUSD      float64 // Цена продажи к DSP
	ProfitUSD   float64 // Прибыль
	WonSSP      bool    // Выиграли ли аукцион у SSP
	WonDSP      bool    // Выиграл ли DSP у нас (придет в /win)
}

// NewSSPBidHandler создает новый обработчик SSP bid requests
func NewSSPBidHandler(arbiter *Arbiter, dspClient DSPClient, profitTracker ProfitTracker, minMargin float64) *SSPBidHandler {
	return &SSPBidHandler{
		Arbiter:      arbiter,
		DSPClient:    dspClient,
		ProfitTracker: profitTracker,
		MinMargin:    minMargin,
	}
}

// HandleBid обрабатывает входящий BidRequest от SSP
func (h *SSPBidHandler) HandleBid(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	ctx := r.Context()

	// Парсим BidRequest от SSP
	var req openrtb.OpenRTBRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		log.Printf("[SSP] Failed to decode request: %v", err)
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return
	}

	if len(req.Imp) == 0 {
		log.Printf("[SSP] No impressions in request")
		w.WriteHeader(http.StatusNoContent)
		return
	}

	// Извлекаем параметры для сегментации
	seg := h.extractSegment(&req)
	floor := req.Imp[0].BidFloor
	if floor == 0 {
		floor = 0.1 // Дефолтный floor если не указан
	}

	log.Printf("[SSP] Request: id=%s seg=%s floor=$%.3f", req.ID, seg, floor)

	// Получаем решение от арбитра
	decision := h.Arbiter.PickDSPs(ctx, seg, h.getActiveDSPs())

	if len(decision.Order) == 0 {
		log.Printf("[SSP] No DSPs selected for segment %s", seg)
		w.WriteHeader(http.StatusNoContent)
		return
	}

	// Вызываем DSP параллельно с учетом таймаутов и soft-floor
	bestBid, winnerDSP := h.callDSPs(ctx, &req, decision, floor)

	if bestBid == nil || bestBid.Price < floor*(1+h.MinMargin) {
		// Нет выгодной ставки
		log.Printf("[SSP] No profitable bid: bestPrice=$%.3f floor=$%.3f minRequired=$%.3f",
			getPrice(bestBid), floor, floor*(1+h.MinMargin))
		w.WriteHeader(http.StatusNoContent)
		return
	}

	// Рассчитываем прибыль
	profitUSD := bestBid.Price - floor

	log.Printf("[SSP] ✅ Arbitrage: buy=$%.3f sell=$%.3f profit=$%.3f (%.1f%%) DSP=%s",
		floor, bestBid.Price, profitUSD, (profitUSD/floor)*100, winnerDSP)

	// Трекаем сделку
	trade := &Trade{
		Timestamp:  start,
		RequestID:  req.ID,
		Segment:    seg,
		SSP:        "ssp_default", // Можно извлечь из заголовков
		DSP:        winnerDSP,
		FloorUSD:   floor,
		BidUSD:     bestBid.Price,
		ProfitUSD:  profitUSD,
		WonSSP:     true, // Предполагаем что выиграем
		WonDSP:     false, // Будет обновлено в /win
	}

	if err := h.ProfitTracker.Track(ctx, trade); err != nil {
		log.Printf("[SSP] Failed to track trade: %v", err)
	}

	// Возвращаем ответ SSP (НО понижаем цену до минимально выгодной)
	// Чтобы максимизировать вероятность победы
	responsePrice := floor * (1 + h.MinMargin)

	resp := openrtb.BidResponse{
		ID: req.ID,
		SeatBid: []openrtb.SeatBid{
			{
				Seat: winnerDSP,
				Bid: []openrtb.Bid{
					{
						ID:    bestBid.ID,
						ImpID: bestBid.ImpID,
						Price: responsePrice, // ← Понижаем цену для SSP
						AdM:   bestBid.AdM,
						NURL:  bestBid.NURL,
					},
				},
			},
		},
		Cur: "USD",
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)

	log.Printf("[SSP] Response sent in %v: price=$%.3f", time.Since(start), responsePrice)
}

// callDSPs вызывает DSP параллельно и возвращает лучшую ставку
func (h *SSPBidHandler) callDSPs(ctx context.Context, req *openrtb.OpenRTBRequest, decision policy.Decision, floor float64) (*openrtb.Bid, string) {
	type result struct {
		bid *openrtb.Bid
		dsp string
		err error
	}

	results := make(chan result, len(decision.Order))

	// Запускаем параллельные запросы к DSP
	for _, dsp := range decision.Order {
		go func(dspName string) {
			// Применяем soft-floor uplift
			softFloor := decision.SoftFloor[dspName]
			modifiedReq := *req
			modifiedReq.Imp[0].BidFloor = floor + softFloor

			// Таймаут для этого DSP
			timeout := decision.TimeoutMS[dspName]
			if timeout == 0 {
				timeout = 70 // Дефолт
			}

			dspCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Millisecond)
			defer cancel()

			bid, err := h.DSPClient.SendBidRequest(dspCtx, dspName, &modifiedReq, timeout)
			results <- result{bid: bid, dsp: dspName, err: err}
		}(dsp)
	}

	// Собираем результаты
	var bestBid *openrtb.Bid
	var winnerDSP string
	maxPrice := 0.0

	for i := 0; i < len(decision.Order); i++ {
		res := <-results
		if res.err != nil {
			log.Printf("[SSP] DSP %s error: %v", res.dsp, res.err)
			continue
		}

		if res.bid != nil && res.bid.Price > maxPrice {
			maxPrice = res.bid.Price
			bestBid = res.bid
			winnerDSP = res.dsp
		}
	}

	return bestBid, winnerDSP
}

// extractSegment извлекает ключ сегмента из BidRequest
func (h *SSPBidHandler) extractSegment(req *openrtb.OpenRTBRequest) string {
	country := "unknown"
	os := "unknown"
	device := "unknown"
	slot := "banner"

	if req.Device != nil {
		// TODO: Добавить Geo когда будет расширена структура Device
		// if req.Device.Geo != nil && req.Device.Geo.Country != "" {
		//     country = req.Device.Geo.Country
		// }

		// TODO: Добавить OS когда будет расширена структура Device
		// if req.Device.OS != "" {
		//     os = req.Device.OS
		// }

		if req.Device.DeviceType > 0 {
			device = fmt.Sprintf("type_%d", req.Device.DeviceType)
		}

		// Извлекаем страну из IP (упрощенно)
		if req.Device.IP != "" {
			country = "US" // TODO: GeoIP lookup
		}
	}

	// В упрощенной схеме нет Banner/Video/Native, используем дефолт
	slot = "banner"

	return BuildSegment(country, os, device, slot)
}

// getActiveDSPs возвращает список активных DSP (fallback)
func (h *SSPBidHandler) getActiveDSPs() []string {
	return []string{"dsp1", "dsp2", "dsp3"} // TODO: Загружать из конфига
}

// getPrice безопасно получает цену из bid
func getPrice(bid *openrtb.Bid) float64 {
	if bid == nil {
		return 0
	}
	return bid.Price
}
