package policy

import (
	"math"
	"testing"
)

func TestUCB_Decide_EmptyArms(t *testing.T) {
	ucb := NewUCB()
	arms := Arms{}

	decision := ucb.Decide("test_seg", arms)

	if len(decision.Order) != 0 {
		t.Errorf("Expected empty order, got %v", decision.Order)
	}
	if len(decision.TimeoutMS) != 0 {
		t.Errorf("Expected empty timeouts, got %v", decision.TimeoutMS)
	}
}

func TestUCB_Decide_ColdStart(t *testing.T) {
	ucb := NewUCBWithConfig(50, 70, 3, 0.0) // Отключаем exploration для теста

	arms := Arms{
		"dsp1": {Calls: 10, Reward: 5.0, LatencyMS: 50, WinRate: 0.2},
		"dsp2": {Calls: 20, Reward: 15.0, LatencyMS: 60, WinRate: 0.3},
		"dsp3": {Calls: 5, Reward: 2.0, LatencyMS: 70, WinRate: 0.15},
	}

	decision := ucb.Decide("test_seg", arms)

	// При холодном старте (calls < MinCalls) все DSP должны получить высокий приоритет
	if len(decision.Order) == 0 {
		t.Error("Expected non-empty order")
	}

	// Проверяем, что DSP с наименьшим количеством вызовов идет первым
	if decision.Order[0] != "dsp3" {
		t.Errorf("Expected dsp3 first (least calls), got %s", decision.Order[0])
	}
}

func TestUCB_Decide_Exploitation(t *testing.T) {
	ucb := NewUCBWithConfig(10, 70, 3, 0.0) // Отключаем exploration

	arms := Arms{
		"dsp1": {Calls: 100, Reward: 150.0, LatencyMS: 50, WinRate: 0.5},  // avg=1.5
		"dsp2": {Calls: 100, Reward: 100.0, LatencyMS: 60, WinRate: 0.4},  // avg=1.0
		"dsp3": {Calls: 100, Reward: 50.0, LatencyMS: 70, WinRate: 0.2},   // avg=0.5
	}

	decision := ucb.Decide("test_seg", arms)

	if len(decision.Order) == 0 {
		t.Fatal("Expected non-empty order")
	}

	// DSP1 должен быть первым (наибольший reward)
	if decision.Order[0] != "dsp1" {
		t.Errorf("Expected dsp1 first (highest reward), got %s", decision.Order[0])
	}

	// Проверяем лимит MaxDSP
	if len(decision.Order) > ucb.MaxDSP {
		t.Errorf("Expected at most %d DSPs, got %d", ucb.MaxDSP, len(decision.Order))
	}
}

func TestUCB_CalculateTimeout(t *testing.T) {
	ucb := NewUCB()

	tests := []struct {
		latencyMS float64
		expected  int
	}{
		{30, 70},  // Низкая латентность -> базовый таймаут
		{50, 70},  // Средняя латентность -> базовый таймаут
		{65, 60},  // Высокая латентность -> уменьшенный таймаут
		{85, 50},  // Очень высокая латентность -> минимальный таймаут
		{100, 50}, // Экстремальная латентность -> минимальный таймаут
	}

	for _, tt := range tests {
		t.Run(string(rune(int(tt.latencyMS))), func(t *testing.T) {
			timeout := ucb.calculateTimeout(tt.latencyMS)
			if timeout != tt.expected {
				t.Errorf("latencyMS=%.1f: expected timeout=%d, got %d", tt.latencyMS, tt.expected, timeout)
			}
		})
	}
}

