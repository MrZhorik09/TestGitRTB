package arbitrage

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestRedisProfitTracker_Track(t *testing.T) {
	// Создаем мини Redis для тестов
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("Failed to start miniredis: %v", err)
	}
	defer mr.Close()

	rdb := redis.NewClient(&redis.Options{
		Addr: mr.Addr(),
	})
	defer rdb.Close()

	// Создаем tracker без ClickHouse (только Redis)
	tracker := &RedisProfitTracker{
		rdb: rdb,
		ch:  nil, // Пропускаем ClickHouse в тесте
	}

	// Создаем тестовую сделку
	trade := &Trade{
		Timestamp:  time.Now(),
		RequestID:  "test_req_123",
		Segment:    "US|iOS|mobile|banner",
		SSP:        "ssp_test",
		DSP:        "dsp_test",
		FloorUSD:   0.5,
		BidUSD:     2.0,
		ProfitUSD:  1.5,
		WonSSP:     true,
		WonDSP:     false,
	}

	ctx := context.Background()

	// Тестируем только Redis часть
	err = tracker.updateRedisCounters(ctx, trade)
	if err != nil {
		t.Fatalf("Failed to track trade: %v", err)
	}

	// Проверяем, что данные записались в Redis
	dateKey := trade.Timestamp.Format("2006-01-02")
	globalKey := "ARB:DAILY:" + dateKey

	trades, err := rdb.HGet(ctx, globalKey, "trades").Int64()
	if err != nil {
		t.Fatalf("Failed to get trades count: %v", err)
	}
	if trades != 1 {
		t.Errorf("Expected trades=1, got %d", trades)
	}

	profitTotal, err := rdb.HGet(ctx, globalKey, "profit_total").Float64()
	if err != nil {
		t.Fatalf("Failed to get profit_total: %v", err)
	}
	if profitTotal != 1.5 {
		t.Errorf("Expected profit_total=1.5, got %.2f", profitTotal)
	}
}

func TestRedisProfitTracker_GetDailyStats(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("Failed to start miniredis: %v", err)
	}
	defer mr.Close()

	rdb := redis.NewClient(&redis.Options{
		Addr: mr.Addr(),
	})
	defer rdb.Close()

	tracker := &RedisProfitTracker{
		rdb: rdb,
		ch:  nil,
	}

	ctx := context.Background()
	testDate := time.Now()

	// Добавляем несколько сделок
	for i := 0; i < 3; i++ {
		trade := &Trade{
			Timestamp:  testDate,
			RequestID:  "test_req",
			Segment:    "US|iOS|mobile|banner",
			SSP:        "ssp_test",
			DSP:        "dsp_test",
			FloorUSD:   0.5,
			BidUSD:     2.0,
			ProfitUSD:  1.5,
			WonSSP:     true,
			WonDSP:     false,
		}
		tracker.updateRedisCounters(ctx, trade)
	}

	// Получаем статистику
	stats, err := tracker.GetDailyStats(ctx, testDate)
	if err != nil {
		t.Fatalf("Failed to get daily stats: %v", err)
	}

	if stats.Trades != 3 {
		t.Errorf("Expected 3 trades, got %d", stats.Trades)
	}

	expectedProfit := 1.5 * 3
	if stats.ProfitTotal != expectedProfit {
		t.Errorf("Expected profit_total=%.2f, got %.2f", expectedProfit, stats.ProfitTotal)
	}
}

