package billing

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/redis/go-redis/v9"
)

// Tracker отслеживает все финансовые транзакции
type Tracker struct {
	rdb *redis.Client
	ch  clickhouse.Conn
}

// NewTracker создаёт новый трекер транзакций
func NewTracker(rdb *redis.Client, ch clickhouse.Conn) *Tracker {
	return &Tracker{
		rdb: rdb,
		ch:  ch,
	}
}

// RecordAuction записывает финансовые данные аукциона
func (t *Tracker) RecordAuction(ctx context.Context, auction *AuctionFinancials) error {
	// Создаём транзакции для:
	// 1. Расход на SSP (cost)
	// 2. Доход от DSP (revenue)
	// 3. Маржа (profit)

	timestamp := auction.Timestamp
	if timestamp.IsZero() {
		timestamp = time.Now()
	}

	// 1. Транзакция расхода на SSP
	costTx := &Transaction{
		ID:            generateTxID("COST"),
		Type:          TransactionTypeCost,
		Status:        TransactionStatusPending, // Будет confirmed после /win
		Timestamp:     timestamp,
		SSPName:       auction.SSPName,
		DSPName:       auction.DSPName,
		RequestID:     auction.RequestID,
		ImpID:         auction.ImpID,
		BidID:         auction.BidID,
		AmountUSD:     auction.CostUSD,
		Currency:      auction.SSPCurrency,
		SSPCostUSD:    auction.CostUSD,
		DSPRevenueUSD: 0,
		MarginUSD:     0,
		CreativeID:    auction.CreativeID,
		Country:       auction.Country,
		DeviceIP:      auction.DeviceIP,
	}

	// 2. Транзакция дохода от DSP
	revenueTx := &Transaction{
		ID:            generateTxID("REV"),
		Type:          TransactionTypeRevenue,
		Status:        TransactionStatusPending,
		Timestamp:     timestamp,
		SSPName:       auction.SSPName,
		DSPName:       auction.DSPName,
		RequestID:     auction.RequestID,
		ImpID:         auction.ImpID,
		BidID:         auction.BidID,
		AmountUSD:     auction.RevenueUSD,
		Currency:      auction.DSPCurrency,
		SSPCostUSD:    0,
		DSPRevenueUSD: auction.RevenueUSD,
		MarginUSD:     0,
		CreativeID:    auction.CreativeID,
		Country:       auction.Country,
		DeviceIP:      auction.DeviceIP,
	}

	// 3. Транзакция прибыли
	profitTx := &Transaction{
		ID:            generateTxID("PROFIT"),
		Type:          TransactionTypeProfit,
		Status:        TransactionStatusPending,
		Timestamp:     timestamp,
		SSPName:       auction.SSPName,
		DSPName:       auction.DSPName,
		RequestID:     auction.RequestID,
		ImpID:         auction.ImpID,
		BidID:         auction.BidID,
		AmountUSD:     auction.MarginUSD,
		Currency:      "USD",
		SSPCostUSD:    auction.CostUSD,
		DSPRevenueUSD: auction.RevenueUSD,
		MarginUSD:     auction.MarginUSD,
		MarginPercent: auction.MarginPercent,
		CreativeID:    auction.CreativeID,
		Country:       auction.Country,
		DeviceIP:      auction.DeviceIP,
	}

	// Записываем все транзакции
	if err := t.writeTransaction(ctx, costTx); err != nil {
		log.Printf("[Billing] Failed to write cost transaction: %v", err)
	}
	if err := t.writeTransaction(ctx, revenueTx); err != nil {
		log.Printf("[Billing] Failed to write revenue transaction: %v", err)
	}
	if err := t.writeTransaction(ctx, profitTx); err != nil {
		log.Printf("[Billing] Failed to write profit transaction: %v", err)
	}

	// Обновляем счётчики в Redis
	return t.updateRedisCounters(ctx, auction)
}

// ConfirmWin подтверждает win-notice и обновляет статус транзакций
func (t *Tracker) ConfirmWin(ctx context.Context, requestID, impID, dspName string) error {
	// Обновляем статус транзакций на confirmed
	query := `
		ALTER TABLE rtb.billing_transactions
		UPDATE status = 'confirmed'
		WHERE request_id = ? AND imp_id = ? AND dsp_name = ? AND status = 'pending'
	`

	if err := t.ch.Exec(ctx, query, requestID, impID, dspName); err != nil {
		return fmt.Errorf("failed to confirm transactions: %w", err)
	}

	// Увеличиваем счётчик подтверждённых транзакций
	dateKey := time.Now().Format("2006-01-02")
	pipe := t.rdb.Pipeline()
	pipe.HIncrBy(ctx, fmt.Sprintf("BILLING:DAILY:%s", dateKey), "confirmed_wins", 1)
	pipe.Expire(ctx, fmt.Sprintf("BILLING:DAILY:%s", dateKey), 7*24*time.Hour)
	_, err := pipe.Exec(ctx)

	log.Printf("[Billing] Win confirmed: request_id=%s imp_id=%s dsp=%s", requestID, impID, dspName)
	return err
}

