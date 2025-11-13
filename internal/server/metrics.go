package server

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/storage"
)

// MetricsHandler экспортирует метрики в формате Prometheus
// Данные берутся из ClickHouse для мониторинга
func MetricsHandler(chStore *storage.ClickHouseStorage) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")

		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()

		// Если ClickHouse не подключён, возвращаем базовые метрики
		if chStore == nil {
			fmt.Fprintf(w, "# HELP rtb_clickhouse_connected ClickHouse connection status\n")
			fmt.Fprintf(w, "# TYPE rtb_clickhouse_connected gauge\n")
			fmt.Fprintf(w, "rtb_clickhouse_connected 0\n")
			return
		}

		fmt.Fprintf(w, "# HELP rtb_clickhouse_connected ClickHouse connection status\n")
		fmt.Fprintf(w, "# TYPE rtb_clickhouse_connected gauge\n")
		fmt.Fprintf(w, "rtb_clickhouse_connected 1\n")

		// Метрика: Общее количество аукционов
		if count := getAuctionsTotal(ctx, chStore); count >= 0 {
			fmt.Fprintf(w, "# HELP rtb_auctions_total Total number of auctions\n")
			fmt.Fprintf(w, "# TYPE rtb_auctions_total counter\n")
			fmt.Fprintf(w, "rtb_auctions_total %d\n", count)
		}

		// Метрика: Аукционы за последний час
		if count := getAuctionsLastHour(ctx, chStore); count >= 0 {
			fmt.Fprintf(w, "# HELP rtb_auctions_last_hour Auctions in last hour\n")
			fmt.Fprintf(w, "# TYPE rtb_auctions_last_hour gauge\n")
			fmt.Fprintf(w, "rtb_auctions_last_hour %d\n", count)
		}

		// Метрика: Общее количество запросов
		if count := getBidRequestsTotal(ctx, chStore); count >= 0 {
			fmt.Fprintf(w, "# HELP rtb_bid_requests_total Total bid requests\n")
			fmt.Fprintf(w, "# TYPE rtb_bid_requests_total counter\n")
			fmt.Fprintf(w, "rtb_bid_requests_total %d\n", count)
		}

		// Метрика: Общее количество ответов
		if count := getBidResponsesTotal(ctx, chStore); count >= 0 {
			fmt.Fprintf(w, "# HELP rtb_bid_responses_total Total bid responses\n")
			fmt.Fprintf(w, "# TYPE rtb_bid_responses_total counter\n")
			fmt.Fprintf(w, "rtb_bid_responses_total %d\n", count)
		}

		// Метрика: Общее количество побед
		if count := getWinsTotal(ctx, chStore); count >= 0 {
			fmt.Fprintf(w, "# HELP rtb_wins_total Total number of wins\n")
			fmt.Fprintf(w, "# TYPE rtb_wins_total counter\n")
			fmt.Fprintf(w, "rtb_wins_total %d\n", count)
		}

		// Метрика: Количество активных DSP
		if count := getActiveDSPsCount(ctx, chStore); count >= 0 {
			fmt.Fprintf(w, "# HELP rtb_active_dsps Number of active DSPs\n")
			fmt.Fprintf(w, "# TYPE rtb_active_dsps gauge\n")
			fmt.Fprintf(w, "rtb_active_dsps %d\n", count)
		}

		// Метрики по DSP: ответы и победы
		dspStats := getDSPStats(ctx, chStore)
		if len(dspStats) > 0 {
			fmt.Fprintf(w, "# HELP rtb_dsp_responses_total DSP responses by name\n")
			fmt.Fprintf(w, "# TYPE rtb_dsp_responses_total counter\n")
			fmt.Fprintf(w, "# HELP rtb_dsp_wins_total DSP wins by name\n")
			fmt.Fprintf(w, "# TYPE rtb_dsp_wins_total counter\n")

			for _, stat := range dspStats {
				fmt.Fprintf(w, "rtb_dsp_responses_total{dsp=\"%s\"} %d\n", stat.DSPName, stat.Responses)
				fmt.Fprintf(w, "rtb_dsp_wins_total{dsp=\"%s\"} %d\n", stat.DSPName, stat.Wins)
			}
		}

		// Метрики логов по уровням
		logStats := getLogStats(ctx, chStore)
		if len(logStats) > 0 {
			fmt.Fprintf(w, "# HELP rtb_logs_total Log entries by level\n")
			fmt.Fprintf(w, "# TYPE rtb_logs_total counter\n")

			for _, stat := range logStats {
				fmt.Fprintf(w, "rtb_logs_total{level=\"%s\"} %d\n", stat.Level, stat.Count)
			}
		}

		// Метрики антифрода
		if count := getAntifraudBlocksTotal(ctx, chStore); count >= 0 {
			fmt.Fprintf(w, "# HELP rtb_antifraud_blocks_total Total antifraud blocks\n")
			fmt.Fprintf(w, "# TYPE rtb_antifraud_blocks_total counter\n")
			fmt.Fprintf(w, "rtb_antifraud_blocks_total %d\n", count)
		}

		// Метрика: Win rate (процент побед)
		if winRate := getWinRate(ctx, chStore); winRate >= 0 {
			fmt.Fprintf(w, "# HELP rtb_win_rate Win rate percentage\n")
			fmt.Fprintf(w, "# TYPE rtb_win_rate gauge\n")
			fmt.Fprintf(w, "rtb_win_rate %.2f\n", winRate)
		}

		// Метрика: Средняя цена победы
		if avgPrice := getAvgWinPrice(ctx, chStore); avgPrice >= 0 {
			fmt.Fprintf(w, "# HELP rtb_avg_win_price Average win price\n")
			fmt.Fprintf(w, "# TYPE rtb_avg_win_price gauge\n")
			fmt.Fprintf(w, "rtb_avg_win_price %.4f\n", avgPrice)
		}
	}
}

