package payment

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// InvoiceService сервис для работы с инвойсами
type InvoiceService struct {
	db *sql.DB
}

// NewInvoiceService создает новый сервис
func NewInvoiceService(db *sql.DB) *InvoiceService {
	return &InvoiceService{db: db}
}

// CreateInvoiceRequest запрос на создание инвойса
type CreateInvoiceRequest struct {
	CounterpartyID string  `json:"counterparty_id"` // UUID контрагента
	Kind           string  `json:"kind"`            // RECEIVABLE или PAYABLE
	Currency       string  `json:"currency"`        // RUB, USD, EUR
	Total          float64 `json:"total"`           // Сумма
	Description    string  `json:"description"`     // Описание
	SettlementID   string  `json:"settlement_id"`   // ID расчета (опционально)
	DueDays        int     `json:"due_days"`        // Срок оплаты в днях (опционально)
}

// CreateInvoice создает новый инвойс
func (is *InvoiceService) CreateInvoice(ctx context.Context, req *CreateInvoiceRequest) (*Invoice, error) {
	// Валидация
	if req.CounterpartyID == "" {
		return nil, fmt.Errorf("counterparty_id is required")
	}

	if req.Kind != "RECEIVABLE" && req.Kind != "PAYABLE" {
		return nil, fmt.Errorf("kind must be RECEIVABLE or PAYABLE")
	}

	if req.Total <= 0 {
		return nil, fmt.Errorf("total must be positive")
	}

	counterpartyID, err := uuid.Parse(req.CounterpartyID)
	if err != nil {
		return nil, fmt.Errorf("invalid counterparty_id: %w", err)
	}

	// Генерация public_id: INV-2025-01-15-001
	publicID := generateInvoicePublicID()

	// Расчет due_date
	var dueDate *time.Time
	if req.DueDays > 0 {
		d := time.Now().UTC().AddDate(0, 0, req.DueDays)
		dueDate = &d
	}

	// Вставка в БД
	inv := &Invoice{
		ID:             uuid.New(),
		PublicID:       publicID,
		CounterpartyID: counterpartyID,
		Kind:           req.Kind,
		Status:         "OPEN",
		Currency:       req.Currency,
		Total:          req.Total,
		Paid:           0,
		Description:    req.Description,
		DueDate:        dueDate,
		CreatedAt:      time.Now().UTC(),
	}

	if req.SettlementID != "" {
		inv.SettlementID = &req.SettlementID
	}

	query := `
		INSERT INTO invoices (id, public_id, counterparty_id, kind, status, currency, total, paid, description, settlement_id, due_date, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
	`

	_, err = is.db.ExecContext(ctx, query,
		inv.ID,
		inv.PublicID,
		inv.CounterpartyID,
		inv.Kind,
		inv.Status,
		inv.Currency,
		inv.Total,
		inv.Paid,
		inv.Description,
		inv.SettlementID,
		inv.DueDate,
		inv.CreatedAt,
	)

	if err != nil {
		return nil, fmt.Errorf("insert invoice: %w", err)
	}

	return inv, nil
}

// GetInvoice получает инвойс по ID
func (is *InvoiceService) GetInvoice(ctx context.Context, publicID string) (*Invoice, error) {
	inv := &Invoice{}

	query := `
		SELECT id, public_id, counterparty_id, kind, status, currency, total, paid, description, settlement_id, due_date, created_at
		FROM invoices
		WHERE public_id = $1
	`

	err := is.db.QueryRowContext(ctx, query, publicID).Scan(
		&inv.ID,
		&inv.PublicID,
		&inv.CounterpartyID,
		&inv.Kind,
		&inv.Status,
		&inv.Currency,
		&inv.Total,
		&inv.Paid,
		&inv.Description,
		&inv.SettlementID,
		&inv.DueDate,
		&inv.CreatedAt,
	)

	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("invoice not found")
	}

	if err != nil {
		return nil, err
	}

	return inv, nil
}

// ListInvoices возвращает список инвойсов
func (is *InvoiceService) ListInvoices(ctx context.Context, filters map[string]string) ([]*Invoice, error) {
	query := `
		SELECT id, public_id, counterparty_id, kind, status, currency, total, paid, description, settlement_id, due_date, created_at
		FROM invoices
		WHERE 1=1
	`

	args := []interface{}{}
	argPos := 1

	// Фильтры
	if kind := filters["kind"]; kind != "" {
		query += fmt.Sprintf(" AND kind = $%d", argPos)
		args = append(args, kind)
		argPos++
	}

	if status := filters["status"]; status != "" {
		query += fmt.Sprintf(" AND status = $%d", argPos)
		args = append(args, status)
		argPos++
	}

	if counterpartyID := filters["counterparty_id"]; counterpartyID != "" {
		query += fmt.Sprintf(" AND counterparty_id = $%d", argPos)
		args = append(args, counterpartyID)
		argPos++
	}

	query += " ORDER BY created_at DESC LIMIT 100"

	rows, err := is.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	invoices := []*Invoice{}

	for rows.Next() {
		inv := &Invoice{}
		err := rows.Scan(
			&inv.ID,
			&inv.PublicID,
			&inv.CounterpartyID,
			&inv.Kind,
			&inv.Status,
			&inv.Currency,
			&inv.Total,
			&inv.Paid,
			&inv.Description,
			&inv.SettlementID,
			&inv.DueDate,
			&inv.CreatedAt,
		)
		if err != nil {
			return nil, err
		}
		invoices = append(invoices, inv)
	}

	return invoices, nil
}

// GetInvoiceBalance получает баланс инвойса (total - paid)
func (is *InvoiceService) GetInvoiceBalance(ctx context.Context, publicID string) (float64, error) {
	var balance float64

	query := `SELECT (total - paid) AS balance FROM invoices WHERE public_id = $1`
	err := is.db.QueryRowContext(ctx, query, publicID).Scan(&balance)

	if err != nil {
		return 0, err
	}

	return balance, nil
}

// ============================================================
// ВСПОМОГАТЕЛЬНЫЕ ФУНКЦИИ
// ============================================================

// generateInvoicePublicID генерирует public_id вида INV-2025-01-15-001
func generateInvoicePublicID() string {
	now := time.Now().UTC()
	timestamp := now.Format("2006-01-02")
	milliseconds := now.UnixNano() / 1000000 % 1000

	return fmt.Sprintf("INV-%s-%03d", timestamp, milliseconds)
}
