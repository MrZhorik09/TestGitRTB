package arbitrage

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/redis/go-redis/v9"
)

// RedisProfitTracker реализует трекинг прибыли через Redis + ClickHouse
type RedisProfitTracker struct {
	rdb *redis.Client
	ch  clickhouse.Conn
}

// NewRedisProfitTracker создает новый profit tracker
func NewRedisProfitTracker(rdb *redis.Client, ch clickhouse.Conn) *RedisProfitTracker {
	return &RedisProfitTracker{
		rdb: rdb,
		ch:  ch,
	}
}

// Track записывает информацию о сделке в Redis (для реал-тайм метрик) и ClickHouse
func (t *RedisProfitTracker) Track(ctx context.Context, trade *Trade) error {
	// 1. Обновляем счетчики в Redis для реал-тайм дашборда
	if err := t.updateRedisCounters(ctx, trade); err != nil {
		log.Printf("[ProfitTracker] Failed to update Redis counters: %v", err)
	}

	// 2. Пишем в ClickHouse для аналитики
	if err := t.writeToClickHouse(ctx, trade); err != nil {
		return fmt.Errorf("failed to write to ClickHouse: %w", err)
	}

	return nil
}

// updateRedisCounters обновляет счетчики в Redis
func (t *RedisProfitTracker) updateRedisCounters(ctx context.Context, trade *Trade) error {
	pipe := t.rdb.Pipeline()

	// Ключ для дневной статистики
	dateKey := trade.Timestamp.Format("2006-01-02")

	// Глобальные счетчики за день
	globalKey := fmt.Sprintf("ARB:DAILY:%s", dateKey)
	pipe.HIncrBy(ctx, globalKey, "trades", 1)
	pipe.HIncrByFloat(ctx, globalKey, "floor_total", trade.FloorUSD)
	pipe.HIncrByFloat(ctx, globalKey, "bid_total", trade.BidUSD)
	pipe.HIncrByFloat(ctx, globalKey, "profit_total", trade.ProfitUSD)
	pipe.Expire(ctx, globalKey, 7*24*time.Hour) // Храним 7 дней

	// Счетчики по DSP
	dspKey := fmt.Sprintf("ARB:DSP:%s:%s", dateKey, trade.DSP)
	pipe.HIncrBy(ctx, dspKey, "trades", 1)
	pipe.HIncrByFloat(ctx, dspKey, "profit_total", trade.ProfitUSD)
	pipe.Expire(ctx, dspKey, 7*24*time.Hour)

	// Счетчики по сегменту
	segKey := fmt.Sprintf("ARB:SEG:%s:%s", dateKey, trade.Segment)
	pipe.HIncrBy(ctx, segKey, "trades", 1)
	pipe.HIncrByFloat(ctx, segKey, "profit_total", trade.ProfitUSD)
	pipe.Expire(ctx, segKey, 7*24*time.Hour)

	_, err := pipe.Exec(ctx)
	return err
}

// writeToClickHouse записывает сделку в ClickHouse
func (t *RedisProfitTracker) writeToClickHouse(ctx context.Context, trade *Trade) error {
	query := `
		INSERT INTO rtb.arbitrage_trades (
			timestamp, request_id, segment, ssp, dsp,
			floor_usd, bid_usd, profit_usd, won_ssp, won_dsp
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`

	err := t.ch.Exec(ctx, query,
		trade.Timestamp,
		trade.RequestID,
		trade.Segment,
		trade.SSP,
		trade.DSP,
		trade.FloorUSD,
		trade.BidUSD,
		trade.ProfitUSD,
		trade.WonSSP,
		trade.WonDSP,
	)

	if err != nil {
		return fmt.Errorf("clickhouse insert failed: %w", err)
	}

	return nil
}

// GetDailyStats возвращает статистику за день из Redis
func (t *RedisProfitTracker) GetDailyStats(ctx context.Context, date time.Time) (*DailyStats, error) {
	dateKey := date.Format("2006-01-02")
	globalKey := fmt.Sprintf("ARB:DAILY:%s", dateKey)

	data, err := t.rdb.HGetAll(ctx, globalKey).Result()
	if err != nil {
		return nil, fmt.Errorf("redis hgetall failed: %w", err)
	}

	if len(data) == 0 {
		return &DailyStats{Date: date}, nil
	}

	stats := &DailyStats{Date: date}

	if v, ok := data["trades"]; ok {
		fmt.Sscanf(v, "%d", &stats.Trades)
	}
	if v, ok := data["floor_total"]; ok {
		fmt.Sscanf(v, "%f", &stats.FloorTotal)
	}
	if v, ok := data["bid_total"]; ok {
		fmt.Sscanf(v, "%f", &stats.BidTotal)
	}
	if v, ok := data["profit_total"]; ok {
		fmt.Sscanf(v, "%f", &stats.ProfitTotal)
	}

	return stats, nil
}

// DailyStats содержит дневную статистику
type DailyStats struct {
	Date        time.Time
	Trades      int64
	FloorTotal  float64
	BidTotal    float64
	ProfitTotal float64
}

// GetTopDSPsByProfit возвращает топ DSP по прибыли за период
func (t *RedisProfitTracker) GetTopDSPsByProfit(ctx context.Context, startDate, endDate time.Time, limit int) ([]DSPStats, error) {
	query := `
		SELECT
			dsp,
			count() AS trades,
			sum(floor_usd) AS floor_total,
			sum(bid_usd) AS bid_total,
			sum(profit_usd) AS profit_total,
			avg(profit_usd) AS profit_avg
		FROM rtb.arbitrage_trades
		WHERE timestamp BETWEEN ? AND ?
		GROUP BY dsp
		ORDER BY profit_total DESC
		LIMIT ?
	`

	rows, err := t.ch.Query(ctx, query, startDate, endDate, limit)
	if err != nil {
		return nil, fmt.Errorf("clickhouse query failed: %w", err)
	}
	defer rows.Close()

	var results []DSPStats

	for rows.Next() {
		var s DSPStats
		if err := rows.Scan(&s.DSP, &s.Trades, &s.FloorTotal, &s.BidTotal, &s.ProfitTotal, &s.ProfitAvg); err != nil {
			log.Printf("[ProfitTracker] Row scan error: %v", err)
			continue
		}
		results = append(results, s)
	}

	return results, nil
}

// DSPStats содержит статистику по DSP
type DSPStats struct {
	DSP         string
	Trades      int64
	FloorTotal  float64
	BidTotal    float64
	ProfitTotal float64
	ProfitAvg   float64
}

// CreateClickHouseTable создает таблицу для хранения арбитражных сделок
func CreateClickHouseTable(ctx context.Context, ch clickhouse.Conn) error {
	query := `
		CREATE TABLE IF NOT EXISTS rtb.arbitrage_trades (
			timestamp DateTime,
			request_id String,
			segment String,
			ssp String,
			dsp String,
			floor_usd Float64,
			bid_usd Float64,
			profit_usd Float64,
			won_ssp UInt8,
			won_dsp UInt8
		) ENGINE = MergeTree()
		PARTITION BY toYYYYMM(timestamp)
		ORDER BY (timestamp, dsp, segment)
		TTL timestamp + INTERVAL 90 DAY
	`

	return ch.Exec(ctx, query)
}
