package payment

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
)

// PaymentServiceV2 сервис платежей (новая версия)
type PaymentServiceV2 struct {
	robo *RobokassaService
	db   *sql.DB
}

// NewPaymentServiceV2 создает новый сервис
func NewPaymentServiceV2(robo *RobokassaService, db *sql.DB) *PaymentServiceV2 {
	return &PaymentServiceV2{
		robo: robo,
		db:   db,
	}
}

// ============================================================
// POST /api/payments/robokassa/init
// Генерация платежной ссылки для инвойса
// ============================================================

// InitRequest запрос на создание платежной ссылки
type InitRequest struct {
	InvoiceID string `json:"invoice_id"` // public_id инвойса, например "INV-2025-01-15-001"
}

// InitResponse ответ с платежной ссылкой
type InitResponse struct {
	Success    bool   `json:"success"`
	PaymentURL string `json:"payment_url,omitempty"`
	InvoiceID  string `json:"invoice_id,omitempty"`
	Message    string `json:"message,omitempty"`
}

// HandleRobokassaInit обрабатывает POST /api/payments/robokassa/init
func (ps *PaymentServiceV2) HandleRobokassaInit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req InitRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		ps.sendJSON(w, 400, InitResponse{Success: false, Message: "Invalid request body"})
		return
	}

	if req.InvoiceID == "" {
		ps.sendJSON(w, 400, InitResponse{Success: false, Message: "invoice_id is required"})
		return
	}

	// Загрузка инвойса
	inv, err := ps.robo.loadInvoiceByPublicID(ctx, req.InvoiceID)
	if err != nil {
		log.Printf("[Payment] Invoice not found: %s, error: %v", req.InvoiceID, err)
		ps.sendJSON(w, 404, InitResponse{Success: false, Message: "Invoice not found"})
		return
	}

	// Проверка, что это RECEIVABLE (от DSP)
	if inv.Kind != "RECEIVABLE" {
		ps.sendJSON(w, 400, InitResponse{Success: false, Message: "Only RECEIVABLE invoices can be paid via Robokassa"})
		return
	}

	// Проверка статуса
	if inv.Status != "OPEN" && inv.Status != "SENT" && inv.Status != "PARTIAL" {
		ps.sendJSON(w, 400, InitResponse{Success: false, Message: fmt.Sprintf("Invoice status is %s, cannot create payment link", inv.Status)})
		return
	}

	// Обновление статуса на SENT (если был OPEN)
	if inv.Status == "OPEN" {
		if err := ps.updateInvoiceStatus(ctx, inv.ID, "SENT"); err != nil {
			log.Printf("[Payment] Failed to update invoice status: %v", err)
			// Не критично, продолжаем
		}
	}

	// Генерация платежной ссылки
	paymentURL, err := ps.robo.RobokassaInitURL(ctx, inv)
	if err != nil {
		log.Printf("[Payment] Failed to generate payment URL: %v", err)
		ps.sendJSON(w, 500, InitResponse{Success: false, Message: "Failed to generate payment URL"})
		return
	}

	log.Printf("[Payment] Payment URL generated: invoice=%s url=%s", inv.PublicID, paymentURL)

	ps.sendJSON(w, 200, InitResponse{
		Success:    true,
		PaymentURL: paymentURL,
		InvoiceID:  inv.PublicID,
		Message:    "Payment URL generated successfully",
	})
}

// ============================================================
// POST /api/payments/robokassa/result
// Обработка ResultURL от Robokassa
// ============================================================

// HandleRobokassaResult обрабатывает POST /api/payments/robokassa/result
// Это вебхук от Robokassa (server-to-server)
func (ps *PaymentServiceV2) HandleRobokassaResult(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	if r.Method != http.MethodPost && r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Парсинг параметров (могут прийти как POST form или GET query)
	if err := r.ParseForm(); err != nil {
		log.Printf("[Payment] Failed to parse form: %v", err)
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}

	// Извлечение параметров
	outSum := r.Form.Get("OutSum")
	invID := r.Form.Get("InvId")
	signatureValue := r.Form.Get("SignatureValue")
	paymentMethod := r.Form.Get("PaymentMethod")

	log.Printf("[Payment] Received ResultURL callback: InvId=%s OutSum=%s", invID, outSum)

	if outSum == "" || invID == "" || signatureValue == "" {
		log.Printf("[Payment] Missing required parameters")
		http.Error(w, "Missing required parameters", http.StatusBadRequest)
		return
	}

	// Конвертируем в map для логирования
	rawParams := make(map[string]string)
	for key, values := range r.Form {
		if len(values) > 0 {
			rawParams[key] = values[0]
		}
	}

	// Создаем структуру параметров
	params := &RobokassaResultParams{
		OutSum:         outSum,
		InvId:          invID,
		SignatureValue: signatureValue,
		PaymentMethod:  paymentMethod,
		RawParams:      rawParams,
	}

	// Валидация и обработка платежа
	if err := ps.robo.ValidateAndProcessResult(ctx, params); err != nil {
		log.Printf("[Payment] Failed to process payment: %v", err)

		// Проверяем тип ошибки
		if strings.Contains(err.Error(), "invalid signature") {
			http.Error(w, "Invalid signature", http.StatusForbidden)
		} else if strings.Contains(err.Error(), "already processed") {
			// Идемпотентность - возвращаем OK
			io.WriteString(w, "OK"+invID)
		} else {
			http.Error(w, "Internal error", http.StatusInternalServerError)
		}
		return
	}

	// ВАЖНО: Robokassa требует ответ вида "OK{InvId}"
	responseText := "OK" + invID
	log.Printf("[Payment] Payment processed successfully, responding: %s", responseText)

	w.WriteHeader(http.StatusOK)
	io.WriteString(w, responseText)
}

