package arbitrage

import (
	"context"
	"testing"

	"rtb-exchange/internal/arbitrage/policy"
	"rtb-exchange/internal/arbitrage/store"
)

// MockStore для тестирования
type MockStore struct {
	arms map[string]policy.Arms
	err  error
}

func (m *MockStore) LoadArms(ctx context.Context, seg string) (policy.Arms, error) {
	if m.err != nil {
		return nil, m.err
	}
	if arms, ok := m.arms[seg]; ok {
		return arms, nil
	}
	return policy.Arms{}, nil
}

func (m *MockStore) SaveArms(ctx context.Context, seg string, arms policy.Arms) error {
	if m.arms == nil {
		m.arms = make(map[string]policy.Arms)
	}
	m.arms[seg] = arms
	return m.err
}

func TestArbiter_PickDSPs_Success(t *testing.T) {
	mockStore := &MockStore{
		arms: map[string]policy.Arms{
			"US|iOS|mobile|banner": {
				"dsp1": {Calls: 100, Reward: 150.0, LatencyMS: 50, WinRate: 0.5},
				"dsp2": {Calls: 100, Reward: 100.0, LatencyMS: 60, WinRate: 0.4},
			},
		},
	}

	pol := policy.NewUCBWithConfig(10, 70, 2, 0.0)
	arbiter := NewArbiter(mockStore, pol)

	seg := "US|iOS|mobile|banner"
	decision := arbiter.PickDSPs(context.Background(), seg, []string{"dsp1", "dsp2"})

	if len(decision.Order) == 0 {
		t.Error("Expected non-empty order")
	}

	if decision.Order[0] != "dsp1" {
		t.Errorf("Expected dsp1 first (highest reward), got %s", decision.Order[0])
	}
}

func TestArbiter_PickDSPs_Fallback(t *testing.T) {
	mockStore := &MockStore{
		arms: map[string]policy.Arms{},
	}

	pol := policy.NewUCB()
	arbiter := NewArbiter(mockStore, pol)

	fallbackDSPs := []string{"dsp_fallback1", "dsp_fallback2"}
	decision := arbiter.PickDSPs(context.Background(), "unknown_seg", fallbackDSPs)

	if len(decision.Order) != len(fallbackDSPs) {
		t.Errorf("Expected fallback DSPs, got %v", decision.Order)
	}

	for i, dsp := range fallbackDSPs {
		if decision.Order[i] != dsp {
			t.Errorf("Expected %s at position %d, got %s", dsp, i, decision.Order[i])
		}
	}
}

func TestArbiter_PickDSPs_StoreError(t *testing.T) {
	mockStore := &MockStore{
		err: store.ErrNotFound,
	}

	pol := policy.NewUCB()
	arbiter := NewArbiter(mockStore, pol)

	fallbackDSPs := []string{"dsp_fallback"}
	decision := arbiter.PickDSPs(context.Background(), "test_seg", fallbackDSPs)

	// При ошибке должен использоваться fallback
	if len(decision.Order) != len(fallbackDSPs) {
		t.Errorf("Expected fallback on error, got %v", decision.Order)
	}
}

func TestBuildSegment(t *testing.T) {
	tests := []struct {
		country  string
		os       string
		device   string
		slot     string
		expected string
	}{
		{"US", "iOS", "mobile", "banner", "US|iOS|mobile|banner"},
		{"RU", "Android", "tablet", "video", "RU|Android|tablet|video"},
		{"", "", "", "", "|||"},
	}

	for _, tt := range tests {
		t.Run(tt.expected, func(t *testing.T) {
			result := BuildSegment(tt.country, tt.os, tt.device, tt.slot)
			if result != tt.expected {
				t.Errorf("Expected %s, got %s", tt.expected, result)
			}
		})
	}
}

func TestSimplifiedSegment(t *testing.T) {
	result := SimplifiedSegment("US", "iOS", "mobile")
	expected := "US|iOS|mobile"

	if result != expected {
		t.Errorf("Expected %s, got %s", expected, result)
	}
}

// Определяем ошибку для тестов
var ErrNotFound = store.ErrNotFound

func init() {
	if store.ErrNotFound == nil {
		// Создаем ошибку если она не определена в store
		store.ErrNotFound = &storeError{"not found"}
	}
}

type storeError struct {
	msg string
}

func (e *storeError) Error() string {
	return e.msg
}
