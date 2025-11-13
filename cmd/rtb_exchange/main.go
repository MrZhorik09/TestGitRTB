package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/jmoiron/sqlx"
	_ "github.com/mailru/go-clickhouse"

	"rtb-exchange/internal/cache"
	"rtb-exchange/internal/config"
	"rtb-exchange/internal/server"
)

func main() {
	fmt.Println("🚀 Запуск RTB Exchange...")

	// 1. Загрузить конфигурацию
	cfg, err := config.Load("config.yaml")
	if err != nil {
		log.Fatal("Ошибка загрузки конфигурации:", err)
	}

	// 2. Подключение к ClickHouse
	fmt.Println("📊 Подключение к ClickHouse...")
	clickhouseDB, err := connectClickHouse(cfg)
	if err != nil {
		log.Fatal("Ошибка подключения к ClickHouse:", err)
	}
	defer clickhouseDB.Close()
	fmt.Println("✅ ClickHouse подключен")

	// 3. Подключение к Redis
	fmt.Println("🔴 Подключение к Redis...")
	redisClient := connectRedis(cfg)
	defer redisClient.Close()
	fmt.Println("✅ Redis подключен")

	// 4. Создать DSP Cache
	dspCache := cache.NewDSPCache(redisClient, clickhouseDB)

	// 5. ВАЖНО: Загрузить DSP из ClickHouse в Redis при старте
	fmt.Println("\n" + "="*50)
	fmt.Println("🔄 СТАРТ ПОДА: Загрузка DSP из ClickHouse в Redis")
	fmt.Println("="*50 + "\n")

	if err := dspCache.LoadDSPsFromClickHouseToRedis(); err != nil {
		log.Fatal("❌ Критическая ошибка загрузки DSP:", err)
	}

	fmt.Println("\n" + "="*50)
	fmt.Println("✅ DSP успешно загружены в Redis")
	fmt.Println("="*50 + "\n")

	// 6. Создать RTB Server
	rtbServer := server.NewRTBServer(cfg, dspCache, redisClient, clickhouseDB)

	// 7. HTTP Router
	mux := http.NewServeMux()

	// RTB Endpoints
	mux.HandleFunc("/rtb/bid", rtbServer.HandleBidRequest)
	mux.HandleFunc("/rtb/win", rtbServer.HandleWinNotification)
	mux.HandleFunc("/rtb/loss", rtbServer.HandleLossNotification)

	// DSP Management API
	mux.HandleFunc("/api/dsps", rtbServer.HandleDSPList)          // GET - список DSP
	mux.HandleFunc("/api/dsp", rtbServer.HandleDSPCRUD)          // POST/PUT/DELETE - CRUD
	mux.HandleFunc("/api/dsp/refresh", rtbServer.HandleRefreshCache) // POST - обновить кеш

	// Health & Metrics
	mux.HandleFunc("/health", rtbServer.HandleHealth)
	mux.HandleFunc("/metrics", rtbServer.HandleMetrics)

	// 8. HTTP Server
	httpServer := &http.Server{
		Addr:         fmt.Sprintf(":%d", cfg.Server.Port),
		Handler:      mux,
		ReadTimeout:  cfg.Server.ReadTimeout,
		WriteTimeout: cfg.Server.WriteTimeout,
	}

	// 9. Graceful Shutdown
	go func() {
		fmt.Printf("\n🌐 RTB Exchange запущен на порту %d\n", cfg.Server.Port)
		fmt.Println("📡 Готов принимать bid requests")
		fmt.Println("\nEndpoints:")
		fmt.Println("  POST /rtb/bid          - Bid Request от SSP")
		fmt.Println("  GET  /rtb/win          - Win Notification")
		fmt.Println("  GET  /rtb/loss         - Loss Notification")
		fmt.Println("  GET  /api/dsps         - Список DSP")
		fmt.Println("  POST /api/dsp          - Создать DSP")
		fmt.Println("  PUT  /api/dsp          - Обновить DSP")
		fmt.Println("  DELETE /api/dsp/{id}   - Удалить DSP")
		fmt.Println("  POST /api/dsp/refresh  - Обновить кеш")
		fmt.Println("  GET  /health           - Health Check")
		fmt.Println("  GET  /metrics          - Prometheus Metrics")
		fmt.Println()

		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatal("HTTP server error:", err)
		}
	}()

	// Ожидание сигнала для graceful shutdown
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	fmt.Println("\n🛑 Получен сигнал остановки...")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := httpServer.Shutdown(ctx); err != nil {
		log.Fatal("Server forced to shutdown:", err)
	}

	fmt.Println("✅ RTB Exchange остановлен")
}

func connectClickHouse(cfg *config.Config) (*sqlx.DB, error) {
	dsn := fmt.Sprintf("http://%s:%s@%s:%d/%s",
		cfg.ClickHouse.User,
		cfg.ClickHouse.Password,
		cfg.ClickHouse.Host,
		cfg.ClickHouse.Port,
		cfg.ClickHouse.Database,
	)

	db, err := sqlx.Open("clickhouse", dsn)
	if err != nil {
		return nil, err
	}

	if err := db.Ping(); err != nil {
		return nil, err
	}

	return db, nil
}

func connectRedis(cfg *config.Config) *redis.Client {
	client := redis.NewClient(&redis.Options{
		Addr:         fmt.Sprintf("%s:%d", cfg.Redis.Host, cfg.Redis.Port),
		Password:     cfg.Redis.Password,
		DB:           cfg.Redis.DB,
		PoolSize:     cfg.Redis.PoolSize,
		MinIdleConns: 10,
		MaxRetries:   3,
		DialTimeout:  5 * time.Second,
		ReadTimeout:  3 * time.Second,
		WriteTimeout: 3 * time.Second,
	})

	ctx := context.Background()
	if err := client.Ping(ctx).Err(); err != nil {
		log.Fatal("Redis connection failed:", err)
	}

	return client
}
