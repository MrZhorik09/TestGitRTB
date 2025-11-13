package main

import (
	"context"
	"fmt"
	"log"
	"math"
	"math/rand"
	"time"

	"github.com/redis/go-redis/v9"
	"rtb-exchange/internal/arbitrage"
	"rtb-exchange/internal/arbitrage/policy"
	"rtb-exchange/internal/arbitrage/store"
)

// 🎯 Демонстрация системы авто-арбитража
func main() {
	fmt.Println("╔════════════════════════════════════════════════════════╗")
	fmt.Println("║      🤖 RTB Auto-Arbitrage System Demo               ║")
	fmt.Println("╚════════════════════════════════════════════════════════╝")
	fmt.Println()

	ctx := context.Background()

	// Подключаемся к Redis
	rdb := redis.NewClient(&redis.Options{
		Addr: "localhost:6379",
	})
	defer rdb.Close()

	// Проверяем подключение
	if err := rdb.Ping(ctx).Err(); err != nil {
		log.Fatalf("❌ Redis connection failed: %v", err)
	}
	fmt.Println("✅ Redis connected successfully")

	// Создаем компоненты системы
	redisStore := store.NewRedisStore(rdb, 30*time.Minute)
	ucbPolicy := policy.NewUCBWithConfig(
		10,   // MinCalls - минимум вызовов для холодного старта
		70,   // BaseTimeoutMS - базовый таймаут
		3,    // MaxDSP - максимум DSP для вызова
		0.10, // ExploreRate - 10% трафика на исследование
	)
	arbiter := arbitrage.NewArbiter(redisStore, ucbPolicy)

	fmt.Println("✅ Auto-Arbitrage system initialized")
	fmt.Println()

	// Демо 1: Холодный старт (exploration)
	fmt.Println("═══════════════════════════════════════════════════════")
	fmt.Println("📊 Demo 1: Cold Start (Exploration Phase)")
	fmt.Println("═══════════════════════════════════════════════════════")
	demoColdStart(ctx, arbiter, redisStore)

	// Демо 2: Warm-up (exploitation)
	fmt.Println("\n═══════════════════════════════════════════════════════")
	fmt.Println("🔥 Demo 2: Warm-up (Exploitation Phase)")
	fmt.Println("═══════════════════════════════════════════════════════")
	demoWarmUp(ctx, arbiter, redisStore)

	// Демо 3: Симуляция реального арбитража
	fmt.Println("\n═══════════════════════════════════════════════════════")
	fmt.Println("💰 Demo 3: Real Arbitrage Simulation")
	fmt.Println("═══════════════════════════════════════════════════════")
	demoRealArbitrage(ctx, arbiter, redisStore, rdb)

	// Демо 4: Адаптивные таймауты
	fmt.Println("\n═══════════════════════════════════════════════════════")
	fmt.Println("⏱️  Demo 4: Adaptive Timeouts")
	fmt.Println("═══════════════════════════════════════════════════════")
	demoAdaptiveTimeouts(ctx, arbiter, redisStore)

	fmt.Println("\n╔════════════════════════════════════════════════════════╗")
	fmt.Println("║         ✅ Demo completed successfully!               ║")
	fmt.Println("╚════════════════════════════════════════════════════════╝")
}

// demoColdStart демонстрирует работу UCB1 в режиме exploration
func demoColdStart(ctx context.Context, arbiter *arbitrage.Arbiter, redisStore *store.RedisStore) {
	seg := "US|iOS|mobile|banner"

	// Создаем минимальную статистику (холодный старт)
	arms := policy.Arms{
		"google_adx": {Calls: 5, Reward: 7.5, LatencyMS: 55, WinRate: 0.4},
		"rubicon":    {Calls: 3, Reward: 4.2, LatencyMS: 65, WinRate: 0.35},
		"appnexus":   {Calls: 2, Reward: 2.8, LatencyMS: 70, WinRate: 0.3},
	}

	if err := redisStore.SaveArms(ctx, seg, arms); err != nil {
		log.Printf("Failed to save arms: %v", err)
		return
	}

	fmt.Printf("📍 Segment: %s\n", seg)
	fmt.Println("\n📈 Initial Statistics:")
	printArms(arms)

	// Получаем решение
	fallback := []string{"google_adx", "rubicon", "appnexus"}
	decision := arbiter.PickDSPs(ctx, seg, fallback)

	fmt.Println("\n🎯 UCB1 Decision:")
	for i, dsp := range decision.Order {
		timeout := decision.TimeoutMS[dsp]
		softFloor := decision.SoftFloor[dsp]
		explore := "✅"
		if !decision.Exploration {
			explore = "❌"
		}

		fmt.Printf("  #%d: %s (timeout=%dms, softFloor=$%.3f) [Explore: %s]\n",
			i+1, dsp, timeout, softFloor, explore)
	}

	// Объяснение
	fmt.Println("\n💡 Explanation:")
	fmt.Println("   - appnexus has lowest calls (2) → gets highest exploration bonus")
	fmt.Println("   - All DSPs have < MinCalls (10) → forced exploration")
	fmt.Println("   - Order prioritizes least-tried DSPs")
}

