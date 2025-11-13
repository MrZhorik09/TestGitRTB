package accounting

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Ledger handles double-entry bookkeeping
type Ledger struct {
	db *sql.DB
}

// NewLedger creates a new ledger instance
func NewLedger(db *sql.DB) *Ledger {
	return &Ledger{db: db}
}

// JournalEntry represents a double-entry bookkeeping entry
type JournalEntry struct {
	ID          uuid.UUID
	EntryDate   time.Time
	HappenedAt  time.Time
	EntryType   string // ACCRUAL, PAYMENT, ADJUSTMENT, FX_REVALUATION, CLOSING
	Description string
	SourceType  string // BID, WIN, IMPRESSION, CLICK, INVOICE, PAYMENT
	SourceID    string
	Status      string // DRAFT, POSTED, VOID
	Lines       []JournalLine
	Meta        map[string]interface{}
}

// JournalLine represents a debit or credit line
// Dr > 0, Cr < 0 (accounting convention)
type JournalLine struct {
	ID             int64
	EntryID        uuid.UUID
	LineNumber     int
	AccountCode    string
	CounterpartyID *uuid.UUID
	Amount         float64 // Dr > 0, Cr < 0
	Currency       string
	FXRate         float64
	AmountUSD      float64
	Impressions    *int64
	CPM            *float64
	Meta           map[string]interface{}
}

// ImpressionAccrual represents the financial data for a single impression/auction
type ImpressionAccrual struct {
	RequestID      string
	ImpID          string
	BidID          string
	HappenedAt     time.Time
	SSPCode        string
	DSPCode        string
	SSPBidCPM      float64 // Cost per 1000 impressions
	DSPClearingCPM float64 // Revenue per 1000 impressions
	Impressions    int64   // usually 1 per bid
	Currency       string
	FXRate         float64
	Meta           map[string]interface{}
}

// BookImpression creates journal entries for an impression win
// Creates 4 lines: Dr COGS, Cr AP_SSP, Dr AR_DSP, Cr REVENUE
func (l *Ledger) BookImpression(ctx context.Context, accrual *ImpressionAccrual) error {
	// Calculate amounts
	cost := float64(accrual.Impressions) * accrual.SSPBidCPM / 1000.0
	revenue := float64(accrual.Impressions) * accrual.DSPClearingCPM / 1000.0
	margin := revenue - cost

	// Validate positive margin
	if margin < 0 {
		return fmt.Errorf("negative margin: revenue=%.6f cost=%.6f margin=%.6f", revenue, cost, margin)
	}

	// Create journal entry
	entry := &JournalEntry{
		ID:          uuid.New(),
		EntryDate:   time.Now().UTC().Truncate(24 * time.Hour),
		HappenedAt:  accrual.HappenedAt,
		EntryType:   "ACCRUAL",
		Description: fmt.Sprintf("Media accrual for %s → %s (req=%s)", accrual.SSPCode, accrual.DSPCode, accrual.RequestID),
		SourceType:  "IMPRESSION",
		SourceID:    accrual.RequestID,
		Status:      "POSTED",
		Lines:       make([]JournalLine, 0, 4),
		Meta: map[string]interface{}{
			"request_id": accrual.RequestID,
			"imp_id":     accrual.ImpID,
			"bid_id":     accrual.BidID,
			"ssp_code":   accrual.SSPCode,
			"dsp_code":   accrual.DSPCode,
		},
	}

	// Get counterparty IDs
	sspID, err := l.getCounterpartyIDByCode(ctx, accrual.SSPCode)
	if err != nil {
		return fmt.Errorf("get SSP counterparty: %w", err)
	}

	dspID, err := l.getCounterpartyIDByCode(ctx, accrual.DSPCode)
	if err != nil {
		return fmt.Errorf("get DSP counterparty: %w", err)
	}

	// Line 1: Dr COGS_MEDIA (Expense ↑)
	entry.Lines = append(entry.Lines, JournalLine{
		LineNumber:     1,
		AccountCode:    "5000",
		CounterpartyID: &sspID,
		Amount:         cost, // Dr > 0
		Currency:       accrual.Currency,
		FXRate:         accrual.FXRate,
		AmountUSD:      cost * accrual.FXRate,
		Impressions:    &accrual.Impressions,
		CPM:            &accrual.SSPBidCPM,
		Meta:           accrual.Meta,
	})

	// Line 2: Cr AP_SSP (Liability ↑)
	entry.Lines = append(entry.Lines, JournalLine{
		LineNumber:     2,
		AccountCode:    "2000",
		CounterpartyID: &sspID,
		Amount:         -cost, // Cr < 0
		Currency:       accrual.Currency,
		FXRate:         accrual.FXRate,
		AmountUSD:      -cost * accrual.FXRate,
		Impressions:    &accrual.Impressions,
		CPM:            &accrual.SSPBidCPM,
		Meta:           accrual.Meta,
	})

	// Line 3: Dr AR_DSP (Asset ↑)
	entry.Lines = append(entry.Lines, JournalLine{
		LineNumber:     3,
		AccountCode:    "1100",
		CounterpartyID: &dspID,
		Amount:         revenue, // Dr > 0
		Currency:       accrual.Currency,
		FXRate:         accrual.FXRate,
		AmountUSD:      revenue * accrual.FXRate,
		Impressions:    &accrual.Impressions,
		CPM:            &accrual.DSPClearingCPM,
		Meta:           accrual.Meta,
	})

	// Line 4: Cr REVENUE_MEDIA (Revenue ↑)
	entry.Lines = append(entry.Lines, JournalLine{
		LineNumber:     4,
		AccountCode:    "4000",
		CounterpartyID: &dspID,
		Amount:         -revenue, // Cr < 0
		Currency:       accrual.Currency,
		FXRate:         accrual.FXRate,
		AmountUSD:      -revenue * accrual.FXRate,
		Impressions:    &accrual.Impressions,
		CPM:            &accrual.DSPClearingCPM,
		Meta:           accrual.Meta,
	})

	// Post to database
	return l.PostEntry(ctx, entry)
}

