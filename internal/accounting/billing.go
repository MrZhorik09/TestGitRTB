package accounting

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// BillingService handles invoice generation and payment tracking
type BillingService struct {
	db     *sql.DB
	ledger *Ledger
}

// NewBillingService creates a new billing service
func NewBillingService(db *sql.DB, ledger *Ledger) *BillingService {
	return &BillingService{
		db:     db,
		ledger: ledger,
	}
}

// Invoice represents an AR or AP invoice
type Invoice struct {
	ID                     uuid.UUID
	InvoiceNumber          string
	CounterpartyID         uuid.UUID
	CounterpartyCode       string
	CounterpartyName       string
	Kind                   string // PAYABLE or RECEIVABLE
	PeriodStart            time.Time
	PeriodEnd              time.Time
	IssueDate              time.Time
	DueDate                time.Time
	Currency               string
	Subtotal               float64
	Tax                    float64
	Total                  float64
	PaidAmount             float64
	Balance                float64
	Status                 string // DRAFT, SENT, PARTIAL, PAID, OVERDUE, VOID
	NetTerms               int
	Lines                  []InvoiceLine
	JournalEntryID         *uuid.UUID
	Meta                   map[string]interface{}
}

// InvoiceLine represents a line item on an invoice
type InvoiceLine struct {
	ID          int64
	InvoiceID   uuid.UUID
	LineNumber  int
	LineKind    string // MEDIA, FEE, ADJUSTMENT, TAX, DISCOUNT
	Description string
	Impressions *int64
	Clicks      *int64
	CPM         *float64
	CPC         *float64
	Amount      float64
	Meta        map[string]interface{}
}

// ClosePerio generates invoices for a billing period
func (bs *BillingService) ClosePeriod(ctx context.Context, periodStart, periodEnd time.Time) ([]*Invoice, error) {
	// Get all counterparties
	counterparties, err := bs.getActiveCounterparties(ctx)
	if err != nil {
		return nil, fmt.Errorf("get counterparties: %w", err)
	}

	invoices := make([]*Invoice, 0)

	for _, cp := range counterparties {
		var invoice *Invoice
		var err error

		if cp.Kind == "DSP" {
			// Generate RECEIVABLE invoice (AR)
			invoice, err = bs.generateDSPInvoice(ctx, cp, periodStart, periodEnd)
		} else if cp.Kind == "SSP" {
			// Generate PAYABLE invoice (AP)
			invoice, err = bs.generateSSPInvoice(ctx, cp, periodStart, periodEnd)
		}

		if err != nil {
			return nil, fmt.Errorf("generate invoice for %s: %w", cp.Code, err)
		}

		if invoice != nil && invoice.Total != 0 {
			invoices = append(invoices, invoice)
		}
	}

	return invoices, nil
}

// Counterparty represents a partner (SSP or DSP)
type Counterparty struct {
	ID                      uuid.UUID
	Code                    string
	LegalName               string
	Kind                    string
	Currency                string
	NetTerms                int
	CreditLimit             float64
	HoldbackPercent         float64
	BillingSource           string
	DiscrepancyCapPercent   float64
	Status                  string
}