// GetDailyReport возвращает дневной финансовый отчёт
func (t *Tracker) GetDailyReport(ctx context.Context, date time.Time) (*DailyReport, error) {
	startOfDay := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, time.UTC)
	endOfDay := startOfDay.Add(24 * time.Hour)

	query := `
		SELECT
			count(*) AS total_auctions,
			sum(CASE WHEN type = 'revenue' THEN amount_usd ELSE 0 END) AS total_revenue,
			sum(CASE WHEN type = 'cost' THEN amount_usd ELSE 0 END) AS total_cost,
			sum(CASE WHEN type = 'profit' THEN amount_usd ELSE 0 END) AS total_margin,
			avg(CASE WHEN type = 'profit' THEN margin_percent ELSE 0 END) AS avg_margin_percent
		FROM rtb.billing_transactions
		WHERE timestamp >= ? AND timestamp < ? AND status = 'confirmed'
	`

	row := t.ch.QueryRow(ctx, query, startOfDay, endOfDay)

	report := &DailyReport{Date: date}
	err := row.Scan(
		&report.TotalAuctions,
		&report.TotalRevenueUSD,
		&report.TotalCostUSD,
		&report.TotalMarginUSD,
		&report.AvgMarginPercent,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to get daily report: %w", err)
	}

	// Получаем топ DSP
	topDSPs, err := t.getTopPartners(ctx, "dsp", startOfDay, endOfDay, 10)
	if err != nil {
		log.Printf("[Billing] Failed to get top DSPs: %v", err)
	} else {
		report.TopDSPs = topDSPs
	}

	// Получаем топ SSP
	topSSPs, err := t.getTopPartners(ctx, "ssp", startOfDay, endOfDay, 10)
	if err != nil {
		log.Printf("[Billing] Failed to get top SSPs: %v", err)
	} else {
		report.TopSSPs = topSSPs
	}

	return report, nil
}

// getTopPartners возвращает топ партнёров по прибыли
func (t *Tracker) getTopPartners(ctx context.Context, partnerType string, startDate, endDate time.Time, limit int) ([]PartnerStats, error) {
	var query string
	if partnerType == "dsp" {
		query = `
			SELECT
				dsp_name AS name,
				count(*) AS transactions,
				sum(dsp_revenue_usd) AS amount,
				sum(margin_usd) AS margin,
				avg(margin_percent) AS avg_margin_percent
			FROM rtb.billing_transactions
			WHERE timestamp >= ? AND timestamp < ? AND type = 'profit' AND status = 'confirmed'
			GROUP BY dsp_name
			ORDER BY margin DESC
			LIMIT ?
		`
	} else {
		query = `
			SELECT
				ssp_name AS name,
				count(*) AS transactions,
				sum(ssp_cost_usd) AS amount,
				0 AS margin,
				0 AS avg_margin_percent
			FROM rtb.billing_transactions
			WHERE timestamp >= ? AND timestamp < ? AND type = 'cost' AND status = 'confirmed'
			GROUP BY ssp_name
			ORDER BY amount DESC
			LIMIT ?
		`
	}

	rows, err := t.ch.Query(ctx, query, startDate, endDate, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to query top partners: %w", err)
	}
	defer rows.Close()

	var partners []PartnerStats
	for rows.Next() {
		var p PartnerStats
		if err := rows.Scan(&p.Name, &p.Transactions, &p.AmountUSD, &p.MarginUSD, &p.AvgMarginPercent); err != nil {
			log.Printf("[Billing] Failed to scan partner stats: %v", err)
			continue
		}
		partners = append(partners, p)
	}

	return partners, nil
}

