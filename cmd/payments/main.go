package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	_ "github.com/lib/pq"

	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/payment"
)

var (
	configPath = flag.String("config", "config.yaml", "path to config file")
	port       = flag.String("port", "8080", "HTTP port")
)

func main() {
	flag.Parse()

	log.Printf("🚀 Starting payments-service...")
	log.Printf("   Port: %s", *port)
	log.Printf("   Config: %s", *configPath)

	// ============================================================
	// 1. Загрузка конфигурации
	// ============================================================

	cfg, err := loadConfig()
	if err != nil {
		log.Fatalf("❌ Failed to load config: %v", err)
	}

	log.Printf("✓ Configuration loaded")
	log.Printf("  - Robokassa: %s (test: %v)", cfg.MerchantLogin, cfg.IsTest)
	log.Printf("  - Signature algorithm: %s", cfg.SignatureAlg)

	// ============================================================
	// 2. Подключение к PostgreSQL
	// ============================================================

	db, err := connectDatabase(cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("❌ Failed to connect to database: %v", err)
	}
	defer db.Close()

	log.Printf("✓ Database connected")

	// ============================================================
	// 3. Инициализация сервисов
	// ============================================================

	// Robokassa service
	robokassaSvc := payment.NewRobokassaService(&payment.RobokassaConfig{
		MerchantLogin: cfg.MerchantLogin,
		Password1:     cfg.Password1,
		Password2:     cfg.Password2,
		SignatureAlg:  cfg.SignatureAlg,
		IsTest:        cfg.IsTest,
		SuccessURL:    cfg.SuccessURL,
		FailURL:       cfg.FailURL,
		ResultURL:     cfg.ResultURL,
		Currency:      cfg.Currency,
	}, db)

	// Payment service
	paymentSvc := payment.NewPaymentServiceV2(robokassaSvc, db)

	// Invoice service
	invoiceSvc := payment.NewInvoiceService(db)

	log.Printf("✓ Services initialized")

	// ============================================================
	// 4. HTTP маршруты
	// ============================================================

	mux := http.NewServeMux()

	// Health check
	mux.HandleFunc("/health", handleHealth(db))

	// Robokassa endpoints
	mux.HandleFunc("/api/payments/robokassa/init", paymentSvc.HandleRobokassaInit)
	mux.HandleFunc("/api/payments/robokassa/result", paymentSvc.HandleRobokassaResult)
	mux.HandleFunc("/pay/success", paymentSvc.HandleRobokassaSuccess)
	mux.HandleFunc("/pay/fail", paymentSvc.HandleRobokassaFail)

	// Invoice API (для демо)
	mux.HandleFunc("/api/invoices/create", handleCreateInvoice(invoiceSvc))
	mux.HandleFunc("/api/invoices/list", handleListInvoices(invoiceSvc))

	log.Printf("✓ Routes registered:")
	log.Printf("  - POST /api/payments/robokassa/init")
	log.Printf("  - POST /api/payments/robokassa/result (webhook)")
	log.Printf("  - GET  /pay/success")
	log.Printf("  - GET  /pay/fail")
	log.Printf("  - POST /api/invoices/create")
	log.Printf("  - GET  /api/invoices/list")
	log.Printf("  - GET  /health")

	// ============================================================
	// 5. HTTP сервер
	// ============================================================

	server := &http.Server{
		Addr:         ":" + *port,
		Handler:      loggingMiddleware(mux),
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	// Graceful shutdown
	go func() {
		sigint := make(chan os.Signal, 1)
		signal.Notify(sigint, os.Interrupt, syscall.SIGTERM)
		<-sigint

		log.Printf("🛑 Shutting down server...")

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		if err := server.Shutdown(ctx); err != nil {
			log.Printf("❌ Server shutdown error: %v", err)
		}

		log.Printf("✓ Server stopped gracefully")
	}()

	// Запуск сервера
	log.Printf("🌐 Server listening on port %s", *port)
	log.Printf("✅ Payments-service ready!")
	log.Printf("")

	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("❌ Server error: %v", err)
	}
}

// ============================================================
// ВСПОМОГАТЕЛЬНЫЕ ФУНКЦИИ
// ============================================================

// Config конфигурация приложения
type Config struct {
	DatabaseURL   string
	MerchantLogin string
	Password1     string
	Password2     string
	SignatureAlg  string
	IsTest        bool
	SuccessURL    string
	FailURL       string
	ResultURL     string
	Currency      string
}

// loadConfig загружает конфигурацию из переменных окружения
func loadConfig() (*Config, error) {
	cfg := &Config{
		DatabaseURL:   getEnv("DATABASE_URL", ""),
		MerchantLogin: getEnv("ROBOKASSA_MERCHANT_LOGIN", ""),
		Password1:     getEnv("ROBOKASSA_PASSWORD1", ""),
		Password2:     getEnv("ROBOKASSA_PASSWORD2", ""),
		SignatureAlg:  getEnv("ROBOKASSA_SIGNATURE_ALG", "SHA256"),
		IsTest:        getEnv("ROBOKASSA_IS_TEST", "false") == "true",
		SuccessURL:    getEnv("ROBOKASSA_SUCCESS_URL", ""),
		FailURL:       getEnv("ROBOKASSA_FAIL_URL", ""),
		ResultURL:     getEnv("ROBOKASSA_RESULT_URL", ""),
		Currency:      getEnv("ROBOKASSA_CURRENCY", "RUB"),
	}

	// Валидация обязательных параметров
	if cfg.DatabaseURL == "" {
		return nil, fmt.Errorf("DATABASE_URL is required")
	}

	if cfg.MerchantLogin == "" || cfg.Password1 == "" || cfg.Password2 == "" {
		return nil, fmt.Errorf("Robokassa credentials are required")
	}

	return cfg, nil
}

// connectDatabase подключается к PostgreSQL
func connectDatabase(databaseURL string) (*sql.DB, error) {
	db, err := sql.Open("postgres", databaseURL)
	if err != nil {
		return nil, err
	}

	// Настройка connection pool
	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(5 * time.Minute)

	// Проверка подключения
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := db.PingContext(ctx); err != nil {
		return nil, err
	}

	return db, nil
}

// handleHealth обрабатывает /health
func handleHealth(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Проверка БД
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()

		if err := db.PingContext(ctx); err != nil {
			http.Error(w, `{"status":"unhealthy","database":"down"}`, http.StatusServiceUnavailable)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"ok","database":"up"}`))
	}
}

// handleCreateInvoice обрабатывает POST /api/invoices/create
func handleCreateInvoice(svc *payment.InvoiceService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		// TODO: implement
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"success":true,"message":"Invoice creation endpoint"}`))
	}
}

// handleListInvoices обрабатывает GET /api/invoices/list
func handleListInvoices(svc *payment.InvoiceService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}

		// TODO: implement
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"success":true,"invoices":[]}`))
	}
}

// loggingMiddleware логирует все HTTP запросы
func loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		// Обертка для захвата status code
		wrapped := &responseWriter{ResponseWriter: w, statusCode: http.StatusOK}

		next.ServeHTTP(wrapped, r)

		duration := time.Since(start)

		log.Printf("[%s] %s %s - %d (%v)",
			r.Method,
			r.URL.Path,
			r.RemoteAddr,
			wrapped.statusCode,
			duration,
		)
	})
}

type responseWriter struct {
	http.ResponseWriter
	statusCode int
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.statusCode = code
	rw.ResponseWriter.WriteHeader(code)
}

// getEnv получает переменную окружения с дефолтным значением
func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}
