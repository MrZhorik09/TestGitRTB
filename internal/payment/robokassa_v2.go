package payment

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// RobokassaConfig конфигурация Robokassa
type RobokassaConfig struct {
	MerchantLogin string
	Password1     string // для подписи инициации
	Password2     string // для подписи ResultURL
	SignatureAlg  string // "SHA256" или "MD5"
	IsTest        bool
	SuccessURL    string
	FailURL       string
	ResultURL     string
	Currency      string // "RUB"
}

// RobokassaService сервис для работы с Robokassa
type RobokassaService struct {
	cfg *RobokassaConfig
	db  *sql.DB
}

// NewRobokassaService создает новый сервис
func NewRobokassaService(cfg *RobokassaConfig, db *sql.DB) *RobokassaService {
	return &RobokassaService{
		cfg: cfg,
		db:  db,
	}
}

// ============================================================
// ПОДПИСЬ (SHA-256 или MD5)
// ============================================================

// Sign генерирует подпись (Hash в uppercase)
func Sign(s, alg string) string {
	switch strings.ToUpper(alg) {
	case "SHA256":
		h := sha256.Sum256([]byte(s))
		return strings.ToUpper(hex.EncodeToString(h[:]))
	case "MD5":
		h := md5.Sum([]byte(s))
		return strings.ToUpper(hex.EncodeToString(h[:]))
	default:
		panic("unsupported signature algorithm: " + alg)
	}
}

// ============================================================
// ГЕНЕРАЦИЯ ССЫЛКИ НА ОПЛАТУ
// ============================================================

// RobokassaInitURL генерирует URL для оплаты
// Формула подписи ИНИЦИАЦИИ: MerchantLogin:OutSum:InvId:Password1
func (rs *RobokassaService) RobokassaInitURL(ctx context.Context, inv *Invoice) (string, error) {
	outSum := fmt.Sprintf("%.2f", inv.Total) // Robokassa требует 2 знака после запятой
	invID := inv.PublicID

	// Строка для подписи ИНИЦИАЦИИ
	signatureString := fmt.Sprintf("%s:%s:%s:%s",
		rs.cfg.MerchantLogin,
		outSum,
		invID,
		rs.cfg.Password1,
	)

	signature := Sign(signatureString, rs.cfg.SignatureAlg)

	// Генерация Receipt (54-ФЗ)
	receiptJSON := rs.buildReceiptJSON(inv)

	// Формирование URL параметров
	v := url.Values{}
	v.Set("MerchantLogin", rs.cfg.MerchantLogin)
	v.Set("InvId", invID)
	v.Set("OutSum", outSum)
	v.Set("Description", inv.Description)
	v.Set("SignatureValue", signature)

	if rs.cfg.IsTest {
		v.Set("IsTest", "1")
	}

	if receiptJSON != "" {
		v.Set("Receipt", receiptJSON) // URL-encode автоматически
	}

	if rs.cfg.SuccessURL != "" {
		v.Set("SuccessURL", rs.cfg.SuccessURL)
	}

	if rs.cfg.FailURL != "" {
		v.Set("FailURL", rs.cfg.FailURL)
	}

	// Email плательщика (если есть)
	counterparty, err := rs.getCounterparty(ctx, inv.CounterpartyID)
	if err == nil && counterparty.Email != "" {
		v.Set("Email", counterparty.Email)
	}

	paymentURL := "https://auth.robokassa.ru/Merchant/Index.aspx?" + v.Encode()

	log.Printf("[Robokassa] Generated payment URL: invoice=%s amount=%s %s",
		invID, outSum, rs.cfg.Currency)

	return paymentURL, nil
}

// buildReceiptJSON создает JSON чека для 54-ФЗ
func (rs *RobokassaService) buildReceiptJSON(inv *Invoice) string {
	receipt := map[string]interface{}{
		"sno": "usn_income", // Система налогообложения
		"items": []map[string]interface{}{
			{
				"name":           inv.Description,
				"quantity":       1,
				"sum":            inv.Total,
				"tax":            "vat0", // НДС 0% (можно настроить: vat20, vat10, vat0, none)
				"payment_method": "full_payment",
				"payment_object": "service",
			},
		},
	}

	receiptBytes, err := json.Marshal(receipt)
	if err != nil {
		log.Printf("[Robokassa] Failed to marshal receipt: %v", err)
		return ""
	}

	return string(receiptBytes)
}

// ============================================================
// ОБРАБОТКА RESULT URL (ВЕБХУК ОТ ROBOKASSA)
// ============================================================

// RobokassaResultParams параметры от ResultURL
type RobokassaResultParams struct {
	OutSum         string
	InvId          string
	SignatureValue string
	PaymentMethod  string
	RawParams      map[string]string
}