func TestRedisProfitTracker_MultipleDSPs(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("Failed to start miniredis: %v", err)
	}
	defer mr.Close()

	rdb := redis.NewClient(&redis.Options{
		Addr: mr.Addr(),
	})
	defer rdb.Close()

	tracker := &RedisProfitTracker{
		rdb: rdb,
		ch:  nil,
	}

	ctx := context.Background()
	testDate := time.Now()
	dateKey := testDate.Format("2006-01-02")

	// Добавляем сделки с разными DSP
	dsps := []struct {
		name   string
		profit float64
	}{
		{"dsp1", 2.0},
		{"dsp2", 1.5},
		{"dsp1", 1.0}, // Еще одна сделка с dsp1
	}

	for _, dsp := range dsps {
		trade := &Trade{
			Timestamp:  testDate,
			RequestID:  "test_req",
			Segment:    "US|iOS|mobile|banner",
			SSP:        "ssp_test",
			DSP:        dsp.name,
			FloorUSD:   0.5,
			BidUSD:     0.5 + dsp.profit,
			ProfitUSD:  dsp.profit,
			WonSSP:     true,
			WonDSP:     false,
		}
		tracker.updateRedisCounters(ctx, trade)
	}

	// Проверяем статистику по dsp1
	dsp1Key := "ARB:DSP:" + dateKey + ":dsp1"
	dsp1Trades, err := rdb.HGet(ctx, dsp1Key, "trades").Int64()
	if err != nil {
		t.Fatalf("Failed to get dsp1 trades: %v", err)
	}
	if dsp1Trades != 2 {
		t.Errorf("Expected dsp1 trades=2, got %d", dsp1Trades)
	}

	dsp1Profit, err := rdb.HGet(ctx, dsp1Key, "profit_total").Float64()
	if err != nil {
		t.Fatalf("Failed to get dsp1 profit: %v", err)
	}
	expectedDsp1Profit := 2.0 + 1.0
	if dsp1Profit != expectedDsp1Profit {
		t.Errorf("Expected dsp1 profit=%.2f, got %.2f", expectedDsp1Profit, dsp1Profit)
	}

	// Проверяем статистику по dsp2
	dsp2Key := "ARB:DSP:" + dateKey + ":dsp2"
	dsp2Trades, err := rdb.HGet(ctx, dsp2Key, "trades").Int64()
	if err != nil {
		t.Fatalf("Failed to get dsp2 trades: %v", err)
	}
	if dsp2Trades != 1 {
		t.Errorf("Expected dsp2 trades=1, got %d", dsp2Trades)
	}
}

func TestRedisProfitTracker_SegmentTracking(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("Failed to start miniredis: %v", err)
	}
	defer mr.Close()

	rdb := redis.NewClient(&redis.Options{
		Addr: mr.Addr(),
	})
	defer rdb.Close()

	tracker := &RedisProfitTracker{
		rdb: rdb,
		ch:  nil,
	}

	ctx := context.Background()
	testDate := time.Now()
	dateKey := testDate.Format("2006-01-02")

	segments := []string{
		"US|iOS|mobile|banner",
		"US|Android|mobile|banner",
		"US|iOS|mobile|banner", // Повторяющийся сегмент
	}

	for _, seg := range segments {
		trade := &Trade{
			Timestamp:  testDate,
			RequestID:  "test_req",
			Segment:    seg,
			SSP:        "ssp_test",
			DSP:        "dsp_test",
			FloorUSD:   0.5,
			BidUSD:     2.0,
			ProfitUSD:  1.5,
			WonSSP:     true,
			WonDSP:     false,
		}
		tracker.updateRedisCounters(ctx, trade)
	}

	// Проверяем статистику по первому сегменту (2 сделки)
	seg1Key := "ARB:SEG:" + dateKey + ":US|iOS|mobile|banner"
	seg1Trades, err := rdb.HGet(ctx, seg1Key, "trades").Int64()
	if err != nil {
		t.Fatalf("Failed to get segment1 trades: %v", err)
	}
	if seg1Trades != 2 {
		t.Errorf("Expected segment1 trades=2, got %d", seg1Trades)
	}

	// Проверяем статистику по второму сегменту (1 сделка)
	seg2Key := "ARB:SEG:" + dateKey + ":US|Android|mobile|banner"
	seg2Trades, err := rdb.HGet(ctx, seg2Key, "trades").Int64()
	if err != nil {
		t.Fatalf("Failed to get segment2 trades: %v", err)
	}
	if seg2Trades != 1 {
		t.Errorf("Expected segment2 trades=1, got %d", seg2Trades)
	}
}