// Вспомогательные функции для получения метрик из ClickHouse

func getAuctionsTotal(ctx context.Context, chStore *storage.ClickHouseStorage) int64 {
	conn := chStore.GetConn()
	if conn == nil {
		return -1
	}

	var count uint64
	err := conn.QueryRow(ctx, "SELECT count() FROM rtb.auctions").Scan(&count)
	if err != nil {
		return -1
	}
	return int64(count)
}

func getAuctionsLastHour(ctx context.Context, chStore *storage.ClickHouseStorage) int64 {
	conn := chStore.GetConn()
	if conn == nil {
		return -1
	}

	var count uint64
	err := conn.QueryRow(ctx, "SELECT count() FROM rtb.auctions WHERE timestamp >= now() - INTERVAL 1 HOUR").Scan(&count)
	if err != nil {
		return -1
	}
	return int64(count)
}

func getBidRequestsTotal(ctx context.Context, chStore *storage.ClickHouseStorage) int64 {
	conn := chStore.GetConn()
	if conn == nil {
		return -1
	}

	var count uint64
	err := conn.QueryRow(ctx, "SELECT count() FROM rtb.bid_requests").Scan(&count)
	if err != nil {
		return -1
	}
	return int64(count)
}

func getBidResponsesTotal(ctx context.Context, chStore *storage.ClickHouseStorage) int64 {
	conn := chStore.GetConn()
	if conn == nil {
		return -1
	}

	var count uint64
	err := conn.QueryRow(ctx, "SELECT count() FROM rtb.bid_responses").Scan(&count)
	if err != nil {
		return -1
	}
	return int64(count)
}

func getWinsTotal(ctx context.Context, chStore *storage.ClickHouseStorage) int64 {
	conn := chStore.GetConn()
	if conn == nil {
		return -1
	}

	var count uint64
	err := conn.QueryRow(ctx, "SELECT count() FROM rtb.wins").Scan(&count)
	if err != nil {
		return -1
	}
	return int64(count)
}

func getActiveDSPsCount(ctx context.Context, chStore *storage.ClickHouseStorage) int64 {
	conn := chStore.GetConn()
	if conn == nil {
		return -1
	}

	var count uint64
	err := conn.QueryRow(ctx, "SELECT count() FROM rtb.dsp_registry WHERE status = 'active'").Scan(&count)
	if err != nil {
		return -1
	}
	return int64(count)
}

type DSPStat struct {
	DSPName   string
	Responses int64
	Wins      int64
}

func getDSPStats(ctx context.Context, chStore *storage.ClickHouseStorage) []DSPStat {
	conn := chStore.GetConn()
	if conn == nil {
		return nil
	}

	rows, err := conn.Query(ctx, `
		SELECT
			dsp_name,
			count() as total_responses,
			sum(is_winner) as wins
		FROM rtb.bid_responses
		GROUP BY dsp_name
	`)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var stats []DSPStat
	for rows.Next() {
		var stat DSPStat
		var responses, wins uint64
		if err := rows.Scan(&stat.DSPName, &responses, &wins); err != nil {
			continue
		}
		stat.Responses = int64(responses)
		stat.Wins = int64(wins)
		stats = append(stats, stat)
	}

	return stats
}

type LogStat struct {
	Level string
	Count int64
}

func getLogStats(ctx context.Context, chStore *storage.ClickHouseStorage) []LogStat {
	conn := chStore.GetConn()
	if conn == nil {
		return nil
	}

	rows, err := conn.Query(ctx, `
		SELECT level, count() as cnt
		FROM rtb.logs
		WHERE date = today()
		GROUP BY level
	`)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var stats []LogStat
	for rows.Next() {
		var stat LogStat
		var cnt uint64
		if err := rows.Scan(&stat.Level, &cnt); err != nil {
			continue
		}
		stat.Count = int64(cnt)
		stats = append(stats, stat)
	}

	return stats
}

func getAntifraudBlocksTotal(ctx context.Context, chStore *storage.ClickHouseStorage) int64 {
	conn := chStore.GetConn()
	if conn == nil {
		return -1
	}

	var count uint64
	err := conn.QueryRow(ctx, "SELECT count() FROM rtb.antifraud_logs").Scan(&count)
	if err != nil {
		return -1
	}
	return int64(count)
}

func getWinRate(ctx context.Context, chStore *storage.ClickHouseStorage) float64 {
	conn := chStore.GetConn()
	if conn == nil {
		return -1
	}

	var totalBids, totalWins uint64
	err := conn.QueryRow(ctx, "SELECT count(), sum(is_winner) FROM rtb.bid_responses").Scan(&totalBids, &totalWins)
	if err != nil || totalBids == 0 {
		return -1
	}

	return float64(totalWins) / float64(totalBids) * 100
}

func getAvgWinPrice(ctx context.Context, chStore *storage.ClickHouseStorage) float64 {
	conn := chStore.GetConn()
	if conn == nil {
		return -1
	}

	var avgPrice float64
	err := conn.QueryRow(ctx, "SELECT avg(win_price) FROM rtb.wins WHERE win_price > 0").Scan(&avgPrice)
	if err != nil {
		return -1
	}

	return avgPrice
}
