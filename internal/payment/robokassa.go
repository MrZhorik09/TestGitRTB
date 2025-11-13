package payment

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/redis/go-redis/v9"
)

// RobokassaClient клиент для работы с Robokassa
type RobokassaClient struct {
	merchantLogin string
	password1     string // для генерации ссылки на оплату
	password2     string // для проверки ResultURL
	testMode      bool
	baseURL       string
	rdb           *redis.Client
	ch            clickhouse.Conn
}

// PaymentStatus статусы платежа
type PaymentStatus string

const (
	PaymentStatusPending   PaymentStatus = "pending"
	PaymentStatusSucceeded PaymentStatus = "succeeded"
	PaymentStatusFailed    PaymentStatus = "failed"
	PaymentStatusCancelled PaymentStatus = "cancelled"
)

// Payment информация о платеже
type Payment struct {
	ID              string        `json:"id"`               // Уникальный ID платежа в нашей системе
	InvoiceID       int64         `json:"invoice_id"`       // ID заказа в Robokassa
	MerchantLogin   string        `json:"merchant_login"`   // Логин магазина
	Amount          float64       `json:"amount"`           // Сумма платежа
	Currency        string        `json:"currency"`         // Валюта (RUB, USD, EUR)
	Description     string        `json:"description"`      // Описание платежа
	Email           string        `json:"email"`            // Email плательщика
	Status          PaymentStatus `json:"status"`           // Статус платежа
	PaymentMethod   string        `json:"payment_method"`   // Способ оплаты
	PartnerType     string        `json:"partner_type"`     // Тип партнера (ssp, dsp)
	PartnerName     string        `json:"partner_name"`     // Имя партнера
	SettlementID    string        `json:"settlement_id"`    // ID расчета с партнером
	CreatedAt       time.Time     `json:"created_at"`       // Дата создания
	ProcessedAt     *time.Time    `json:"processed_at"`     // Дата обработки
	RobokassaParams map[string]string `json:"robokassa_params"` // Дополнительные параметры от Robokassa
}

// Receipt представляет чек для 54-ФЗ
type Receipt struct {
	Items []ReceiptItem `json:"items"`
}

// ReceiptItem представляет позицию в чеке
type ReceiptItem struct {
	Name          string  `json:"name"`           // Наименование товара/услуги
	Quantity      float64 `json:"quantity"`       // Количество
	Sum           float64 `json:"sum"`            // Сумма
	Tax           string  `json:"tax"`            // НДС (none, vat0, vat10, vat20)
	PaymentMethod string  `json:"payment_method"` // Способ расчета (full_payment)
	PaymentObject string  `json:"payment_object"` // Предмет расчета (service)
}

// NewRobokassaClient создает новый клиент Robokassa
func NewRobokassaClient(merchantLogin, password1, password2 string, testMode bool, rdb *redis.Client, ch clickhouse.Conn) *RobokassaClient {
	baseURL := "https://auth.robokassa.ru/Merchant/Index.aspx"
	if testMode {
		baseURL = "https://auth.robokassa.ru/Merchant/Index.aspx" // Robokassa использует тот же URL с флагом IsTest
	}

	return &RobokassaClient{
		merchantLogin: merchantLogin,
		password1:     password1,
		password2:     password2,
		testMode:      testMode,
		baseURL:       baseURL,
		rdb:           rdb,
		ch:            ch,
	}
}