// PostEntry posts a journal entry to the database
func (l *Ledger) PostEntry(ctx context.Context, entry *JournalEntry) error {
	// Validate entry is balanced (sum of all lines = 0)
	sum := 0.0
	for _, line := range entry.Lines {
		sum += line.AmountUSD
	}
	if sum < -0.01 || sum > 0.01 { // Allow for rounding errors
		return fmt.Errorf("entry not balanced: sum=%.6f", sum)
	}

	// Start transaction
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer tx.Rollback()

	// Insert journal entry
	_, err = tx.ExecContext(ctx, `
		INSERT INTO accounting.journal_entries (
			id, entry_date, happened_at, entry_type, description,
			source_type, source_id, status, meta
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
	`, entry.ID, entry.EntryDate, entry.HappenedAt, entry.EntryType, entry.Description,
		entry.SourceType, entry.SourceID, entry.Status, entry.Meta)
	if err != nil {
		return fmt.Errorf("insert journal entry: %w", err)
	}

	// Insert journal lines
	for _, line := range entry.Lines {
		_, err = tx.ExecContext(ctx, `
			INSERT INTO accounting.journal_lines (
				entry_id, line_number, account_id, counterparty_id,
				amount, currency, fx_rate, amount_usd,
				impressions, cpm, meta
			) VALUES (
				$1, $2,
				(SELECT id FROM accounting.accounts WHERE code = $3),
				$4, $5, $6, $7, $8, $9, $10, $11
			)
		`, entry.ID, line.LineNumber, line.AccountCode, line.CounterpartyID,
			line.Amount, line.Currency, line.FXRate, line.AmountUSD,
			line.Impressions, line.CPM, line.Meta)
		if err != nil {
			return fmt.Errorf("insert journal line %d: %w", line.LineNumber, err)
		}
	}

	// Commit transaction
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}

	return nil
}

// GetAccountBalance returns the current balance of an account
func (l *Ledger) GetAccountBalance(ctx context.Context, accountCode string) (float64, error) {
	var balance float64
	err := l.db.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(jl.amount_usd), 0)
		FROM accounting.journal_lines jl
		JOIN accounting.accounts a ON a.id = jl.account_id
		JOIN accounting.journal_entries je ON je.id = jl.entry_id
		WHERE a.code = $1 AND je.status = 'POSTED'
	`, accountCode).Scan(&balance)
	return balance, err
}

// GetCounterpartyBalance returns AR or AP balance for a counterparty
func (l *Ledger) GetCounterpartyBalance(ctx context.Context, counterpartyCode string, accountType string) (float64, error) {
	var balance float64
	err := l.db.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(jl.amount_usd), 0)
		FROM accounting.journal_lines jl
		JOIN accounting.accounts a ON a.id = jl.account_id
		JOIN accounting.counterparties c ON c.id = jl.counterparty_id
		JOIN accounting.journal_entries je ON je.id = jl.entry_id
		WHERE c.code = $1 AND a.code = $2 AND je.status = 'POSTED'
	`, counterpartyCode, accountType).Scan(&balance)
	return balance, err
}

// ShouldBid implements guardrail logic for bidding
func ShouldBid(sspFloor, maxDspClearing, minMargin, feesRisk float64) bool {
	return maxDspClearing >= sspFloor+minMargin+feesRisk
}

// CalcSSPBid calculates what to bid on SSP given DSP max clearing price
func CalcSSPBid(maxDspClearing, minMargin, feesRisk, sspRulesCap float64) float64 {
	bid := maxDspClearing - minMargin - feesRisk
	if bid < 0 {
		return 0
	}
	if bid > sspRulesCap {
		return sspRulesCap
	}
	return bid
}

// Helper functions

func (l *Ledger) getAccountIDByCode(ctx context.Context, code string) (int, error) {
	var id int
	err := l.db.QueryRowContext(ctx, `
		SELECT id FROM accounting.accounts WHERE code = $1
	`, code).Scan(&id)
	return id, err
}

func (l *Ledger) getCounterpartyIDByCode(ctx context.Context, code string) (uuid.UUID, error) {
	var id uuid.UUID
	err := l.db.QueryRowContext(ctx, `
		SELECT id FROM accounting.counterparties WHERE code = $1
	`, code).Scan(&id)
	return id, err
}
