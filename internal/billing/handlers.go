package billing

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"time"
)

// HandleWinNotice обрабатывает win-notice и подтверждает платёж
func (t *Tracker) HandleWinNotice(requestID, impID, dspName string) error {
	ctx := context.Background()

	// Подтверждаем транзакцию
	if err := t.ConfirmWin(ctx, requestID, impID, dspName); err != nil {
		log.Printf("[Billing] Failed to confirm win: request_id=%s imp_id=%s dsp=%s err=%v",
			requestID, impID, dspName, err)
		return err
	}

	// Логируем событие win-notice в billing_events
	if err := t.logBillingEvent(ctx, "win_notice", requestID, impID, dspName, 0, ""); err != nil {
		log.Printf("[Billing] Failed to log win event: %v", err)
	}

	return nil
}

// logBillingEvent записывает событие в billing_events
func (t *Tracker) logBillingEvent(ctx context.Context, eventType, requestID, impID, dspName string, amountUSD float64, errorMsg string) error {
	query := `
		INSERT INTO rtb.billing_events (
			event_time, event_date, event_type,
			request_id, imp_id, bid_id, dsp_name, ssp_name,
			amount_usd, currency, device_ip, country, user_agent,
			confirmed, error_message
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`

	now := time.Now()
	confirmed := errorMsg == ""

	return t.ch.Exec(ctx, query,
		now, now.Truncate(24*time.Hour), eventType,
		requestID, impID, "", dspName, "",
		amountUSD, "USD", "", "", "",
		confirmed, errorMsg,
	)
}

// RegisterHTTPHandlers регистрирует HTTP хендлеры для биллинга
func (t *Tracker) RegisterHTTPHandlers(mux *http.ServeMux) {
	// GET /billing/report/daily?date=2024-01-15
	mux.HandleFunc("/billing/report/daily", t.handleDailyReport)

	// GET /billing/report/partner?type=dsp&name=DSP1&start=2024-01-01&end=2024-01-31
	mux.HandleFunc("/billing/settlement", t.handlePartnerSettlement)

	// GET /billing/metrics/realtime
	mux.HandleFunc("/billing/metrics/realtime", t.handleRealTimeMetrics)

	// GET /billing/report/summary
	mux.HandleFunc("/billing/report/summary", t.handleSummaryReport)
}

// handleDailyReport возвращает дневной отчёт
func (t *Tracker) handleDailyReport(w http.ResponseWriter, r *http.Request) {
	dateStr := r.URL.Query().Get("date")
	if dateStr == "" {
		dateStr = time.Now().Format("2006-01-02")
	}

	date, err := time.Parse("2006-01-02", dateStr)
	if err != nil {
		http.Error(w, "invalid date format, use YYYY-MM-DD", http.StatusBadRequest)
		return
	}

	report, err := t.GetDailyReport(r.Context(), date)
	if err != nil {
		log.Printf("[Billing API] Failed to get daily report: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(report)
}

// handlePartnerSettlement возвращает расчёт с партнёром
func (t *Tracker) handlePartnerSettlement(w http.ResponseWriter, r *http.Request) {
	partnerType := r.URL.Query().Get("type")   // "dsp" или "ssp"
	partnerName := r.URL.Query().Get("name")
	startStr := r.URL.Query().Get("start")
	endStr := r.URL.Query().Get("end")

	if partnerType == "" || partnerName == "" || startStr == "" || endStr == "" {
		http.Error(w, "missing required parameters: type, name, start, end", http.StatusBadRequest)
		return
	}

	startDate, err := time.Parse("2006-01-02", startStr)
	if err != nil {
		http.Error(w, "invalid start date format", http.StatusBadRequest)
		return
	}

	endDate, err := time.Parse("2006-01-02", endStr)
	if err != nil {
		http.Error(w, "invalid end date format", http.StatusBadRequest)
		return
	}

	settlement, err := t.GetPartnerSettlement(r.Context(), partnerType, partnerName, startDate, endDate)
	if err != nil {
		log.Printf("[Billing API] Failed to get partner settlement: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(settlement)
}

// handleRealTimeMetrics возвращает реал-тайм метрики
func (t *Tracker) handleRealTimeMetrics(w http.ResponseWriter, r *http.Request) {
	metrics, err := t.GetRealTimeMetrics(r.Context())
	if err != nil {
		log.Printf("[Billing API] Failed to get real-time metrics: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(metrics)
}

// handleSummaryReport возвращает сводный отчёт за период
func (t *Tracker) handleSummaryReport(w http.ResponseWriter, r *http.Request) {
	startStr := r.URL.Query().Get("start")
	endStr := r.URL.Query().Get("end")

	if startStr == "" || endStr == "" {
		http.Error(w, "missing required parameters: start, end", http.StatusBadRequest)
		return
	}

	startDate, err := time.Parse("2006-01-02", startStr)
	if err != nil {
		http.Error(w, "invalid start date format", http.StatusBadRequest)
		return
	}

	endDate, err := time.Parse("2006-01-02", endStr)
	if err != nil {
		http.Error(w, "invalid end date format", http.StatusBadRequest)
		return
	}

	summary, err := t.getSummaryReport(r.Context(), startDate, endDate)
	if err != nil {
		log.Printf("[Billing API] Failed to get summary report: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(summary)
}

// getSummaryReport возвращает сводный отчёт за период
func (t *Tracker) getSummaryReport(ctx context.Context, startDate, endDate time.Time) (map[string]interface{}, error) {
	query := `
		SELECT
			count(*) AS total_auctions,
			countIf(status = 'confirmed') AS confirmed_auctions,
			sumIf(amount_usd, type = 'revenue' AND status = 'confirmed') AS total_revenue,
			sumIf(amount_usd, type = 'cost' AND status = 'confirmed') AS total_cost,
			sumIf(amount_usd, type = 'profit' AND status = 'confirmed') AS total_margin,
			avgIf(margin_percent, type = 'profit' AND status = 'confirmed') AS avg_margin_percent
		FROM rtb.billing_transactions
		WHERE date >= ? AND date < ?
	`

	row := t.ch.QueryRow(ctx, query, startDate, endDate)

	var (
		totalAuctions     int64
		confirmedAuctions int64
		totalRevenue      float64
		totalCost         float64
		totalMargin       float64
		avgMarginPercent  float64
	)

	err := row.Scan(&totalAuctions, &confirmedAuctions, &totalRevenue, &totalCost, &totalMargin, &avgMarginPercent)
	if err != nil {
		return nil, fmt.Errorf("failed to get summary: %w", err)
	}

	summary := map[string]interface{}{
		"period": map[string]string{
			"start": startDate.Format("2006-01-02"),
			"end":   endDate.Format("2006-01-02"),
		},
		"total_auctions":     totalAuctions,
		"confirmed_auctions": confirmedAuctions,
		"total_revenue_usd":  totalRevenue,
		"total_cost_usd":     totalCost,
		"total_margin_usd":   totalMargin,
		"avg_margin_percent": avgMarginPercent,
		"conversion_rate":    0.0,
	}

	if totalAuctions > 0 {
		summary["conversion_rate"] = float64(confirmedAuctions) / float64(totalAuctions) * 100
	}

	return summary, nil
}
