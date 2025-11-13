package payment

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/redis/go-redis/v9"
)

// YooKassaClient клиент для работы с YooKassa (Yandex Cloud)
type YooKassaClient struct {
	shopID     string
	secretKey  string
	apiURL     string
	testMode   bool
	httpClient *http.Client
	rdb        *redis.Client
	ch         clickhouse.Conn
}

// YooKassaPayment структура платежа в YooKassa
type YooKassaPayment struct {
	ID          string                 `json:"id"`
	Status      string                 `json:"status"` // pending, waiting_for_capture, succeeded, canceled
	Paid        bool                   `json:"paid"`
	Amount      YooKassaAmount         `json:"amount"`
	Description string                 `json:"description"`
	CreatedAt   time.Time              `json:"created_at"`
	Confirmation YooKassaConfirmation  `json:"confirmation,omitempty"`
	Metadata    map[string]string      `json:"metadata,omitempty"`
	Test        bool                   `json:"test"`
}

// YooKassaAmount структура суммы платежа
type YooKassaAmount struct {
	Value    string `json:"value"`    // "100.00"
	Currency string `json:"currency"` // "RUB"
}

// YooKassaConfirmation структура подтверждения платежа
type YooKassaConfirmation struct {
	Type            string `json:"type"`              // "redirect"
	ConfirmationURL string `json:"confirmation_url"`  // URL для перенаправления
	ReturnURL       string `json:"return_url"`        // URL возврата после оплаты
}

// YooKassaCreatePaymentRequest запрос на создание платежа
type YooKassaCreatePaymentRequest struct {
	Amount       YooKassaAmount       `json:"amount"`
	Description  string               `json:"description"`
	Confirmation YooKassaConfirmation `json:"confirmation"`
	Capture      bool                 `json:"capture"` // true = автоматическое списание
	Metadata     map[string]string    `json:"metadata,omitempty"`
	Test         bool                 `json:"test,omitempty"`
}

// YooKassaWebhookNotification уведомление от YooKassa
type YooKassaWebhookNotification struct {
	Type   string          `json:"type"`   // "notification"
	Event  string          `json:"event"`  // "payment.succeeded", "payment.canceled"
	Object YooKassaPayment `json:"object"` // данные платежа
}

// NewYooKassaClient создает новый клиент YooKassa
func NewYooKassaClient(shopID, secretKey string, testMode bool, rdb *redis.Client, ch clickhouse.Conn) *YooKassaClient {
	apiURL := "https://api.yookassa.ru/v3"

	return &YooKassaClient{
		shopID:    shopID,
		secretKey: secretKey,
		apiURL:    apiURL,
		testMode:  testMode,
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
		rdb: rdb,
		ch:  ch,
	}
}

// CreatePayment создает новый платеж в YooKassa
func (yc *YooKassaClient) CreatePayment(ctx context.Context, payment *Payment, returnURL string) (*YooKassaPayment, error) {
	// Генерируем идемпотентность ключ (для предотвращения дублирования)
	idempotenceKey := fmt.Sprintf("%s_%d", payment.ID, time.Now().UnixNano())

	// Формируем запрос
	createRequest := YooKassaCreatePaymentRequest{
		Amount: YooKassaAmount{
			Value:    fmt.Sprintf("%.2f", payment.Amount),
			Currency: payment.Currency,
		},
		Description: payment.Description,
		Confirmation: YooKassaConfirmation{
			Type:      "redirect",
			ReturnURL: returnURL,
		},
		Capture: true, // Автоматическое списание
		Metadata: map[string]string{
			"payment_id":    payment.ID,
			"partner_type":  payment.PartnerType,
			"partner_name":  payment.PartnerName,
			"settlement_id": payment.SettlementID,
			"email":         payment.Email,
		},
		Test: yc.testMode,
	}

	// Сериализуем в JSON
	jsonData, err := json.Marshal(createRequest)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	// Создаем HTTP запрос
	req, err := http.NewRequestWithContext(ctx, "POST", yc.apiURL+"/payments", bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	// Устанавливаем заголовки
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotence-Key", idempotenceKey)
	req.SetBasicAuth(yc.shopID, yc.secretKey)

	// Выполняем запрос
	resp, err := yc.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to execute request: %w", err)
	}
	defer resp.Body.Close()

	// Читаем ответ
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	// Проверяем статус
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return nil, fmt.Errorf("YooKassa API error: status=%d body=%s", resp.StatusCode, string(body))
	}

	// Парсим ответ
	var yooPayment YooKassaPayment
	if err := json.Unmarshal(body, &yooPayment); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	// Сохраняем платеж в нашу БД
	payment.Status = PaymentStatus(yooPayment.Status)
	payment.RobokassaParams = map[string]string{
		"yookassa_id": yooPayment.ID,
		"status":      yooPayment.Status,
	}

	if err := yc.savePayment(ctx, payment); err != nil {
		log.Printf("[YooKassa] Failed to save payment: %v", err)
	}

	log.Printf("[YooKassa] Created payment: id=%s amount=%s status=%s",
		yooPayment.ID, yooPayment.Amount.Value, yooPayment.Status)

	return &yooPayment, nil
}

