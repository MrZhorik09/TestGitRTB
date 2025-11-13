package accounting

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"time"

	"github.com/google/uuid"
)

// ReconciliationService handles reconciliation with SSP/DSP reports
type ReconciliationService struct {
	db     *sql.DB
	ledger *Ledger
}

// NewReconciliationService creates a new reconciliation service
func NewReconciliationService(db *sql.DB, ledger *Ledger) *ReconciliationService {
	return &ReconciliationService{
		db:     db,
		ledger: ledger,
	}
}

// Reconciliation represents a reconciliation report
type Reconciliation struct {
	ID                      uuid.UUID
	CounterpartyID          uuid.UUID
	CounterpartyCode        string
	PeriodStart             time.Time
	PeriodEnd               time.Time
	OurImpressions          int64
	OurAmount               float64
	PartnerImpressions      int64
	PartnerAmount           float64
	DiscrepancyImpressions  int64
	DiscrepancyAmount       float64
	DiscrepancyPercent      float64
	BillingSource           string // SSP, DSP, MIN, MAX
	FinalImpressions        int64
	FinalAmount             float64
	AdjustmentAmount        float64
	Status                  string // PENDING, RESOLVED, DISPUTED
	Notes                   string
	JournalEntryID          *uuid.UUID
}

// PartnerReport represents a report received from SSP/DSP
type PartnerReport struct {
	CounterpartyCode string
	PeriodStart      time.Time
	PeriodEnd        time.Time
	Impressions      int64
	Amount           float64
	Currency         string
	FXRate           float64
}

// Reconcile performs reconciliation between our records and partner's report
func (rs *ReconciliationService) Reconcile(ctx context.Context, partnerReport *PartnerReport) (*Reconciliation, error) {
	// Get counterparty
	cp, err := rs.getCounterparty(ctx, partnerReport.CounterpartyCode)
	if err != nil {
		return nil, fmt.Errorf("get counterparty: %w", err)
	}

	// Get our numbers
	ourData, err := rs.getOurNumbers(ctx, cp, partnerReport.PeriodStart, partnerReport.PeriodEnd)
	if err != nil {
		return nil, fmt.Errorf("get our numbers: %w", err)
	}

	// Calculate discrepancy
	discrepancyImps := ourData.Impressions - partnerReport.Impressions
	discrepancyAmount := ourData.Amount - partnerReport.Amount

	var discrepancyPercent float64
	if ourData.Impressions > 0 {
		discrepancyPercent = float64(discrepancyImps) / float64(ourData.Impressions) * 100.0
	}

	// Apply billing source rule
	var finalImpressions int64
	var finalAmount float64

	switch cp.BillingSource {
	case "SSP", "DSP":
		// Use partner's numbers if they are SSP/DSP
		if (cp.Kind == "SSP" && cp.BillingSource == "SSP") ||
			(cp.Kind == "DSP" && cp.BillingSource == "DSP") {
			finalImpressions = partnerReport.Impressions
			finalAmount = partnerReport.Amount
		} else {
			finalImpressions = ourData.Impressions
			finalAmount = ourData.Amount
		}
	case "MIN":
		finalImpressions = min(ourData.Impressions, partnerReport.Impressions)
		if finalImpressions == ourData.Impressions {
			finalAmount = ourData.Amount
		} else {
			finalAmount = partnerReport.Amount
		}
	case "MAX":
		finalImpressions = max(ourData.Impressions, partnerReport.Impressions)
		if finalImpressions == ourData.Impressions {
			finalAmount = ourData.Amount
		} else {
			finalAmount = partnerReport.Amount
		}
	default:
		finalImpressions = ourData.Impressions
		finalAmount = ourData.Amount
	}

	adjustmentAmount := finalAmount - ourData.Amount

	// Check if discrepancy is within cap
	status := "RESOLVED"
	if math.Abs(discrepancyPercent) > cp.DiscrepancyCapPercent {
		status = "DISPUTED"
	}

	recon := &Reconciliation{
		ID:                     uuid.New(),
		CounterpartyID:         cp.ID,
		CounterpartyCode:       cp.Code,
		PeriodStart:            partnerReport.PeriodStart,
		PeriodEnd:              partnerReport.PeriodEnd,
		OurImpressions:         ourData.Impressions,
		OurAmount:              ourData.Amount,
		PartnerImpressions:     partnerReport.Impressions,
		PartnerAmount:          partnerReport.Amount,
		DiscrepancyImpressions: discrepancyImps,
		DiscrepancyAmount:      discrepancyAmount,
		DiscrepancyPercent:     discrepancyPercent,
		BillingSource:          cp.BillingSource,
		FinalImpressions:       finalImpressions,
		FinalAmount:            finalAmount,
		AdjustmentAmount:       adjustmentAmount,
		Status:                 status,
	}

	// Save reconciliation
	if err := rs.SaveReconciliation(ctx, recon); err != nil {
		return nil, fmt.Errorf("save reconciliation: %w", err)
	}

	// Create adjustment journal entry if needed
	if adjustmentAmount != 0 && status == "RESOLVED" {
		if err := rs.createAdjustmentEntry(ctx, recon); err != nil {
			return nil, fmt.Errorf("create adjustment entry: %w", err)
		}
	}

	return recon, nil
}

type ourNumbers struct {
	Impressions int64
	Amount      float64
}