// demoWarmUp демонстрирует exploitation после warm-up
func demoWarmUp(ctx context.Context, arbiter *arbitrage.Arbiter, redisStore *store.RedisStore) {
	seg := "US|Android|mobile|banner"

	// Создаем статистику после warm-up
	arms := policy.Arms{
		"google_adx": {Calls: 500, Reward: 800.0, LatencyMS: 52, WinRate: 0.48}, // avg=$1.60, excellent
		"rubicon":    {Calls: 500, Reward: 600.0, LatencyMS: 63, WinRate: 0.42}, // avg=$1.20, good
		"appnexus":   {Calls: 500, Reward: 400.0, LatencyMS: 75, WinRate: 0.35}, // avg=$0.80, poor
	}

	if err := redisStore.SaveArms(ctx, seg, arms); err != nil {
		log.Printf("Failed to save arms: %v", err)
		return
	}

	fmt.Printf("📍 Segment: %s\n", seg)
	fmt.Println("\n📈 Warm-up Statistics:")
	printArms(arms)

	// Получаем решение
	fallback := []string{"google_adx", "rubicon", "appnexus"}
	decision := arbiter.PickDSPs(ctx, seg, fallback)

	fmt.Println("\n🎯 UCB1 Decision (Exploitation):")
	for i, dsp := range decision.Order {
		timeout := decision.TimeoutMS[dsp]
		softFloor := decision.SoftFloor[dsp]

		fmt.Printf("  #%d: %s (timeout=%dms, softFloor=$%.3f)\n",
			i+1, dsp, timeout, softFloor)
	}

	// Вычисляем UCB scores вручную для демонстрации
	fmt.Println("\n📊 UCB Scores Breakdown:")
	total := uint64(500 + 500 + 500)
	for dsp, arm := range arms {
		avg := arm.Reward / float64(arm.Calls)
		ucbBonus := 0.0
		if arm.Calls > 0 {
			ucbBonus = math.Sqrt(2.0 * math.Log(float64(total)) / float64(arm.Calls))
		}
		score := avg + ucbBonus

		fmt.Printf("  %s: avg=$%.2f + bonus=%.3f = %.3f\n", dsp, avg, ucbBonus, score)
	}

	fmt.Println("\n💡 Explanation:")
	fmt.Println("   - google_adx has highest avg reward ($1.60) → ranked #1")
	fmt.Println("   - google_adx gets +$0.10 soft-floor (WinRate > 40%, Reward > $1.50)")
	fmt.Println("   - appnexus excluded (low performance)")
}

// demoRealArbitrage демонстрирует реальную арбитражную сделку
func demoRealArbitrage(ctx context.Context, arbiter *arbitrage.Arbiter, redisStore *store.RedisStore, rdb *redis.Client) {
	seg := "US|iOS|mobile|banner"

	// Создаем реалистичную статистику
	arms := policy.Arms{
		"google_adx": {Calls: 1000, Reward: 1800.0, LatencyMS: 50, WinRate: 0.52}, // avg=$1.80
		"rubicon":    {Calls: 800, Reward: 1200.0, LatencyMS: 62, WinRate: 0.45},  // avg=$1.50
	}

	if err := redisStore.SaveArms(ctx, seg, arms); err != nil {
		log.Printf("Failed to save arms: %v", err)
		return
	}

	fmt.Printf("📍 Segment: %s\n", seg)
	fmt.Println("\n📈 Statistics:")
	printArms(arms)

	// Получаем решение
	fallback := []string{"google_adx", "rubicon"}
	decision := arbiter.PickDSPs(ctx, seg, fallback)

	fmt.Println("\n🎯 Arbitrage Decision:")
	for i, dsp := range decision.Order {
		timeout := decision.TimeoutMS[dsp]
		softFloor := decision.SoftFloor[dsp]

		fmt.Printf("  #%d: %s (timeout=%dms, softFloor=$%.3f)\n",
			i+1, dsp, timeout, softFloor)
	}

	// Симулируем арбитражную сделку
	fmt.Println("\n💰 Simulated Arbitrage Trade:")
	sspFloor := 0.50
	dspBid := 2.50 // Симулируем ставку от DSP
	profit := dspBid - sspFloor

	fmt.Printf("  SSP Floor:     $%.2f (что мы платим SSP)\n", sspFloor)
	fmt.Printf("  DSP Bid:       $%.2f (что получаем от DSP)\n", dspBid)
	fmt.Printf("  Profit:        $%.2f (%.0f%% margin)\n", profit, (profit/sspFloor)*100)

	// Записываем сделку в Redis (упрощенно)
	dateKey := time.Now().Format("2006-01-02")
	globalKey := fmt.Sprintf("ARB:DAILY:%s", dateKey)

	pipe := rdb.Pipeline()
	pipe.HIncrBy(ctx, globalKey, "trades", 1)
	pipe.HIncrByFloat(ctx, globalKey, "floor_total", sspFloor)
	pipe.HIncrByFloat(ctx, globalKey, "bid_total", dspBid)
	pipe.HIncrByFloat(ctx, globalKey, "profit_total", profit)
	pipe.Expire(ctx, globalKey, 7*24*time.Hour)
	if _, err := pipe.Exec(ctx); err != nil {
		log.Printf("Failed to save trade: %v", err)
	}

	// Читаем статистику за день
	dailyStats, err := rdb.HGetAll(ctx, globalKey).Result()
	if err == nil && len(dailyStats) > 0 {
		fmt.Println("\n📊 Today's Arbitrage Stats (Redis):")
		for key, val := range dailyStats {
			fmt.Printf("  %s: %s\n", key, val)
		}
	}

	fmt.Println("\n💡 Explanation:")
	fmt.Println("   - We buy from SSP at $0.50")
	fmt.Println("   - We sell to DSP at $2.50")
	fmt.Println("   - Our profit: $2.00 (400% ROI!)")
	fmt.Println("   - Stats tracked in Redis for real-time dashboard")
}

