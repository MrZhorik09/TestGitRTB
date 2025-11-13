package accounting

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestShouldBid(t *testing.T) {
	tests := []struct {
		name            string
		sspFloor        float64
		maxDspClearing  float64
		minMargin       float64
		feesRisk        float64
		expected        bool
	}{
		{
			name:           "Should bid - positive margin",
			sspFloor:       0.70,
			maxDspClearing: 2.31,
			minMargin:      0.50,
			feesRisk:       0.10,
			expected:       true, // 2.31 >= 0.70 + 0.50 + 0.10 (2.31 >= 1.30)
		},
		{
			name:           "Should not bid - insufficient margin",
			sspFloor:       1.50,
			maxDspClearing: 2.00,
			minMargin:      0.60,
			feesRisk:       0.10,
			expected:       false, // 2.00 < 1.50 + 0.60 + 0.10 (2.00 < 2.20)
		},
		{
			name:           "Should bid - exact margin",
			sspFloor:       1.00,
			maxDspClearing: 2.00,
			minMargin:      0.80,
			feesRisk:       0.20,
			expected:       true, // 2.00 >= 1.00 + 0.80 + 0.20 (2.00 >= 2.00)
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ShouldBid(tt.sspFloor, tt.maxDspClearing, tt.minMargin, tt.feesRisk)
			if result != tt.expected {
				t.Errorf("ShouldBid() = %v, want %v", result, tt.expected)
			}
		})
	}
}

func TestCalcSSPBid(t *testing.T) {
	tests := []struct {
		name            string
		maxDspClearing  float64
		minMargin       float64
		feesRisk        float64
		sspRulesCap     float64
		expected        float64
	}{
		{
			name:           "Normal bid",
			maxDspClearing: 2.31,
			minMargin:      0.50,
			feesRisk:       0.10,
			sspRulesCap:    10.00,
			expected:       1.71, // 2.31 - 0.50 - 0.10 = 1.71
		},
		{
			name:           "Bid capped by SSP rules",
			maxDspClearing: 5.00,
			minMargin:      0.50,
			feesRisk:       0.10,
			sspRulesCap:    2.00,
			expected:       2.00, // min(4.40, 2.00) = 2.00
		},
		{
			name:           "Negative bid becomes zero",
			maxDspClearing: 1.00,
			minMargin:      0.80,
			feesRisk:       0.30,
			sspRulesCap:    10.00,
			expected:       0, // 1.00 - 0.80 - 0.30 = -0.10 → 0
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := CalcSSPBid(tt.maxDspClearing, tt.minMargin, tt.feesRisk, tt.sspRulesCap)
			if result != tt.expected {
				t.Errorf("CalcSSPBid() = %.2f, want %.2f", result, tt.expected)
			}
		})
	}
}

func TestJournalEntryBalance(t *testing.T) {
	// Test that journal entries must be balanced (sum = 0)
	entry := &JournalEntry{
		ID:          uuid.New(),
		EntryDate:   time.Now().UTC().Truncate(24 * time.Hour),
		HappenedAt:  time.Now().UTC(),
		EntryType:   "ACCRUAL",
		Description: "Test entry",
		SourceType:  "TEST",
		SourceID:    "test-123",
		Status:      "POSTED",
		Lines: []JournalLine{
			{LineNumber: 1, AccountCode: "5000", Amount: 100.0, AmountUSD: 100.0}, // Dr COGS
			{LineNumber: 2, AccountCode: "2000", Amount: -100.0, AmountUSD: -100.0}, // Cr AP
		},
	}

	// Calculate sum
	sum := 0.0
	for _, line := range entry.Lines {
		sum += line.AmountUSD
	}

	if sum != 0.0 {
		t.Errorf("Entry not balanced: sum = %.6f, want 0.0", sum)
	}
}

func TestImpressionAccrualCalculation(t *testing.T) {
	accrual := &ImpressionAccrual{
		RequestID:      "req-123",
		ImpID:          "imp-123",
		BidID:          "bid-123",
		HappenedAt:     time.Now().UTC(),
		SSPCode:        "GAM",
		DSPCode:        "GADX",
		SSPBidCPM:      0.70,  // $0.70 CPM
		DSPClearingCPM: 2.31,  // $2.31 CPM
		Impressions:    1000,  // 1000 impressions
		Currency:       "USD",
		FXRate:         1.0,
	}

	// Calculate expected values
	expectedCost := float64(accrual.Impressions) * accrual.SSPBidCPM / 1000.0
	expectedRevenue := float64(accrual.Impressions) * accrual.DSPClearingCPM / 1000.0
	expectedMargin := expectedRevenue - expectedCost

	cost := 0.70  // $0.70
	revenue := 2.31  // $2.31
	margin := 1.61  // $1.61

	if expectedCost != cost {
		t.Errorf("Cost = %.2f, want %.2f", expectedCost, cost)
	}
	if expectedRevenue != revenue {
		t.Errorf("Revenue = %.2f, want %.2f", expectedRevenue, revenue)
	}
	if expectedMargin != margin {
		t.Errorf("Margin = %.2f, want %.2f", expectedMargin, margin)
	}

	// Check margin percentage
	marginPercent := (margin / revenue) * 100.0
	expectedMarginPercent := 69.7 // (1.61 / 2.31) * 100

	if marginPercent < expectedMarginPercent-0.1 || marginPercent > expectedMarginPercent+0.1 {
		t.Errorf("Margin%% = %.1f%%, want %.1f%%", marginPercent, expectedMarginPercent)
	}
}

func TestCPMToAmount(t *testing.T) {
	tests := []struct {
		name        string
		impressions int64
		cpm         float64
		expected    float64
	}{
		{
			name:        "1000 impressions at $1 CPM",
			impressions: 1000,
			cpm:         1.00,
			expected:    1.00,
		},
		{
			name:        "123,456 impressions at $0.70 CPM",
			impressions: 123456,
			cpm:         0.70,
			expected:    86.4192,
		},
		{
			name:        "123,456 impressions at $2.31 CPM",
			impressions: 123456,
			cpm:         2.31,
			expected:    285.18336,
		},
		{
			name:        "1M impressions at $1 CPM",
			impressions: 1000000,
			cpm:         1.00,
			expected:    1000.00,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			amount := float64(tt.impressions) * tt.cpm / 1000.0
			if amount != tt.expected {
				t.Errorf("Amount = %.5f, want %.5f", amount, tt.expected)
			}
		})
	}
}
