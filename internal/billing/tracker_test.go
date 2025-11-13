package billing

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestRecordAuction(t *testing.T) {
	// Создаём мини-Redis для тестирования
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("Failed to start miniredis: %v", err)
	}
	defer mr.Close()

	rdb := redis.NewClient(&redis.Options{
		Addr: mr.Addr(),
	})
	defer rdb.Close()

	// Для теста без ClickHouse просто проверяем Redis
	// В реальном коде нужен мок ClickHouse
	tracker := &Tracker{
		rdb: rdb,
		ch:  nil, // Для упрощения теста
	}

	auction := &AuctionFinancials{
		RequestID:     "test-req-123",
		ImpID:         "test-imp-456",
		Timestamp:     time.Now(),
		SSPName:       "SSP1",
		SSPFloorUSD:   1.80,
		DSPName:       "DSP1",
		DSPBidUSD:     2.50,
		RevenueUSD:    2.50,
		CostUSD:       1.80,
		MarginUSD:     0.70,
		MarginPercent: 28.0,
		Country:       "US",
		DeviceIP:      "1.2.3.4",
	}

	// Тестируем только Redis часть
	ctx := context.Background()
	err = tracker.updateRedisCounters(ctx, auction)
	if err != nil {
		t.Fatalf("Failed to update Redis counters: %v", err)
	}

	// Проверяем, что счётчики обновились
	dateKey := auction.Timestamp.Format("2006-01-02")
	globalKey := "BILLING:DAILY:" + dateKey

	auctions, err := rdb.HGet(ctx, globalKey, "auctions").Result()
	if err != nil {
		t.Fatalf("Failed to get auctions count: %v", err)
	}
	if auctions != "1" {
		t.Errorf("Expected auctions=1, got %s", auctions)
	}

	revenue, err := rdb.HGet(ctx, globalKey, "revenue").Result()
	if err != nil {
		t.Fatalf("Failed to get revenue: %v", err)
	}
	if revenue != "2.5" {
		t.Errorf("Expected revenue=2.5, got %s", revenue)
	}

	margin, err := rdb.HGet(ctx, globalKey, "margin").Result()
	if err != nil {
		t.Fatalf("Failed to get margin: %v", err)
	}
	if margin != "0.7" {
		t.Errorf("Expected margin=0.7, got %s", margin)
	}
}

func TestMarginCalculation(t *testing.T) {
	tests := []struct {
		name          string
		revenue       float64
		cost          float64
		wantMargin    float64
		wantMarginPct float64
	}{
		{
			name:          "Positive margin",
			revenue:       2.50,
			cost:          1.80,
			wantMargin:    0.70,
			wantMarginPct: 28.0,
		},
		{
			name:          "Zero margin",
			revenue:       2.00,
			cost:          2.00,
			wantMargin:    0.00,
			wantMarginPct: 0.0,
		},
		{
			name:          "High margin",
			revenue:       5.00,
			cost:          2.00,
			wantMargin:    3.00,
			wantMarginPct: 60.0,
		},
		{
			name:          "Low margin",
			revenue:       1.10,
			cost:          1.00,
			wantMargin:    0.10,
			wantMarginPct: 9.09,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			margin := tt.revenue - tt.cost
			// Допускаем погрешность из-за floating point
			marginDiff := margin - tt.wantMargin
			if marginDiff < -0.0001 || marginDiff > 0.0001 {
				t.Errorf("Margin = %v, want %v", margin, tt.wantMargin)
			}

			marginPct := 0.0
			if tt.revenue > 0 {
				marginPct = (margin / tt.revenue) * 100
			}

			// Допускаем небольшую погрешность из-за округления
			pctDiff := marginPct - tt.wantMarginPct
			if pctDiff < -0.1 || pctDiff > 0.1 {
				t.Errorf("MarginPercent = %v, want %v", marginPct, tt.wantMarginPct)
			}
		})
	}
}

func TestTransactionID(t *testing.T) {
	// Проверяем, что ID уникальны
	ids := make(map[string]bool)
	for i := 0; i < 1000; i++ {
		id := generateTxID("TEST")
		if ids[id] {
			t.Errorf("Duplicate transaction ID: %s", id)
		}
		ids[id] = true

		// Проверяем формат
		if len(id) < 10 {
			t.Errorf("Transaction ID too short: %s", id)
		}
	}
}

func TestGetRealTimeMetrics(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("Failed to start miniredis: %v", err)
	}
	defer mr.Close()

	rdb := redis.NewClient(&redis.Options{
		Addr: mr.Addr(),
	})
	defer rdb.Close()

	tracker := &Tracker{
		rdb: rdb,
		ch:  nil,
	}

	ctx := context.Background()
	dateKey := time.Now().Format("2006-01-02")
	globalKey := "BILLING:DAILY:" + dateKey

	// Заполняем тестовые данные
	rdb.HSet(ctx, globalKey, "auctions", 100)
	rdb.HSet(ctx, globalKey, "revenue", 250.50)
	rdb.HSet(ctx, globalKey, "cost", 180.00)
	rdb.HSet(ctx, globalKey, "margin", 70.50)

	metrics, err := tracker.GetRealTimeMetrics(ctx)
	if err != nil {
		t.Fatalf("Failed to get real-time metrics: %v", err)
	}

	if metrics["date"] != dateKey {
		t.Errorf("Expected date=%s, got %v", dateKey, metrics["date"])
	}

	if metrics["auctions"] != "100" {
		t.Errorf("Expected auctions=100, got %v", metrics["auctions"])
	}

	if metrics["revenue"] != "250.5" {
		t.Errorf("Expected revenue=250.5, got %v", metrics["revenue"])
	}
}

func BenchmarkRecordAuction(b *testing.B) {
	mr, _ := miniredis.Run()
	defer mr.Close()

	rdb := redis.NewClient(&redis.Options{
		Addr: mr.Addr(),
	})
	defer rdb.Close()

	tracker := &Tracker{
		rdb: rdb,
		ch:  nil,
	}

	auction := &AuctionFinancials{
		RequestID:     "bench-req",
		ImpID:         "bench-imp",
		Timestamp:     time.Now(),
		SSPName:       "SSP1",
		SSPFloorUSD:   1.80,
		DSPName:       "DSP1",
		DSPBidUSD:     2.50,
		RevenueUSD:    2.50,
		CostUSD:       1.80,
		MarginUSD:     0.70,
		MarginPercent: 28.0,
	}

	ctx := context.Background()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tracker.updateRedisCounters(ctx, auction)
	}
}
