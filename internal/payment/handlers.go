package payment

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"

	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/billing"
)

// PaymentHandler обработчик HTTP запросов для платежей
type PaymentHandler struct {
	robokassa      *RobokassaClient
	billingTracker *billing.Tracker
}

// NewPaymentHandler создает новый обработчик платежей
func NewPaymentHandler(robokassa *RobokassaClient, billingTracker *billing.Tracker) *PaymentHandler {
	return &PaymentHandler{
		robokassa:      robokassa,
		billingTracker: billingTracker,
	}
}

// CreatePaymentRequest запрос на создание платежа
type CreatePaymentRequest struct {
	Amount       float64 `json:"amount"`        // Сумма платежа
	Currency     string  `json:"currency"`      // Валюта (RUB, USD, EUR)
	Description  string  `json:"description"`   // Описание платежа
	Email        string  `json:"email"`         // Email плательщика
	PartnerType  string  `json:"partner_type"`  // Тип партнера (ssp, dsp)
	PartnerName  string  `json:"partner_name"`  // Имя партнера
	SettlementID string  `json:"settlement_id"` // ID расчета с партнером
}

// CreatePaymentResponse ответ при создании платежа
type CreatePaymentResponse struct {
	Success    bool   `json:"success"`
	PaymentURL string `json:"payment_url"`
	InvoiceID  int64  `json:"invoice_id"`
	Message    string `json:"message,omitempty"`
}

// HandleCreatePayment создает новый платеж и возвращает URL для оплаты
// POST /payment/create
func (h *PaymentHandler) HandleCreatePayment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req CreatePaymentRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		log.Printf("[Payment] Failed to decode request: %v", err)
		h.sendJSON(w, http.StatusBadRequest, CreatePaymentResponse{
			Success: false,
			Message: "Invalid request body",
		})
		return
	}

	// Валидация
	if req.Amount <= 0 {
		h.sendJSON(w, http.StatusBadRequest, CreatePaymentResponse{
			Success: false,
			Message: "Amount must be positive",
		})
		return
	}

	if req.Currency == "" {
		req.Currency = "RUB" // По умолчанию рубли
	}

	if req.Description == "" {
		req.Description = fmt.Sprintf("Payment for %s (%s)", req.PartnerName, req.PartnerType)
	}

	// Создаем платеж
	invoiceID := h.robokassa.GenerateInvoiceID()
	payment := &Payment{
		ID:           fmt.Sprintf("PAY_%d", invoiceID),
		InvoiceID:    invoiceID,
		Amount:       req.Amount,
		Currency:     req.Currency,
		Description:  req.Description,
		Email:        req.Email,
		Status:       PaymentStatusPending,
		PartnerType:  req.PartnerType,
		PartnerName:  req.PartnerName,
		SettlementID: req.SettlementID,
		CreatedAt:    time.Now(),
	}

	// Генерируем URL оплаты
	paymentURL, err := h.robokassa.CreatePaymentURL(ctx, payment)
	if err != nil {
		log.Printf("[Payment] Failed to create payment URL: %v", err)
		h.sendJSON(w, http.StatusInternalServerError, CreatePaymentResponse{
			Success: false,
			Message: "Failed to create payment",
		})
		return
	}

	log.Printf("[Payment] Created payment: invoice=%d amount=%.2f %s partner=%s/%s",
		invoiceID, req.Amount, req.Currency, req.PartnerType, req.PartnerName)

	h.sendJSON(w, http.StatusOK, CreatePaymentResponse{
		Success:    true,
		PaymentURL: paymentURL,
		InvoiceID:  invoiceID,
		Message:    "Payment created successfully",
	})
}

// HandleRobokassaResult обрабатывает Result URL от Robokassa
// POST /payment/robokassa/result
func (h *PaymentHandler) HandleRobokassaResult(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	if r.Method != http.MethodPost && r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Парсим параметры из query или form
	if err := r.ParseForm(); err != nil {
		log.Printf("[Payment] Failed to parse form: %v", err)
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}

	// Конвертируем в map
	params := make(map[string]string)
	for key, values := range r.Form {
		if len(values) > 0 {
			params[key] = values[0]
		}
	}

	log.Printf("[Payment] Received Result URL callback: %v", params)

	// Валидируем callback
	payment, err := h.robokassa.ValidateCallback(params)
	if err != nil {
		log.Printf("[Payment] Invalid callback signature: %v", err)
		http.Error(w, "Invalid signature", http.StatusForbidden)
		return
	}

	// Обновляем статус платежа
	if err := h.robokassa.UpdatePaymentStatus(ctx, payment.InvoiceID, PaymentStatusSucceeded, params); err != nil {
		log.Printf("[Payment] Failed to update payment status: %v", err)
		http.Error(w, "Internal error", http.StatusInternalServerError)
		return
	}

	// Если платеж связан с расчетом партнера, обновляем статус расчета
	if payment.SettlementID != "" {
		if err := h.updateSettlementStatus(ctx, payment.SettlementID, "paid"); err != nil {
			log.Printf("[Payment] Failed to update settlement status: %v", err)
		}
	}

	log.Printf("[Payment] Payment succeeded: invoice=%d amount=%.2f", payment.InvoiceID, payment.Amount)

	// Robokassa требует ответ OK{InvoiceID}
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "OK%d", payment.InvoiceID)
}