// demoAdaptiveTimeouts демонстрирует адаптивные таймауты
func demoAdaptiveTimeouts(ctx context.Context, arbiter *arbitrage.Arbiter, redisStore *store.RedisStore) {
	seg := "RU|Windows|desktop|banner"

	// DSP с разной латентностью
	arms := policy.Arms{
		"fast_dsp":   {Calls: 100, Reward: 120.0, LatencyMS: 45, WinRate: 0.40},  // быстрый
		"medium_dsp": {Calls: 100, Reward: 140.0, LatencyMS: 68, WinRate: 0.45},  // средний
		"slow_dsp":   {Calls: 100, Reward: 150.0, LatencyMS: 92, WinRate: 0.48},  // медленный
	}

	if err := redisStore.SaveArms(ctx, seg, arms); err != nil {
		log.Printf("Failed to save arms: %v", err)
		return
	}

	fmt.Printf("📍 Segment: %s\n", seg)
	fmt.Println("\n📈 DSP Latency Statistics:")
	for dsp, arm := range arms {
		fmt.Printf("  %s: %.1fms avg latency\n", dsp, arm.LatencyMS)
	}

	// Получаем решение
	fallback := []string{"fast_dsp", "medium_dsp", "slow_dsp"}
	decision := arbiter.PickDSPs(ctx, seg, fallback)

	fmt.Println("\n⏱️  Adaptive Timeouts Applied:")
	for _, dsp := range decision.Order {
		timeout := decision.TimeoutMS[dsp]
		latency := arms[dsp].LatencyMS

		status := "✅ Normal"
		if timeout < 70 {
			status = "⚠️  Reduced (protection)"
		}

		fmt.Printf("  %s: latency=%.1fms → timeout=%dms %s\n",
			dsp, latency, timeout, status)
	}

	fmt.Println("\n💡 Explanation:")
	fmt.Println("   - fast_dsp (45ms) → 70ms timeout (normal)")
	fmt.Println("   - medium_dsp (68ms) → 60ms timeout (slightly reduced)")
	fmt.Println("   - slow_dsp (92ms) → 50ms timeout (aggressive protection)")
	fmt.Println("   - This protects p99 latency < 100ms for entire auction")
}

// printArms выводит статистику Arms в красивом формате
func printArms(arms policy.Arms) {
	fmt.Println("┌──────────────┬───────┬─────────┬──────────┬─────────┐")
	fmt.Println("│ DSP          │ Calls │ Reward  │ Latency  │ WinRate │")
	fmt.Println("├──────────────┼───────┼─────────┼──────────┼─────────┤")

	for dsp, arm := range arms {
		avgReward := arm.Reward / float64(max1(arm.Calls))
		fmt.Printf("│ %-12s │ %5d │ $%-6.2f │ %6.1fms │ %6.1f%% │\n",
			dsp, arm.Calls, avgReward, arm.LatencyMS, arm.WinRate*100)
	}

	fmt.Println("└──────────────┴───────┴─────────┴──────────┴─────────┘")
}

func max1(u uint64) uint64 {
	if u == 0 {
		return 1
	}
	return u
}

func init() {
	rand.Seed(time.Now().UnixNano())
}