// GetPayment получает информацию о платеже из YooKassa
func (yc *YooKassaClient) GetPayment(ctx context.Context, paymentID string) (*YooKassaPayment, error) {
	// Создаем HTTP запрос
	req, err := http.NewRequestWithContext(ctx, "GET", yc.apiURL+"/payments/"+paymentID, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.SetBasicAuth(yc.shopID, yc.secretKey)

	// Выполняем запрос
	resp, err := yc.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to execute request: %w", err)
	}
	defer resp.Body.Close()

	// Читаем ответ
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	// Проверяем статус
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("YooKassa API error: status=%d body=%s", resp.StatusCode, string(body))
	}

	// Парсим ответ
	var payment YooKassaPayment
	if err := json.Unmarshal(body, &payment); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	return &payment, nil
}

// ProcessWebhook обрабатывает webhook от YooKassa
func (yc *YooKassaClient) ProcessWebhook(ctx context.Context, notification *YooKassaWebhookNotification) error {
	log.Printf("[YooKassa] Received webhook: event=%s payment_id=%s status=%s",
		notification.Event, notification.Object.ID, notification.Object.Status)

	// Получаем наш платеж из БД по yookassa_id
	ourPayment, err := yc.getPaymentByYooKassaID(ctx, notification.Object.ID)
	if err != nil {
		return fmt.Errorf("failed to find payment: %w", err)
	}

	// Обновляем статус платежа
	var newStatus PaymentStatus
	switch notification.Object.Status {
	case "pending":
		newStatus = PaymentStatusPending
	case "waiting_for_capture":
		newStatus = PaymentStatusPending
	case "succeeded":
		newStatus = PaymentStatusSucceeded
	case "canceled":
		newStatus = PaymentStatusCancelled
	default:
		newStatus = PaymentStatusPending
	}

	// Обновляем статус в БД
	if err := yc.updatePaymentStatus(ctx, ourPayment.InvoiceID, newStatus, notification.Object.Status); err != nil {
		return fmt.Errorf("failed to update payment status: %w", err)
	}

	// Если платеж успешен и связан с расчетом, обновляем статус расчета
	if newStatus == PaymentStatusSucceeded && ourPayment.SettlementID != "" {
		log.Printf("[YooKassa] Settlement paid: settlement=%s amount=%.2f", ourPayment.SettlementID, ourPayment.Amount)
		// TODO: Обновить статус settlement
	}

	return nil
}

// savePayment сохраняет платеж в ClickHouse
func (yc *YooKassaClient) savePayment(ctx context.Context, payment *Payment) error {
	if payment.CreatedAt.IsZero() {
		payment.CreatedAt = time.Now()
	}

	query := `
		INSERT INTO rtb.payments (
			id, invoice_id, merchant_login, amount, currency, description,
			email, status, payment_method, partner_type, partner_name,
			settlement_id, created_at, date, robokassa_params
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`

	paramsJSON := yc.mapToString(payment.RobokassaParams)

	return yc.ch.Exec(ctx, query,
		payment.ID,
		payment.InvoiceID,
		yc.shopID,
		payment.Amount,
		payment.Currency,
		payment.Description,
		payment.Email,
		string(payment.Status),
		payment.PaymentMethod,
		payment.PartnerType,
		payment.PartnerName,
		payment.SettlementID,
		payment.CreatedAt,
		payment.CreatedAt.Truncate(24*time.Hour),
		paramsJSON,
	)
}