// ValidateAndProcessResult проверяет подпись и обрабатывает платеж
// Формула подписи RESULT: OutSum:InvId:Password2
func (rs *RobokassaService) ValidateAndProcessResult(ctx context.Context, params *RobokassaResultParams) error {
	// 1. Проверка подписи
	signatureString := fmt.Sprintf("%s:%s:%s",
		params.OutSum,
		params.InvId,
		rs.cfg.Password2,
	)

	expectedSignature := Sign(signatureString, rs.cfg.SignatureAlg)
	gotSignature := strings.ToUpper(params.SignatureValue)

	if expectedSignature != gotSignature {
		return fmt.Errorf("invalid signature: expected=%s got=%s", expectedSignature, gotSignature)
	}

	log.Printf("[Robokassa] Signature validated: InvId=%s", params.InvId)

	// 2. Проверка идемпотентности (через payment_webhooks)
	alreadyProcessed, err := rs.checkWebhookProcessed(ctx, "robokassa", params.InvId)
	if err != nil {
		return fmt.Errorf("check webhook: %w", err)
	}

	if alreadyProcessed {
		log.Printf("[Robokassa] Webhook already processed: InvId=%s (idempotent)", params.InvId)
		return nil // Успешно, но ничего не делаем
	}

	// 3. Загрузка инвойса
	inv, err := rs.loadInvoiceByPublicID(ctx, params.InvId)
	if err != nil {
		return fmt.Errorf("load invoice: %w", err)
	}

	// 4. Проверка статуса инвойса
	if inv.Status != "OPEN" && inv.Status != "SENT" && inv.Status != "PARTIAL" {
		return fmt.Errorf("invoice status is %s, cannot process payment", inv.Status)
	}

	// 5. Проверка суммы
	outSum, err := strconv.ParseFloat(params.OutSum, 64)
	if err != nil {
		return fmt.Errorf("invalid OutSum: %w", err)
	}

	// Допускаем небольшую погрешность (0.01)
	if !amountsEqual(outSum, inv.Total) {
		return fmt.Errorf("amount mismatch: expected=%.2f got=%.2f", inv.Total, outSum)
	}

	log.Printf("[Robokassa] Amount validated: %.2f %s", outSum, inv.Currency)

	// 6. Логирование вебхука (для идемпотентности)
	if err := rs.logWebhook(ctx, "robokassa", params.InvId, params.RawParams); err != nil {
		log.Printf("[Robokassa] Failed to log webhook: %v", err)
		// Не фатально, продолжаем
	}

	// 7. Создание платежа и применение к инвойсу
	if err := rs.createPaymentAndApply(ctx, inv, outSum, params); err != nil {
		return fmt.Errorf("create payment: %w", err)
	}

	log.Printf("[Robokassa] Payment processed successfully: InvId=%s amount=%.2f", params.InvId, outSum)

	return nil
}

// ============================================================
// РАБОТА С БД
// ============================================================

// loadInvoiceByPublicID загружает инвойс по public_id
func (rs *RobokassaService) loadInvoiceByPublicID(ctx context.Context, publicID string) (*Invoice, error) {
	inv := &Invoice{}

	query := `
		SELECT id, public_id, counterparty_id, kind, status, currency, total, paid, description, settlement_id, due_date, created_at
		FROM invoices
		WHERE public_id = $1
	`

	err := rs.db.QueryRowContext(ctx, query, publicID).Scan(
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
		return nil, fmt.Errorf("invoice not found: %s", publicID)
	}

	if err != nil {
		return nil, err
	}

	return inv, nil
}

// getCounterparty получает контрагента
func (rs *RobokassaService) getCounterparty(ctx context.Context, id uuid.UUID) (*Counterparty, error) {
	cp := &Counterparty{}

	query := `SELECT id, type, name, email FROM counterparties WHERE id = $1`
	err := rs.db.QueryRowContext(ctx, query, id).Scan(&cp.ID, &cp.Type, &cp.Name, &cp.Email)

	if err != nil {
		return nil, err
	}

	return cp, nil
}

// checkWebhookProcessed проверяет, был ли вебхук уже обработан
func (rs *RobokassaService) checkWebhookProcessed(ctx context.Context, provider, externalID string) (bool, error) {
	var exists bool

	query := `SELECT EXISTS(SELECT 1 FROM payment_webhooks WHERE provider = $1 AND external_id = $2)`
	err := rs.db.QueryRowContext(ctx, query, provider, externalID).Scan(&exists)

	return exists, err
}