func (rs *ReconciliationService) getOurNumbers(ctx context.Context, cp *Counterparty, start, end time.Time) (*ourNumbers, error) {
	var accountCode string
	var amountSign string

	if cp.Kind == "DSP" {
		accountCode = "1100" // AR_DSP
		amountSign = "> 0"   // Debits
	} else {
		accountCode = "2000" // AP_SSP
		amountSign = "< 0"   // Credits
	}

	var result ourNumbers
	err := rs.db.QueryRowContext(ctx, fmt.Sprintf(`
		SELECT
			COALESCE(SUM(impressions), 0) AS impressions,
			COALESCE(ABS(SUM(amount_usd)), 0) AS amount
		FROM accounting.journal_lines jl
		JOIN accounting.journal_entries je ON je.id = jl.entry_id
		JOIN accounting.accounts a ON a.id = jl.account_id
		WHERE jl.counterparty_id = $1
		  AND a.code = $2
		  AND je.entry_date >= $3
		  AND je.entry_date < $4
		  AND je.status = 'POSTED'
		  AND jl.amount %s
	`, amountSign), cp.ID, accountCode, start, end).Scan(&result.Impressions, &result.Amount)

	return &result, err
}

func (rs *ReconciliationService) getCounterparty(ctx context.Context, code string) (*Counterparty, error) {
	var cp Counterparty
	err := rs.db.QueryRowContext(ctx, `
		SELECT id, code, legal_name, kind, currency, net_terms, credit_limit,
		       holdback_percent, billing_source, discrepancy_cap_percent, status
		FROM accounting.counterparties
		WHERE code = $1
	`, code).Scan(&cp.ID, &cp.Code, &cp.LegalName, &cp.Kind, &cp.Currency,
		&cp.NetTerms, &cp.CreditLimit, &cp.HoldbackPercent,
		&cp.BillingSource, &cp.DiscrepancyCapPercent, &cp.Status)
	return &cp, err
}

func (rs *ReconciliationService) SaveReconciliation(ctx context.Context, recon *Reconciliation) error {
	_, err := rs.db.ExecContext(ctx, `
		INSERT INTO accounting.reconciliations (
			id, counterparty_id, period_start, period_end,
			our_impressions, our_amount, partner_impressions, partner_amount,
			discrepancy_impressions, discrepancy_amount, discrepancy_percent,
			billing_source, final_impressions, final_amount, adjustment_amount,
			status, notes
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)
	`, recon.ID, recon.CounterpartyID, recon.PeriodStart, recon.PeriodEnd,
		recon.OurImpressions, recon.OurAmount, recon.PartnerImpressions, recon.PartnerAmount,
		recon.DiscrepancyImpressions, recon.DiscrepancyAmount, recon.DiscrepancyPercent,
		recon.BillingSource, recon.FinalImpressions, recon.FinalAmount, recon.AdjustmentAmount,
		recon.Status, recon.Notes)
	return err
}

func (rs *ReconciliationService) createAdjustmentEntry(ctx context.Context, recon *Reconciliation) error {
	// Get counterparty
	cp, err := rs.getCounterparty(ctx, recon.CounterpartyCode)
	if err != nil {
		return err
	}

	// Create adjustment journal entry
	entry := &JournalEntry{
		ID:          uuid.New(),
		EntryDate:   time.Now().UTC().Truncate(24 * time.Hour),
		HappenedAt:  time.Now().UTC(),
		EntryType:   "ADJUSTMENT",
		Description: fmt.Sprintf("Reconciliation adjustment for %s (%s to %s)", cp.Code, recon.PeriodStart.Format("2006-01-02"), recon.PeriodEnd.Format("2006-01-02")),
		SourceType:  "RECONCILIATION",
		SourceID:    recon.ID.String(),
		Status:      "POSTED",
		Lines:       make([]JournalLine, 0, 2),
	}

	if cp.Kind == "DSP" {
		// Adjust AR and Revenue
		// If adjustment is positive: Dr AR, Cr Revenue (more revenue)
		// If adjustment is negative: Cr AR, Dr Revenue (less revenue)
		entry.Lines = append(entry.Lines, JournalLine{
			LineNumber:     1,
			AccountCode:    "1100", // AR_DSP
			CounterpartyID: &cp.ID,
			Amount:         recon.AdjustmentAmount,
			Currency:       cp.Currency,
			FXRate:         1.0,
			AmountUSD:      recon.AdjustmentAmount,
		})
		entry.Lines = append(entry.Lines, JournalLine{
			LineNumber:     2,
			AccountCode:    "4000", // REVENUE_MEDIA
			CounterpartyID: &cp.ID,
			Amount:         -recon.AdjustmentAmount,
			Currency:       cp.Currency,
			FXRate:         1.0,
			AmountUSD:      -recon.AdjustmentAmount,
		})
	} else {
		// Adjust AP and COGS
		// If adjustment is positive: Dr COGS, Cr AP (more cost)
		// If adjustment is negative: Cr COGS, Dr AP (less cost)
		entry.Lines = append(entry.Lines, JournalLine{
			LineNumber:     1,
			AccountCode:    "5000", // COGS_MEDIA
			CounterpartyID: &cp.ID,
			Amount:         recon.AdjustmentAmount,
			Currency:       cp.Currency,
			FXRate:         1.0,
			AmountUSD:      recon.AdjustmentAmount,
		})
		entry.Lines = append(entry.Lines, JournalLine{
			LineNumber:     2,
			AccountCode:    "2000", // AP_SSP
			CounterpartyID: &cp.ID,
			Amount:         -recon.AdjustmentAmount,
			Currency:       cp.Currency,
			FXRate:         1.0,
			AmountUSD:      -recon.AdjustmentAmount,
		})
	}

	// Post entry
	if err := rs.ledger.PostEntry(ctx, entry); err != nil {
		return err
	}

	// Update reconciliation with journal entry ID
	_, err = rs.db.ExecContext(ctx, `
		UPDATE accounting.reconciliations
		SET journal_entry_id = $1, resolved_at = NOW()
		WHERE id = $2
	`, entry.ID, recon.ID)

	return err
}

func min(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func max(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