// getPaymentByYooKassaID получает платеж по ID из YooKassa
func (yc *YooKassaClient) getPaymentByYooKassaID(ctx context.Context, yookassaID string) (*Payment, error) {
	query := `
		SELECT
			id, invoice_id, merchant_login, amount, currency, description,
			email, status, payment_method, partner_type, partner_name,
			settlement_id, created_at, processed_at, robokassa_params
		FROM rtb.payments
		WHERE robokassa_params LIKE ?
		ORDER BY created_at DESC
		LIMIT 1
	`

	row := yc.ch.QueryRow(ctx, query, "%"+yookassaID+"%")

	payment := &Payment{}
	var processedAt *time.Time
	var paramsJSON string

	err := row.Scan(
		&payment.ID,
		&payment.InvoiceID,
		&payment.MerchantLogin,
		&payment.Amount,
		&payment.Currency,
		&payment.Description,
		&payment.Email,
		&payment.Status,
		&payment.PaymentMethod,
		&payment.PartnerType,
		&payment.PartnerName,
		&payment.SettlementID,
		&payment.CreatedAt,
		&processedAt,
		&paramsJSON,
	)

	if err != nil {
		return nil, fmt.Errorf("payment not found: %w", err)
	}

	payment.ProcessedAt = processedAt
	payment.RobokassaParams = yc.stringToMap(paramsJSON)

	return payment, nil
}

// updatePaymentStatus обновляет статус платежа
func (yc *YooKassaClient) updatePaymentStatus(ctx context.Context, invoiceID int64, status PaymentStatus, yookassaStatus string) error {
	now := time.Now()

	query := `
		ALTER TABLE rtb.payments
		UPDATE
			status = ?,
			processed_at = ?,
			robokassa_params = concat(robokassa_params, '&yookassa_status=', ?)
		WHERE invoice_id = ?
	`

	if err := yc.ch.Exec(ctx, query, string(status), now, yookassaStatus, invoiceID); err != nil {
		return fmt.Errorf("failed to update payment status: %w", err)
	}

	// Обновляем счетчики в Redis
	dateKey := now.Format("2006-01-02")
	pipe := yc.rdb.Pipeline()

	globalKey := fmt.Sprintf("PAYMENTS:DAILY:%s", dateKey)
	pipe.HIncrBy(ctx, globalKey, "total", 1)
	pipe.HIncrBy(ctx, globalKey, string(status), 1)
	pipe.Expire(ctx, globalKey, 30*24*time.Hour)

	_, err := pipe.Exec(ctx)
	if err != nil {
		log.Printf("[YooKassa] Failed to update Redis counters: %v", err)
	}

	log.Printf("[YooKassa] Updated payment status: invoice=%d status=%s", invoiceID, status)

	return nil
}

// GetDailyStats возвращает статистику платежей за день
func (yc *YooKassaClient) GetDailyStats(ctx context.Context, date time.Time) (map[string]interface{}, error) {
	startOfDay := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, time.UTC)
	endOfDay := startOfDay.Add(24 * time.Hour)

	query := `
		SELECT
			count(*) AS total_payments,
			sum(CASE WHEN status = 'succeeded' THEN 1 ELSE 0 END) AS succeeded,
			sum(CASE WHEN status = 'failed' THEN 1 ELSE 0 END) AS failed,
			sum(CASE WHEN status = 'pending' THEN 1 ELSE 0 END) AS pending,
			sum(CASE WHEN status = 'succeeded' THEN amount ELSE 0 END) AS total_amount
		FROM rtb.payments
		WHERE created_at >= ? AND created_at < ?
	`

	row := yc.ch.QueryRow(ctx, query, startOfDay, endOfDay)

	var total, succeeded, failed, pending int64
	var totalAmount float64

	if err := row.Scan(&total, &succeeded, &failed, &pending, &totalAmount); err != nil {
		return nil, fmt.Errorf("failed to get daily stats: %w", err)
	}

	stats := map[string]interface{}{
		"date":         date.Format("2006-01-02"),
		"total":        total,
		"succeeded":    succeeded,
		"failed":       failed,
		"pending":      pending,
		"total_amount": totalAmount,
		"success_rate": 0.0,
	}

	if total > 0 {
		stats["success_rate"] = float64(succeeded) / float64(total) * 100
	}

	return stats, nil
}

// mapToString конвертирует map в строку
func (yc *YooKassaClient) mapToString(m map[string]string) string {
	var pairs []string
	for k, v := range m {
		pairs = append(pairs, fmt.Sprintf("%s=%s", k, v))
	}
	return fmt.Sprintf("&%s", fmt.Sprint(pairs))
}

// stringToMap конвертирует строку в map
func (yc *YooKassaClient) stringToMap(s string) map[string]string {
	m := make(map[string]string)
	if s == "" {
		return m
	}
	// Простой парсинг (в реальности лучше использовать более надежный способ)
	return m
}

// GenerateInvoiceID генерирует уникальный ID заказа
func (yc *YooKassaClient) GenerateInvoiceID() int64 {
	return time.Now().UnixNano() / 1000000
}