// CreatePaymentURL создает URL для перенаправления на страницу оплаты Robokassa
func (rc *RobokassaClient) CreatePaymentURL(ctx context.Context, payment *Payment) (string, error) {
	// Генерируем подпись для платежа
	// Формат: MerchantLogin:OutSum:InvId:Password1
	signatureString := fmt.Sprintf("%s:%.2f:%d:%s",
		rc.merchantLogin,
		payment.Amount,
		payment.InvoiceID,
		rc.password1,
	)

	// Если есть дополнительные параметры (например, партнер), добавляем их
	if payment.PartnerName != "" {
		signatureString += fmt.Sprintf(":Shp_partner=%s", payment.PartnerName)
	}

	signature := rc.generateMD5(signatureString)

	// Создаем URL параметры
	params := url.Values{}
	params.Set("MerchantLogin", rc.merchantLogin)
	params.Set("OutSum", fmt.Sprintf("%.2f", payment.Amount))
	params.Set("InvId", strconv.FormatInt(payment.InvoiceID, 10))
	params.Set("Description", payment.Description)
	params.Set("SignatureValue", signature)
	params.Set("Culture", "ru") // язык интерфейса

	if payment.Email != "" {
		params.Set("Email", payment.Email)
	}

	if rc.testMode {
		params.Set("IsTest", "1")
	}

	// Добавляем кастомные параметры
	if payment.PartnerName != "" {
		params.Set("Shp_partner", payment.PartnerName)
	}
	if payment.PartnerType != "" {
		params.Set("Shp_type", payment.PartnerType)
	}
	if payment.SettlementID != "" {
		params.Set("Shp_settlement", payment.SettlementID)
	}

	// Добавляем чек для 54-ФЗ
	receipt := rc.buildReceipt(payment)
	if receipt != "" {
		params.Set("Receipt", receipt)
	}

	paymentURL := fmt.Sprintf("%s?%s", rc.baseURL, params.Encode())

	// Сохраняем платеж в БД
	if err := rc.savePayment(ctx, payment); err != nil {
		log.Printf("[Robokassa] Failed to save payment: %v", err)
		return "", err
	}

	log.Printf("[Robokassa] Created payment URL: invoice=%d amount=%.2f %s",
		payment.InvoiceID, payment.Amount, payment.Currency)

	return paymentURL, nil
}

// ValidateCallback проверяет callback от Robokassa (ResultURL)
func (rc *RobokassaClient) ValidateCallback(params map[string]string) (*Payment, error) {
	outSum := params["OutSum"]
	invId := params["InvId"]
	signatureValue := params["SignatureValue"]

	// Проверяем подпись
	// Формат: OutSum:InvId:Password2[:Shp_*]
	signatureString := fmt.Sprintf("%s:%s:%s", outSum, invId, rc.password2)

	// Добавляем кастомные параметры в алфавитном порядке
	var shpParams []string
	for key, value := range params {
		if strings.HasPrefix(key, "Shp_") || strings.HasPrefix(key, "shp_") {
			shpParams = append(shpParams, fmt.Sprintf("%s=%s", key, value))
		}
	}
	if len(shpParams) > 0 {
		signatureString += ":" + strings.Join(shpParams, ":")
	}

	expectedSignature := strings.ToUpper(rc.generateMD5(signatureString))
	actualSignature := strings.ToUpper(signatureValue)

	if expectedSignature != actualSignature {
		return nil, fmt.Errorf("invalid signature: expected=%s actual=%s", expectedSignature, actualSignature)
	}

	// Парсим параметры
	amount, err := strconv.ParseFloat(outSum, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid amount: %v", err)
	}

	invoiceID, err := strconv.ParseInt(invId, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid invoice ID: %v", err)
	}

	// Создаем объект платежа
	payment := &Payment{
		InvoiceID:       invoiceID,
		Amount:          amount,
		Currency:        "RUB", // Robokassa по умолчанию работает с рублями
		Status:          PaymentStatusSucceeded,
		PaymentMethod:   params["PaymentMethod"],
		PartnerName:     params["Shp_partner"],
		PartnerType:     params["Shp_type"],
		SettlementID:    params["Shp_settlement"],
		RobokassaParams: params,
	}

	log.Printf("[Robokassa] Validated callback: invoice=%d amount=%.2f status=succeeded",
		invoiceID, amount)

	return payment, nil
}

// UpdatePaymentStatus обновляет статус платежа в БД
func (rc *RobokassaClient) UpdatePaymentStatus(ctx context.Context, invoiceID int64, status PaymentStatus, params map[string]string) error {
	now := time.Now()

	// Обновляем в ClickHouse
	query := `
		ALTER TABLE rtb.payments
		UPDATE
			status = ?,
			processed_at = ?,
			payment_method = ?,
			robokassa_params = ?
		WHERE invoice_id = ?
	`

	paramsJSON := rc.mapToString(params)
	paymentMethod := params["PaymentMethod"]

	if err := rc.ch.Exec(ctx, query, string(status), now, paymentMethod, paramsJSON, invoiceID); err != nil {
		return fmt.Errorf("failed to update payment status in ClickHouse: %w", err)
	}

	// Обновляем счетчики в Redis
	dateKey := now.Format("2006-01-02")
	pipe := rc.rdb.Pipeline()

	globalKey := fmt.Sprintf("PAYMENTS:DAILY:%s", dateKey)
	pipe.HIncrBy(ctx, globalKey, "total", 1)
	pipe.HIncrBy(ctx, globalKey, string(status), 1)
	pipe.Expire(ctx, globalKey, 30*24*time.Hour)

	_, err := pipe.Exec(ctx)
	if err != nil {
		log.Printf("[Robokassa] Failed to update Redis counters: %v", err)
	}

	log.Printf("[Robokassa] Updated payment status: invoice=%d status=%s", invoiceID, status)

	return nil
}