// GetPartnerSettlement создаёт расчёт для партнёра за период
func (t *Tracker) GetPartnerSettlement(ctx context.Context, partnerType, partnerName string, startDate, endDate time.Time) (*Settlement, error) {
	settlement := &Settlement{
		ID:        generateTxID("SETTLE"),
		Type:      partnerType,
		Partner:   partnerName,
		StartDate: startDate,
		EndDate:   endDate,
		CreatedAt: time.Now(),
		Currency:  "USD",
		Status:    "pending",
	}

	var query string
	if partnerType == "dsp" {
		// Для DSP считаем, сколько они должны нам заплатить
		query = `
			SELECT
				count(*) AS total_transactions,
				sum(dsp_revenue_usd) AS total_revenue
			FROM rtb.billing_transactions
			WHERE timestamp >= ? AND timestamp < ?
			  AND dsp_name = ?
			  AND type = 'revenue'
			  AND status = 'confirmed'
		`
		row := t.ch.QueryRow(ctx, query, startDate, endDate, partnerName)
		err := row.Scan(&settlement.TotalTransactions, &settlement.TotalRevenueUSD)
		if err != nil {
			return nil, fmt.Errorf("failed to calculate DSP settlement: %w", err)
		}
		settlement.TotalAmountUSD = settlement.TotalRevenueUSD
	} else {
		// Для SSP считаем, сколько мы должны им заплатить
		query = `
			SELECT
				count(*) AS total_transactions,
				sum(ssp_cost_usd) AS total_cost
			FROM rtb.billing_transactions
			WHERE timestamp >= ? AND timestamp < ?
			  AND ssp_name = ?
			  AND type = 'cost'
			  AND status = 'confirmed'
		`
		row := t.ch.QueryRow(ctx, query, startDate, endDate, partnerName)
		err := row.Scan(&settlement.TotalTransactions, &settlement.TotalCostUSD)
		if err != nil {
			return nil, fmt.Errorf("failed to calculate SSP settlement: %w", err)
		}
		settlement.TotalAmountUSD = settlement.TotalCostUSD
	}

	return settlement, nil
}

// writeTransaction записывает транзакцию в ClickHouse
func (t *Tracker) writeTransaction(ctx context.Context, tx *Transaction) error {
	query := `
		INSERT INTO rtb.billing_transactions (
			id, type, status, timestamp, date,
			ssp_name, dsp_name, request_id, imp_id, bid_id,
			amount_usd, currency, amount_orig,
			ssp_cost_usd, dsp_revenue_usd, margin_usd, margin_percent,
			creative_id, country, device_ip
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`

	return t.ch.Exec(ctx, query,
		tx.ID, tx.Type, tx.Status, tx.Timestamp, tx.Timestamp.Truncate(24*time.Hour),
		tx.SSPName, tx.DSPName, tx.RequestID, tx.ImpID, tx.BidID,
		tx.AmountUSD, tx.Currency, tx.AmountOrig,
		tx.SSPCostUSD, tx.DSPRevenueUSD, tx.MarginUSD, tx.MarginPercent,
		tx.CreativeID, tx.Country, tx.DeviceIP,
	)
}

// updateRedisCounters обновляет счётчики в Redis для реал-тайм метрик
func (t *Tracker) updateRedisCounters(ctx context.Context, auction *AuctionFinancials) error {
	dateKey := auction.Timestamp.Format("2006-01-02")
	pipe := t.rdb.Pipeline()

	// Глобальные счётчики
	globalKey := fmt.Sprintf("BILLING:DAILY:%s", dateKey)
	pipe.HIncrBy(ctx, globalKey, "auctions", 1)
	pipe.HIncrByFloat(ctx, globalKey, "revenue", auction.RevenueUSD)
	pipe.HIncrByFloat(ctx, globalKey, "cost", auction.CostUSD)
	pipe.HIncrByFloat(ctx, globalKey, "margin", auction.MarginUSD)
	pipe.Expire(ctx, globalKey, 7*24*time.Hour)

	// Счётчики по DSP
	dspKey := fmt.Sprintf("BILLING:DSP:%s:%s", dateKey, auction.DSPName)
	pipe.HIncrBy(ctx, dspKey, "auctions", 1)
	pipe.HIncrByFloat(ctx, dspKey, "revenue", auction.RevenueUSD)
	pipe.HIncrByFloat(ctx, dspKey, "margin", auction.MarginUSD)
	pipe.Expire(ctx, dspKey, 7*24*time.Hour)

	// Счётчики по SSP
	sspKey := fmt.Sprintf("BILLING:SSP:%s:%s", dateKey, auction.SSPName)
	pipe.HIncrBy(ctx, sspKey, "auctions", 1)
	pipe.HIncrByFloat(ctx, sspKey, "cost", auction.CostUSD)
	pipe.Expire(ctx, sspKey, 7*24*time.Hour)

	_, err := pipe.Exec(ctx)
	return err
}

// generateTxID генерирует уникальный ID транзакции
func generateTxID(prefix string) string {
	b := make([]byte, 8)
	rand.Read(b)
	return fmt.Sprintf("%s_%d_%s", prefix, time.Now().UnixNano(), hex.EncodeToString(b))
}

// GetRealTimeMetrics возвращает реал-тайм метрики из Redis
func (t *Tracker) GetRealTimeMetrics(ctx context.Context) (map[string]interface{}, error) {
	dateKey := time.Now().Format("2006-01-02")
	globalKey := fmt.Sprintf("BILLING:DAILY:%s", dateKey)

	data, err := t.rdb.HGetAll(ctx, globalKey).Result()
	if err != nil {
		return nil, err
	}

	metrics := map[string]interface{}{
		"date": dateKey,
	}

	for k, v := range data {
		metrics[k] = v
	}

	return metrics, nil
}