func (bs *BillingService) getActiveCounterparties(ctx context.Context) ([]*Counterparty, error) {
	rows, err := bs.db.QueryContext(ctx, `
		SELECT id, code, legal_name, kind, currency, net_terms, credit_limit,
		       holdback_percent, billing_source, discrepancy_cap_percent, status
		FROM accounting.counterparties
		WHERE status = 'ACTIVE'
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	counterparties := make([]*Counterparty, 0)
	for rows.Next() {
		var cp Counterparty
		err := rows.Scan(&cp.ID, &cp.Code, &cp.LegalName, &cp.Kind, &cp.Currency,
			&cp.NetTerms, &cp.CreditLimit, &cp.HoldbackPercent,
			&cp.BillingSource, &cp.DiscrepancyCapPercent, &cp.Status)
		if err != nil {
			return nil, err
		}
		counterparties = append(counterparties, &cp)
	}

	return counterparties, nil
}

// generateDSPInvoice generates a RECEIVABLE invoice for a DSP
func (bs *BillingService) generateDSPInvoice(ctx context.Context, cp *Counterparty, periodStart, periodEnd time.Time) (*Invoice, error) {
	// Aggregate from journal_lines where account = AR_DSP
	type AggResult struct {
		Impressions int64
		Amount      float64
		AvgCPM      float64
	}

	var agg AggResult
	err := bs.db.QueryRowContext(ctx, `
		SELECT
			COALESCE(SUM(impressions), 0) AS impressions,
			COALESCE(SUM(amount_usd), 0) AS amount,
			CASE WHEN SUM(impressions) > 0
			     THEN SUM(amount_usd) * 1000.0 / SUM(impressions)
			     ELSE 0
			END AS avg_cpm
		FROM accounting.journal_lines jl
		JOIN accounting.journal_entries je ON je.id = jl.entry_id
		JOIN accounting.accounts a ON a.id = jl.account_id
		WHERE jl.counterparty_id = $1
		  AND a.code = '1100'  -- AR_DSP
		  AND je.entry_date >= $2
		  AND je.entry_date < $3
		  AND je.status = 'POSTED'
		  AND jl.amount > 0    -- Only debits (AR increase)
	`, cp.ID, periodStart, periodEnd).Scan(&agg.Impressions, &agg.Amount, &agg.AvgCPM)

	if err != nil {
		return nil, err
	}

	if agg.Amount == 0 {
		return nil, nil // No activity
	}

	// Create invoice
	invoice := &Invoice{
		ID:               uuid.New(),
		InvoiceNumber:    fmt.Sprintf("AR-%s-%s", cp.Code, periodStart.Format("2006-01")),
		CounterpartyID:   cp.ID,
		CounterpartyCode: cp.Code,
		CounterpartyName: cp.LegalName,
		Kind:             "RECEIVABLE",
		PeriodStart:      periodStart,
		PeriodEnd:        periodEnd,
		IssueDate:        time.Now().UTC().Truncate(24 * time.Hour),
		DueDate:          time.Now().UTC().Truncate(24 * time.Hour).AddDate(0, 0, cp.NetTerms),
		Currency:         cp.Currency,
		NetTerms:         cp.NetTerms,
		Status:           "DRAFT",
		Lines:            make([]InvoiceLine, 0),
	}

	// Add media line
	invoice.Lines = append(invoice.Lines, InvoiceLine{
		LineNumber:  1,
		LineKind:    "MEDIA",
		Description: fmt.Sprintf("Media Revenue - %s to %s", periodStart.Format("2006-01-02"), periodEnd.Format("2006-01-02")),
		Impressions: &agg.Impressions,
		CPM:         &agg.AvgCPM,
		Amount:      agg.Amount,
		Meta: map[string]interface{}{
			"period_start": periodStart,
			"period_end":   periodEnd,
		},
	})

	// Calculate subtotal and total
	invoice.Subtotal = agg.Amount
	invoice.Tax = 0 // TODO: Calculate tax based on jurisdiction
	invoice.Total = invoice.Subtotal + invoice.Tax
	invoice.Balance = invoice.Total

	return invoice, nil
}

// generateSSPInvoice generates a PAYABLE invoice for an SSP
func (bs *BillingService) generateSSPInvoice(ctx context.Context, cp *Counterparty, periodStart, periodEnd time.Time) (*Invoice, error) {
	// Aggregate from journal_lines where account = AP_SSP
	type AggResult struct {
		Impressions int64
		Amount      float64
		AvgCPM      float64
	}

	var agg AggResult
	err := bs.db.QueryRowContext(ctx, `
		SELECT
			COALESCE(SUM(impressions), 0) AS impressions,
			COALESCE(ABS(SUM(amount_usd)), 0) AS amount,  -- ABS because AP is negative
			CASE WHEN SUM(impressions) > 0
			     THEN ABS(SUM(amount_usd)) * 1000.0 / SUM(impressions)
			     ELSE 0
			END AS avg_cpm
		FROM accounting.journal_lines jl
		JOIN accounting.journal_entries je ON je.id = jl.entry_id
		JOIN accounting.accounts a ON a.id = jl.account_id
		WHERE jl.counterparty_id = $1
		  AND a.code = '2000'  -- AP_SSP
		  AND je.entry_date >= $2
		  AND je.entry_date < $3
		  AND je.status = 'POSTED'
		  AND jl.amount < 0    -- Only credits (AP increase)
	`, cp.ID, periodStart, periodEnd).Scan(&agg.Impressions, &agg.Amount, &agg.AvgCPM)

	if err != nil {
		return nil, err
	}

	if agg.Amount == 0 {
		return nil, nil // No activity
	}

	// Create invoice
	invoice := &Invoice{
		ID:               uuid.New(),
		InvoiceNumber:    fmt.Sprintf("AP-%s-%s", cp.Code, periodStart.Format("2006-01")),
		CounterpartyID:   cp.ID,
		CounterpartyCode: cp.Code,
		CounterpartyName: cp.LegalName,
		Kind:             "PAYABLE",
		PeriodStart:      periodStart,
		PeriodEnd:        periodEnd,
		IssueDate:        time.Now().UTC().Truncate(24 * time.Hour),
		DueDate:          time.Now().UTC().Truncate(24 * time.Hour).AddDate(0, 0, cp.NetTerms),
		Currency:         cp.Currency,
		NetTerms:         cp.NetTerms,
		Status:           "DRAFT",
		Lines:            make([]InvoiceLine, 0),
	}

	// Add media line
	invoice.Lines = append(invoice.Lines, InvoiceLine{
		LineNumber:  1,
		LineKind:    "MEDIA",
		Description: fmt.Sprintf("Media Cost - %s to %s", periodStart.Format("2006-01-02"), periodEnd.Format("2006-01-02")),
		Impressions: &agg.Impressions,
		CPM:         &agg.AvgCPM,
		Amount:      agg.Amount,
		Meta: map[string]interface{}{
			"period_start": periodStart,
			"period_end":   periodEnd,
		},
	})

	// Calculate subtotal and total
	invoice.Subtotal = agg.Amount
	invoice.Tax = 0 // TODO: Calculate tax based on jurisdiction
	invoice.Total = invoice.Subtotal + invoice.Tax
	invoice.Balance = invoice.Total

	return invoice, nil
}

// SaveInvoice saves an invoice to the database
func (bs *BillingService) SaveInvoice(ctx context.Context, invoice *Invoice) error {
	tx, err := bs.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer tx.Rollback()

	// Insert invoice
	_, err = tx.ExecContext(ctx, `
		INSERT INTO accounting.invoices (
			id, invoice_number, counterparty_id, kind,
			period_start, period_end, issue_date, due_date,
			currency, subtotal, tax, total, balance,
			status, net_terms, meta
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
	`, invoice.ID, invoice.InvoiceNumber, invoice.CounterpartyID, invoice.Kind,
		invoice.PeriodStart, invoice.PeriodEnd, invoice.IssueDate, invoice.DueDate,
		invoice.Currency, invoice.Subtotal, invoice.Tax, invoice.Total, invoice.Balance,
		invoice.Status, invoice.NetTerms, invoice.Meta)
	if err != nil {
		return fmt.Errorf("insert invoice: %w", err)
	}

	// Insert invoice lines
	for _, line := range invoice.Lines {
		_, err = tx.ExecContext(ctx, `
			INSERT INTO accounting.invoice_lines (
				invoice_id, line_number, line_kind, description,
				impressions, cpm, amount, meta
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		`, invoice.ID, line.LineNumber, line.LineKind, line.Description,
			line.Impressions, line.CPM, line.Amount, line.Meta)
		if err != nil {
			return fmt.Errorf("insert invoice line %d: %w", line.LineNumber, err)
		}
	}

	return tx.Commit()
}

// GetARByDSP returns accounts receivable balance for a DSP
func (bs *BillingService) GetARByDSP(ctx context.Context, dspCode string) (float64, error) {
	return bs.ledger.GetCounterpartyBalance(ctx, dspCode, "1100") // AR_DSP account
}

// GetAPBySSP returns accounts payable balance for an SSP
func (bs *BillingService) GetAPBySSP(ctx context.Context, sspCode string) (float64, error) {
	return bs.ledger.GetCounterpartyBalance(ctx, sspCode, "2000") // AP_SSP account
}

// GetDSO calculates Days Sales Outstanding (AR aging)
func (bs *BillingService) GetDSO(ctx context.Context) (float64, error) {
	var dso float64
	err := bs.db.QueryRowContext(ctx, `
		SELECT
			CASE WHEN SUM(i.total) > 0
			     THEN SUM((CURRENT_DATE - i.due_date) * i.balance) / SUM(i.balance)
			     ELSE 0
			END AS dso
		FROM accounting.invoices i
		WHERE i.kind = 'RECEIVABLE'
		  AND i.status NOT IN ('PAID', 'VOID')
	`).Scan(&dso)
	return dso, err
}

// GetDPO calculates Days Payable Outstanding (AP aging)
func (bs *BillingService) GetDPO(ctx context.Context) (float64, error) {
	var dpo float64
	err := bs.db.QueryRowContext(ctx, `
		SELECT
			CASE WHEN SUM(i.total) > 0
			     THEN SUM((CURRENT_DATE - i.due_date) * i.balance) / SUM(i.balance)
			     ELSE 0
			END AS dpo
		FROM accounting.invoices i
		WHERE i.kind = 'PAYABLE'
		  AND i.status NOT IN ('PAID', 'VOID')
	`).Scan(&dpo)
	return dpo, err
}

// CheckCreditLimit checks if DSP is within credit limit
func (bs *BillingService) CheckCreditLimit(ctx context.Context, dspCode string) (bool, float64, float64, error) {
	var creditLimit, arBalance float64
	err := bs.db.QueryRowContext(ctx, `
		SELECT c.credit_limit, COALESCE(ab.balance_usd, 0)
		FROM accounting.counterparties c
		LEFT JOIN accounting.account_balances ab ON ab.account_code = '1100'  -- AR_DSP
		WHERE c.code = $1 AND c.kind = 'DSP'
	`, dspCode).Scan(&creditLimit, &arBalance)

	if err != nil {
		return false, 0, 0, err
	}

	withinLimit := arBalance <= creditLimit
	return withinLimit, arBalance, creditLimit, nil
}
