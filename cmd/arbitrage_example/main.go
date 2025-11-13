package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/redis/go-redis/v9"

	"rtb-exchange/internal/arbitrage"
	"rtb-exchange/internal/arbitrage/policy"
	"rtb-exchange/internal/arbitrage/store"
	"rtb-exchange/internal/arbitrage/trainer"
	"rtb-exchange/internal/openrtb"
)

func main() {
	ctx := context.Background()

	// 1. Подключение к Redis
	rdb := redis.NewClient(&redis.Options{
		Addr:     "localhost:6379",
		Password: "",
		DB:       0,
	})

	// Проверка подключения
	if err := rdb.Ping(ctx).Err(); err != nil {
		log.Fatalf("❌ Failed to connect to Redis: %v", err)
	}
	log.Println("✅ Connected to Redis")

	// 2. Подключение к ClickHouse
	ch, err := clickhouse.Open(&clickhouse.Options{
		Addr: []string{"localhost:9000"},
	})
	if err != nil {
		log.Fatalf("❌ Failed to connect to ClickHouse: %v", err)
	}
	log.Println("✅ Connected to ClickHouse")

	// 3. Создание таблицы для арбитража
	if err := arbitrage.CreateClickHouseTable(ctx, ch); err != nil {
		log.Printf("⚠️  Warning: failed to create table: %v", err)
	} else {
		log.Println("✅ Arbitrage table created/verified")
	}

	// 4. Инициализация компонентов
	redisStore := store.NewRedisStore(rdb, 30*time.Minute)
	log.Println("✅ Redis store initialized")

	// UCB политика с кастомными параметрами
	ucbPolicy := policy.NewUCBWithConfig(
		50,   // MinCalls: холодный старт
		70,   // BaseTimeoutMS: базовый таймаут
		3,    // MaxDSP: максимум 3 DSP одновременно
		0.05, // ExploreRate: 5% трафика на исследование
	)
	log.Println("✅ UCB policy initialized")

	arbiter := arbitrage.NewArbiter(redisStore, ucbPolicy)
	log.Println("✅ Arbiter initialized")

	// 5. Запуск тренера (фоновый воркер)
	worker := trainer.NewWorker(
		ch,
		redisStore,
		1*time.Minute,  // интервал обновления
		15*time.Minute, // окно данных
		50,             // минимальное количество вызовов
	)

	go func() {
		log.Println("🚀 Starting trainer worker...")
		if err := worker.Run(ctx); err != nil {
			log.Printf("⚠️  Trainer stopped: %v", err)
		}
	}()

	// 6. Profit tracker
	profitTracker := arbitrage.NewRedisProfitTracker(rdb, ch)
	log.Println("✅ Profit tracker initialized")

	// 7. DSP Client (mock для примера)
	dspClient := &MockDSPClient{}
	log.Println("✅ DSP client initialized (mock)")

	// 8. SSP Bid Handler
	sspHandler := arbitrage.NewSSPBidHandler(
		arbiter,
		dspClient,
		profitTracker,
		0.1, // минимальная маржа 10%
	)
	log.Println("✅ SSP bid handler initialized")

	// 9. HTTP роуты
	http.HandleFunc("/bid", sspHandler.HandleBid)
	http.HandleFunc("/health", healthHandler)
	http.HandleFunc("/stats", statsHandler(profitTracker))

	// 10. Запуск сервера
	addr := ":8080"
	log.Printf("🚀 Arbitrage system started on %s\n", addr)
	log.Printf("📊 Endpoints:\n")
	log.Printf("   POST /bid      - SSP bid requests\n")
	log.Printf("   GET  /health   - Health check\n")
	log.Printf("   GET  /stats    - Daily statistics\n")

	if err := http.ListenAndServe(addr, nil); err != nil {
		log.Fatalf("❌ Server failed: %v", err)
	}
}

// MockDSPClient для примера
type MockDSPClient struct{}

func (m *MockDSPClient) SendBidRequest(ctx context.Context, dsp string, req *openrtb.OpenRTBRequest, timeoutMS int) (*openrtb.Bid, error) {
	// Симуляция задержки
	time.Sleep(time.Duration(timeoutMS/2) * time.Millisecond)

	// Возвращаем bid в 2-3 раза выше floor
	floor := req.Imp[0].BidFloor
	bidPrice := floor * (2.0 + float64(len(dsp))/10.0) // Разные цены для разных DSP

	return &openrtb.Bid{
		ID:    "bid_" + dsp,
		ImpID: req.Imp[0].ID,
		Price: bidPrice,
		AdM:   "<html><body>Mock Ad for " + dsp + "</body></html>",
		NURL:  "https://example.com/win?price=${AUCTION_PRICE}",
	}, nil
}

// healthHandler возвращает статус здоровья
func healthHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"status": "ok",
		"time":   time.Now().Format(time.RFC3339),
	})
}

// statsHandler возвращает дневную статистику
func statsHandler(tracker *arbitrage.RedisProfitTracker) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		// Получаем статистику за сегодня
		stats, err := tracker.GetDailyStats(ctx, time.Now())
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(stats)
	}
}