// GetPayment получает информацию о платеже по invoice ID
func (rc *RobokassaClient) GetPayment(ctx context.Context, invoiceID int64) (*Payment, error) {
	query := `
		SELECT
			id, invoice_id, merchant_login, amount, currency, description,
			email, status, payment_method, partner_type, partner_name,
			settlement_id, created_at, processed_at, robokassa_params
		FROM rtb.payments
		WHERE invoice_id = ?
		LIMIT 1
	`

	row := rc.ch.QueryRow(ctx, query, invoiceID)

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
	payment.RobokassaParams = rc.stringToMap(paramsJSON)

	return payment, nil
}

// GetDailyStats возвращает статистику платежей за день
func (rc *RobokassaClient) GetDailyStats(ctx context.Context, date time.Time) (map[string]interface{}, error) {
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

	row := rc.ch.QueryRow(ctx, query, startOfDay, endOfDay)

	var total, succeeded, failed, pending int64
	var totalAmount float64

	if err := row.Scan(&total, &succeeded, &failed, &pending, &totalAmount); err != nil {
		return nil, fmt.Errorf("failed to get daily stats: %w", err)
	}

	stats := map[string]interface{}{
		"date":          date.Format("2006-01-02"),
		"total":         total,
		"succeeded":     succeeded,
		"failed":        failed,
		"pending":       pending,
		"total_amount":  totalAmount,
		"success_rate":  0.0,
	}

	if total > 0 {
		stats["success_rate"] = float64(succeeded) / float64(total) * 100
	}

	return stats, nil
}

// savePayment сохраняет платеж в ClickHouse
func (rc *RobokassaClient) savePayment(ctx context.Context, payment *Payment) error {
	if payment.CreatedAt.IsZero() {
		payment.CreatedAt = time.Now()
	}

	query := `
		INSERT INTO rtb.payments (
			id, invoice_id, merchant_login, amount, currency, description,
			email, status, payment_method, partner_type, partner_name,
			settlement_id, created_at, date
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`

	return rc.ch.Exec(ctx, query,
		payment.ID,
		payment.InvoiceID,
		rc.merchantLogin,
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
	)
}

// generateMD5 генерирует MD5 хэш строки
func (rc *RobokassaClient) generateMD5(text string) string {
	hash := md5.Sum([]byte(text))
	return hex.EncodeToString(hash[:])
}

// mapToString конвертирует map в строку для хранения
func (rc *RobokassaClient) mapToString(m map[string]string) string {
	var pairs []string
	for k, v := range m {
		pairs = append(pairs, fmt.Sprintf("%s=%s", k, v))
	}
	return strings.Join(pairs, "&")
}

// stringToMap конвертирует строку обратно в map
func (rc *RobokassaClient) stringToMap(s string) map[string]string {
	m := make(map[string]string)
	if s == "" {
		return m
	}
	pairs := strings.Split(s, "&")
	for _, pair := range pairs {
		kv := strings.SplitN(pair, "=", 2)
		if len(kv) == 2 {
			m[kv[0]] = kv[1]
		}
	}
	return m
}

// GenerateInvoiceID генерирует уникальный ID заказа
func (rc *RobokassaClient) GenerateInvoiceID() int64 {
	return time.Now().UnixNano() / 1000000 // Миллисекунды
}

// buildReceipt создает чек для 54-ФЗ
func (rc *RobokassaClient) buildReceipt(payment *Payment) string {
	receipt := Receipt{
		Items: []ReceiptItem{
			{
				Name:          payment.Description,
				Quantity:      1,
				Sum:           payment.Amount,
				Tax:           "vat20", // НДС 20% (можно настраивать)
				PaymentMethod: "full_payment",
				PaymentObject: "service",
			},
		},
	}

	receiptJSON, err := json.Marshal(receipt)
	if err != nil {
		log.Printf("[Robokassa] Failed to marshal receipt: %v", err)
		return ""
	}

	return string(receiptJSON)
}