func TestUCB_CalculateSoftFloor(t *testing.T) {
	ucb := NewUCBWithConfig(50, 70, 3, 0.05)

	tests := []struct {
		name     string
		arm      *ArmStat
		expected float64
	}{
		{
			name:     "Cold start - no uplift",
			arm:      &ArmStat{Calls: 10, Reward: 10.0, WinRate: 0.5},
			expected: 0.0,
		},
		{
			name:     "Low performance - no uplift",
			arm:      &ArmStat{Calls: 100, Reward: 50.0, WinRate: 0.1},
			expected: 0.0,
		},
		{
			name:     "Good performance - moderate uplift",
			arm:      &ArmStat{Calls: 100, Reward: 100.0, WinRate: 0.3},
			expected: 0.05,
		},
		{
			name:     "Excellent performance - high uplift",
			arm:      &ArmStat{Calls: 100, Reward: 200.0, WinRate: 0.45},
			expected: 0.10,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			softFloor := ucb.calculateSoftFloor(tt.arm)
			if math.Abs(softFloor-tt.expected) > 0.001 {
				t.Errorf("Expected softFloor=%.3f, got %.3f", tt.expected, softFloor)
			}
		})
	}
}

func TestUCB_UCBScore(t *testing.T) {
	ucb := NewUCB()

	arms := Arms{
		"dsp1": {Calls: 100, Reward: 100.0, LatencyMS: 50, WinRate: 0.4},
		"dsp2": {Calls: 50, Reward: 75.0, LatencyMS: 60, WinRate: 0.5},
	}

	decision := ucb.Decide("test_seg", arms)

	// DSP2 должен иметь более высокий UCB скор (меньше вызовов, но хороший reward)
	// UCB = avg + sqrt(2 * ln(T) / N)
	// dsp1: avg=1.0, bonus=sqrt(2*ln(150)/100) ≈ 0.24 -> score ≈ 1.24
	// dsp2: avg=1.5, bonus=sqrt(2*ln(150)/50) ≈ 0.34 -> score ≈ 1.84

	if len(decision.Order) < 2 {
		t.Fatal("Expected at least 2 DSPs in order")
	}

	// dsp2 должен быть первым из-за более высокого UCB скора
	if decision.Order[0] != "dsp2" {
		t.Errorf("Expected dsp2 first (higher UCB), got %s", decision.Order[0])
	}
}

func TestUCB_MaxDSPLimit(t *testing.T) {
	ucb := NewUCBWithConfig(10, 70, 2, 0.0) // MaxDSP = 2

	arms := Arms{
		"dsp1": {Calls: 100, Reward: 100.0, LatencyMS: 50, WinRate: 0.4},
		"dsp2": {Calls: 100, Reward: 90.0, LatencyMS: 60, WinRate: 0.35},
		"dsp3": {Calls: 100, Reward: 80.0, LatencyMS: 70, WinRate: 0.3},
		"dsp4": {Calls: 100, Reward: 70.0, LatencyMS: 80, WinRate: 0.25},
	}

	decision := ucb.Decide("test_seg", arms)

	if len(decision.Order) != 2 {
		t.Errorf("Expected exactly 2 DSPs (MaxDSP limit), got %d", len(decision.Order))
	}
}

func TestUCB_TimeoutsAndSoftFloorsPresent(t *testing.T) {
	ucb := NewUCB()

	arms := Arms{
		"dsp1": {Calls: 100, Reward: 100.0, LatencyMS: 50, WinRate: 0.4},
		"dsp2": {Calls: 100, Reward: 90.0, LatencyMS: 85, WinRate: 0.35},
	}

	decision := ucb.Decide("test_seg", arms)

	// Проверяем, что таймауты заданы для всех DSP
	for _, dsp := range decision.Order {
		if _, ok := decision.TimeoutMS[dsp]; !ok {
			t.Errorf("Timeout not set for DSP %s", dsp)
		}
		if _, ok := decision.SoftFloor[dsp]; !ok {
			t.Errorf("SoftFloor not set for DSP %s", dsp)
		}
	}

	// Проверяем адаптивность таймаутов
	if decision.TimeoutMS["dsp2"] >= decision.TimeoutMS["dsp1"] {
		t.Error("Expected lower timeout for dsp2 (higher latency)")
	}
}