// ============================================================
// GET /pay/success
// Success страница (пользовательский редирект)
// ============================================================

// HandleRobokassaSuccess обрабатывает GET /pay/success
func (ps *PaymentServiceV2) HandleRobokassaSuccess(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}

	invID := r.Form.Get("InvId")
	outSum := r.Form.Get("OutSum")

	log.Printf("[Payment] Success redirect: InvId=%s OutSum=%s", invID, outSum)

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)

	html := fmt.Sprintf(`
<!DOCTYPE html>
<html>
<head>
    <meta charset="utf-8">
    <title>Оплата успешна</title>
    <style>
        body {
            font-family: Arial, sans-serif;
            max-width: 600px;
            margin: 50px auto;
            padding: 20px;
            text-align: center;
            background: #f5f5f5;
        }
        .container {
            background: white;
            padding: 40px;
            border-radius: 8px;
            box-shadow: 0 2px 10px rgba(0,0,0,0.1);
        }
        .success-icon {
            color: #4CAF50;
            font-size: 64px;
            margin-bottom: 20px;
        }
        h1 {
            color: #333;
            margin-bottom: 10px;
        }
        .details {
            color: #666;
            margin-top: 20px;
            line-height: 1.6;
        }
        .invoice-id {
            font-family: monospace;
            background: #f0f0f0;
            padding: 5px 10px;
            border-radius: 4px;
            display: inline-block;
            margin: 5px 0;
        }
    </style>
</head>
<body>
    <div class="container">
        <div class="success-icon">✓</div>
        <h1>Платеж успешно выполнен!</h1>
        <div class="details">
            <p>Номер заказа: <span class="invoice-id">%s</span></p>
            <p>Сумма: <strong>%s RUB</strong></p>
            <p>Спасибо за оплату! Платеж обработан и зачислен на ваш счет.</p>
        </div>
    </div>
</body>
</html>
`, invID, outSum)

	io.WriteString(w, html)
}

// ============================================================
// GET /pay/fail
// Fail страница (пользовательский редирект)
// ============================================================

// HandleRobokassaFail обрабатывает GET /pay/fail
func (ps *PaymentServiceV2) HandleRobokassaFail(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}

	invID := r.Form.Get("InvId")
	outSum := r.Form.Get("OutSum")

	log.Printf("[Payment] Fail redirect: InvId=%s OutSum=%s", invID, outSum)

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)

	html := fmt.Sprintf(`
<!DOCTYPE html>
<html>
<head>
    <meta charset="utf-8">
    <title>Ошибка оплаты</title>
    <style>
        body {
            font-family: Arial, sans-serif;
            max-width: 600px;
            margin: 50px auto;
            padding: 20px;
            text-align: center;
            background: #f5f5f5;
        }
        .container {
            background: white;
            padding: 40px;
            border-radius: 8px;
            box-shadow: 0 2px 10px rgba(0,0,0,0.1);
        }
        .fail-icon {
            color: #f44336;
            font-size: 64px;
            margin-bottom: 20px;
        }
        h1 {
            color: #333;
            margin-bottom: 10px;
        }
        .details {
            color: #666;
            margin-top: 20px;
            line-height: 1.6;
        }
        .invoice-id {
            font-family: monospace;
            background: #f0f0f0;
            padding: 5px 10px;
            border-radius: 4px;
            display: inline-block;
            margin: 5px 0;
        }
        .retry-button {
            background: #2196F3;
            color: white;
            padding: 12px 30px;
            border-radius: 4px;
            text-decoration: none;
            display: inline-block;
            margin-top: 20px;
        }
    </style>
</head>
<body>
    <div class="container">
        <div class="fail-icon">✗</div>
        <h1>Платеж не выполнен</h1>
        <div class="details">
            <p>Номер заказа: <span class="invoice-id">%s</span></p>
            <p>Сумма: <strong>%s RUB</strong></p>
            <p>К сожалению, оплата не прошла. Пожалуйста, попробуйте еще раз или свяжитесь с поддержкой.</p>
        </div>
    </div>
</body>
</html>
`, invID, outSum)

	io.WriteString(w, html)
}

// ============================================================
// ВСПОМОГАТЕЛЬНЫЕ МЕТОДЫ
// ============================================================

// updateInvoiceStatus обновляет статус инвойса
func (ps *PaymentServiceV2) updateInvoiceStatus(ctx context.Context, id uuid.UUID, status string) error {
	query := `UPDATE invoices SET status = $1, updated_at = $2 WHERE id = $3`
	_, err := ps.db.ExecContext(ctx, query, status, time.Now().UTC(), id)
	return err
}

// sendJSON отправляет JSON ответ
func (ps *PaymentServiceV2) sendJSON(w http.ResponseWriter, statusCode int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	json.NewEncoder(w).Encode(data)
}