// HandleRobokassaSuccess обрабатывает Success URL (возврат пользователя после успешной оплаты)
// GET /payment/robokassa/success
func (h *PaymentHandler) HandleRobokassaSuccess(w http.ResponseWriter, r *http.Request) {
	// Парсим параметры
	if err := r.ParseForm(); err != nil {
		log.Printf("[Payment] Failed to parse form: %v", err)
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}

	invoiceID := r.Form.Get("InvId")
	outSum := r.Form.Get("OutSum")

	log.Printf("[Payment] Success URL: invoice=%s amount=%s", invoiceID, outSum)

	// Возвращаем HTML страницу с успешным платежом
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, `
<!DOCTYPE html>
<html>
<head>
    <meta charset="utf-8">
    <title>Платеж успешен</title>
    <style>
        body { font-family: Arial, sans-serif; text-align: center; padding: 50px; }
        .success { color: #4CAF50; font-size: 24px; }
        .details { margin-top: 20px; color: #666; }
    </style>
</head>
<body>
    <h1 class="success">✓ Платеж успешно выполнен!</h1>
    <div class="details">
        <p>Номер заказа: <strong>%s</strong></p>
        <p>Сумма: <strong>%s RUB</strong></p>
        <p>Спасибо за оплату!</p>
    </div>
</body>
</html>
`, invoiceID, outSum)
}

// HandleRobokassaFail обрабатывает Fail URL (возврат пользователя после неудачной оплаты)
// GET /payment/robokassa/fail
func (h *PaymentHandler) HandleRobokassaFail(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		log.Printf("[Payment] Failed to parse form: %v", err)
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}

	invoiceID := r.Form.Get("InvId")
	outSum := r.Form.Get("OutSum")

	log.Printf("[Payment] Fail URL: invoice=%s amount=%s", invoiceID, outSum)

	// Обновляем статус платежа на failed
	if invoiceID != "" {
		invID, _ := strconv.ParseInt(invoiceID, 10, 64)
		if invID > 0 {
			ctx := r.Context()
			h.robokassa.UpdatePaymentStatus(ctx, invID, PaymentStatusFailed, make(map[string]string))
		}
	}

	// Возвращаем HTML страницу с ошибкой
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, `
<!DOCTYPE html>
<html>
<head>
    <meta charset="utf-8">
    <title>Ошибка платежа</title>
    <style>
        body { font-family: Arial, sans-serif; text-align: center; padding: 50px; }
        .error { color: #f44336; font-size: 24px; }
        .details { margin-top: 20px; color: #666; }
    </style>
</head>
<body>
    <h1 class="error">✗ Платеж не выполнен</h1>
    <div class="details">
        <p>Номер заказа: <strong>%s</strong></p>
        <p>Сумма: <strong>%s RUB</strong></p>
        <p>Попробуйте еще раз или свяжитесь с поддержкой.</p>
    </div>
</body>
</html>
`, invoiceID, outSum)
}

// HandleGetPayment возвращает информацию о платеже
// GET /payment/:invoice_id
func (h *PaymentHandler) HandleGetPayment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Извлекаем invoice_id из URL
	invoiceIDStr := r.URL.Query().Get("invoice_id")
	if invoiceIDStr == "" {
		h.sendJSON(w, http.StatusBadRequest, map[string]interface{}{
			"success": false,
			"message": "invoice_id is required",
		})
		return
	}

	invoiceID, err := strconv.ParseInt(invoiceIDStr, 10, 64)
	if err != nil {
		h.sendJSON(w, http.StatusBadRequest, map[string]interface{}{
			"success": false,
			"message": "Invalid invoice_id",
		})
		return
	}

	// Получаем платеж
	payment, err := h.robokassa.GetPayment(ctx, invoiceID)
	if err != nil {
		h.sendJSON(w, http.StatusNotFound, map[string]interface{}{
			"success": false,
			"message": "Payment not found",
		})
		return
	}

	h.sendJSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"payment": payment,
	})
}

// HandleGetDailyStats возвращает статистику платежей за день
// GET /payment/stats/daily?date=2024-01-15
func (h *PaymentHandler) HandleGetDailyStats(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	dateStr := r.URL.Query().Get("date")
	var date time.Time
	var err error

	if dateStr == "" {
		date = time.Now()
	} else {
		date, err = time.Parse("2006-01-02", dateStr)
		if err != nil {
			h.sendJSON(w, http.StatusBadRequest, map[string]interface{}{
				"success": false,
				"message": "Invalid date format, use YYYY-MM-DD",
			})
			return
		}
	}

	stats, err := h.robokassa.GetDailyStats(ctx, date)
	if err != nil {
		log.Printf("[Payment] Failed to get daily stats: %v", err)
		h.sendJSON(w, http.StatusInternalServerError, map[string]interface{}{
			"success": false,
			"message": "Failed to get statistics",
		})
		return
	}

	h.sendJSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"stats":   stats,
	})
}

// updateSettlementStatus обновляет статус расчета с партнером
func (h *PaymentHandler) updateSettlementStatus(ctx context.Context, settlementID, status string) error {
	// Этот метод интегрируется с billing.Tracker для обновления статуса расчетов
	// TODO: Добавить метод в billing.Tracker для обновления статуса settlement
	log.Printf("[Payment] Updating settlement status: id=%s status=%s", settlementID, status)
	return nil
}

// sendJSON отправляет JSON ответ
func (h *PaymentHandler) sendJSON(w http.ResponseWriter, statusCode int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	json.NewEncoder(w).Encode(data)
}
