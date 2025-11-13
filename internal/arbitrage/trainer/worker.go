package trainer

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"rtb-exchange/internal/arbitrage/policy"
	"rtb-exchange/internal/arbitrage/store"
)

// Worker обучает модель арбитража на основе данных из ClickHouse
type Worker struct {
	ch        clickhouse.Conn
	store     store.Store
	interval  time.Duration
	lookback  time.Duration
	minCalls  uint64
}

// NewWorker создает новый воркер для обучения
func NewWorker(ch clickhouse.Conn, st store.Store, interval, lookback time.Duration, minCalls uint64) *Worker {
	return &Worker{
		ch:       ch,
		store:    st,
		interval: interval,
		lookback: lookback,
		minCalls: minCalls,
	}
}

// SegmentStats содержит агрегированную статистику по сегменту и DSP
type SegmentStats struct {
	Seg       string
	DSP       string
	Calls     uint64
	Wins      uint64
	Reward    float64
	LatP95    float64
	WinRate   float64
}

// Run запускает воркер в бесконечном цикле
func (w *Worker) Run(ctx context.Context) error {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()

	log.Printf("[Trainer] Starting trainer worker: interval=%v lookback=%v minCalls=%d",
		w.interval, w.lookback, w.minCalls)

	// Первый запуск сразу
	if err := w.trainOnce(ctx); err != nil {
		log.Printf("[Trainer] Initial training failed: %v", err)
	}

	for {
		select {
		case <-ctx.Done():
			log.Printf("[Trainer] Stopping trainer worker")
			return ctx.Err()

		case <-ticker.C:
			if err := w.trainOnce(ctx); err != nil {
				log.Printf("[Trainer] Training iteration failed: %v", err)
			}
		}
	}
}

// trainOnce выполняет одну итерацию обучения
func (w *Worker) trainOnce(ctx context.Context) error {
	start := time.Now()

	// Загружаем агрегированные данные из ClickHouse
	stats, err := w.fetchStatsFromCH(ctx)
	if err != nil {
		return fmt.Errorf("fetch stats failed: %w", err)
	}

	log.Printf("[Trainer] Fetched %d segment-DSP pairs from ClickHouse in %v",
		len(stats), time.Since(start))

	if len(stats) == 0 {
		log.Printf("[Trainer] No stats to process")
		return nil
	}

	// Группируем по сегментам
	segmentArms := w.groupBySegment(stats)

	// Сохраняем в Redis
	saved := 0
	for seg, arms := range segmentArms {
		if err := w.store.SaveArms(ctx, seg, arms); err != nil {
			log.Printf("[Trainer] Failed to save arms for seg=%s: %v", seg, err)
			continue
		}
		saved++
	}

	log.Printf("[Trainer] Saved %d segments to Redis in %v (total time: %v)",
		saved, time.Since(start), time.Since(start))

	return nil
}

// fetchStatsFromCH загружает агрегированную статистику из ClickHouse
func (w *Worker) fetchStatsFromCH(ctx context.Context) ([]SegmentStats, error) {
	query := `
		SELECT
			concat(country, '|', os, '|', device_type, '|', slot_id) AS seg,
			dsp_name,
			count() AS calls,
			countIf(event_type = 'win') AS wins,
			avgIf(price_usd, event_type = 'win') AS reward,
			quantileExactWeighted(0.95)(latency_ms, 1) AS lat_p95
		FROM rtb.events
		WHERE
			timestamp > now() - INTERVAL ? MINUTE
			AND event_type IN ('bid_request', 'win')
		GROUP BY seg, dsp_name
		HAVING calls >= ?
		ORDER BY seg, calls DESC
	`

	rows, err := w.ch.Query(ctx, query, int(w.lookback.Minutes()), w.minCalls)
	if err != nil {
		return nil, fmt.Errorf("clickhouse query failed: %w", err)
	}
	defer rows.Close()

	var stats []SegmentStats

	for rows.Next() {
		var s SegmentStats
		if err := rows.Scan(&s.Seg, &s.DSP, &s.Calls, &s.Wins, &s.Reward, &s.LatP95); err != nil {
			log.Printf("[Trainer] Row scan error: %v", err)
			continue
		}

		// Вычисляем WinRate
		if s.Calls > 0 {
			s.WinRate = float64(s.Wins) / float64(s.Calls)
		}

		stats = append(stats, s)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows iteration error: %w", err)
	}

	return stats, nil
}

// groupBySegment группирует статистику по сегментам
func (w *Worker) groupBySegment(stats []SegmentStats) map[string]policy.Arms {
	result := make(map[string]policy.Arms)

	for _, s := range stats {
		if _, exists := result[s.Seg]; !exists {
			result[s.Seg] = make(policy.Arms)
		}

		// Конвертируем в формат ArmStat
		result[s.Seg][s.DSP] = &policy.ArmStat{
			Calls:     s.Calls,
			Reward:    s.Reward * float64(s.Wins), // Суммарный reward
			LatencyMS: s.LatP95,
			WinRate:   s.WinRate,
		}
	}

	return result
}

// FetchStatsFromCHSimple - упрощенная версия для тестирования без таблицы events
// Использует mock данные или существующую таблицу bids/wins
func (w *Worker) FetchStatsFromCHSimple(ctx context.Context) ([]SegmentStats, error) {
	// Попробуем использовать существующие таблицы bids и wins
	query := `
		WITH bid_stats AS (
			SELECT
				concat(country, '|', os, '|', device, '|', slot) AS seg,
				dsp AS dsp_name,
				count() AS calls,
				avg(latency_ms) AS lat_avg
			FROM rtb.bids
			WHERE ts > now() - INTERVAL ? MINUTE
			GROUP BY seg, dsp_name
		),
		win_stats AS (
			SELECT
				concat(country, '|', os, '|', device, '|', slot) AS seg,
				dsp AS dsp_name,
				count() AS wins,
				avg(price_usd) AS reward
			FROM rtb.wins
			WHERE ts > now() - INTERVAL ? MINUTE
			GROUP BY seg, dsp_name
		)
		SELECT
			b.seg,
			b.dsp_name,
			b.calls,
			COALESCE(w.wins, 0) AS wins,
			COALESCE(w.reward, 0.0) AS reward,
			b.lat_avg AS lat_p95
		FROM bid_stats b
		LEFT JOIN win_stats w ON b.seg = w.seg AND b.dsp_name = w.dsp_name
		WHERE b.calls >= ?
		ORDER BY b.seg, b.calls DESC
	`

	lookbackMin := int(w.lookback.Minutes())

	rows, err := w.ch.Query(ctx, query, lookbackMin, lookbackMin, w.minCalls)
	if err != nil {
		return nil, fmt.Errorf("clickhouse query failed: %w", err)
	}
	defer rows.Close()

	var stats []SegmentStats

	for rows.Next() {
		var s SegmentStats
		if err := rows.Scan(&s.Seg, &s.DSP, &s.Calls, &s.Wins, &s.Reward, &s.LatP95); err != nil {
			log.Printf("[Trainer] Row scan error: %v", err)
			continue
		}

		// Вычисляем WinRate
		if s.Calls > 0 {
			s.WinRate = float64(s.Wins) / float64(s.Calls)
		}

		stats = append(stats, s)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows iteration error: %w", err)
	}

	return stats, nil
}