// logWebhook логирует вебхук в payment_webhooks
func (rs *RobokassaService) logWebhook(ctx context.Context, provider, externalID string, payload map[string]string) error {
	payloadJSON, _ := json.Marshal(payload)

	query := `
		INSERT INTO payment_webhooks (provider, external_id, payload, processed)
		VALUES ($1, $2, $3, TRUE)
		ON CONFLICT (provider, external_id) DO NOTHING
	`

	_, err := rs.db.ExecContext(ctx, query, provider, externalID, payloadJSON)
	return err
}

// createPaymentAndApply создает платеж и применяет к инвойсу
func (rs *RobokassaService) createPaymentAndApply(ctx context.Context, inv *Invoice, amount float64, params *RobokassaResultParams) error {
	tx, err := rs.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// 1. Создание payment
	paymentID := uuid.New()
	paymentMeta, _ := json.Marshal(params.RawParams)

	queryPayment := `
		INSERT INTO payments (id, counterparty_id, currency, paid_at, amount, method, reference, status, meta)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
	`

	_, err = tx.ExecContext(ctx, queryPayment,
		paymentID,
		inv.CounterpartyID,
		inv.Currency,
		time.Now().UTC(),
		amount,
		"robokassa",
		params.PaymentMethod,
		"confirmed",
		paymentMeta,
	)

	if err != nil {
		return fmt.Errorf("insert payment: %w", err)
	}

	// 2. Применение платежа к инвойсу (payment_applications)
	queryApply := `
		INSERT INTO payment_applications (payment_id, invoice_id, amount)
		VALUES ($1, $2, $3)
	`

	_, err = tx.ExecContext(ctx, queryApply, paymentID, inv.ID, amount)
	if err != nil {
		return fmt.Errorf("insert payment_application: %w", err)
	}

	// 3. Бухгалтерские проводки: Dr CASH / Cr AR_DSP_{id}
	counterparty, err := rs.getCounterparty(ctx, inv.CounterpartyID)
	if err != nil {
		return fmt.Errorf("get counterparty: %w", err)
	}

	arAccount := fmt.Sprintf("AR_%s_%s", strings.ToUpper(counterparty.Type), counterparty.ID.String())

	// Dr CASH +amount
	queryDrCash := `
		INSERT INTO ledger_entries (account, debit, credit, currency, description, reference_type, reference_id)
		VALUES ($1, $2, NULL, $3, $4, $5, $6)
	`

	_, err = tx.ExecContext(ctx, queryDrCash,
		"CASH",
		amount,
		inv.Currency,
		fmt.Sprintf("Payment received from %s via Robokassa", counterparty.Name),
		"payment",
		paymentID,
	)

	if err != nil {
		return fmt.Errorf("insert Dr CASH: %w", err)
	}

	// Cr AR_DSP_{id} -amount
	queryCrAR := `
		INSERT INTO ledger_entries (account, debit, credit, currency, description, reference_type, reference_id)
		VALUES ($1, NULL, $2, $3, $4, $5, $6)
	`

	_, err = tx.ExecContext(ctx, queryCrAR,
		arAccount,
		amount,
		inv.Currency,
		fmt.Sprintf("Payment applied to invoice %s", inv.PublicID),
		"payment",
		paymentID,
	)

	if err != nil {
		return fmt.Errorf("insert Cr AR: %w", err)
	}

	log.Printf("[Robokassa] Accounting entries created:")
	log.Printf("  Dr CASH +%.2f %s", amount, inv.Currency)
	log.Printf("  Cr %s -%.2f %s", arAccount, amount, inv.Currency)

	// 4. Коммит транзакции
	// Триггер автоматически обновит invoice.status и invoice.paid
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}

	return nil
}

// ============================================================
// ВСПОМОГАТЕЛЬНЫЕ ФУНКЦИИ
// ============================================================

// amountsEqual сравнивает суммы с допуском 0.01
func amountsEqual(a, b float64) bool {
	diff := a - b
	if diff < 0 {
		diff = -diff
	}
	return diff < 0.01
}

// ============================================================
// ТИПЫ ДАННЫХ
// ============================================================

// Invoice инвойс
type Invoice struct {
	ID             uuid.UUID
	PublicID       string
	CounterpartyID uuid.UUID
	Kind           string // RECEIVABLE, PAYABLE
	Status         string // OPEN, SENT, PAID, PARTIAL, CANCELLED
	Currency       string
	Total          float64
	Paid           float64
	Description    string
	SettlementID   *string
	DueDate        *time.Time
	CreatedAt      time.Time
}

// Counterparty контрагент
type Counterparty struct {
	ID    uuid.UUID
	Type  string // dsp, ssp
	Name  string
	Email string
}
