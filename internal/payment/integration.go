package payment

import (
	"context"
	"fmt"
	"log"
	"time"

	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/billing"
)

// BillingIntegration интеграция платежного модуля с системой биллинга
type BillingIntegration struct {
	robokassa      *RobokassaClient
	billingTracker *billing.Tracker
}

// NewBillingIntegration создает новую интеграцию
func NewBillingIntegration(robokassa *RobokassaClient, billingTracker *billing.Tracker) *BillingIntegration {
	return &BillingIntegration{
		robokassa:      robokassa,
		billingTracker: billingTracker,
	}
}

// CreatePaymentForSettlement создает платеж для расчета с партнером
func (bi *BillingIntegration) CreatePaymentForSettlement(ctx context.Context, partnerType, partnerName string, startDate, endDate time.Time, email string) (*Payment, string, error) {
	// Получаем расчет с партнером из системы биллинга
	settlement, err := bi.billingTracker.GetPartnerSettlement(ctx, partnerType, partnerName, startDate, endDate)
	if err != nil {
		return nil, "", fmt.Errorf("failed to get settlement: %w", err)
	}

	// Проверяем, что есть что платить
	if settlement.TotalAmountUSD <= 0 {
		return nil, "", fmt.Errorf("no amount to pay for settlement")
	}

	// Создаем описание платежа
	description := fmt.Sprintf("Расчет с %s %s за период %s - %s",
		partnerType, partnerName,
		startDate.Format("2006-01-02"),
		endDate.Format("2006-01-02"),
	)

	// Создаем платеж
	invoiceID := bi.robokassa.GenerateInvoiceID()
	payment := &Payment{
		ID:           fmt.Sprintf("PAY_%d", invoiceID),
		InvoiceID:    invoiceID,
		Amount:       settlement.TotalAmountUSD,
		Currency:     "RUB", // Robokassa работает с рублями
		Description:  description,
		Email:        email,
		Status:       PaymentStatusPending,
		PartnerType:  partnerType,
		PartnerName:  partnerName,
		SettlementID: settlement.ID,
		CreatedAt:    time.Now(),
	}

	// Генерируем URL оплаты
	paymentURL, err := bi.robokassa.CreatePaymentURL(ctx, payment)
	if err != nil {
		return nil, "", fmt.Errorf("failed to create payment URL: %w", err)
	}

	log.Printf("[BillingIntegration] Created payment for settlement: settlement=%s amount=%.2f partner=%s/%s",
		settlement.ID, settlement.TotalAmountUSD, partnerType, partnerName)

	return payment, paymentURL, nil
}

// ProcessSuccessfulPayment обрабатывает успешный платеж и обновляет статус расчета
func (bi *BillingIntegration) ProcessSuccessfulPayment(ctx context.Context, payment *Payment) error {
	// Обновляем статус платежа в Robokassa
	if err := bi.robokassa.UpdatePaymentStatus(ctx, payment.InvoiceID, PaymentStatusSucceeded, payment.RobokassaParams); err != nil {
		return fmt.Errorf("failed to update payment status: %w", err)
	}

	// Если платеж связан с расчетом, обновляем статус расчета
	if payment.SettlementID != "" {
		// TODO: Добавить метод в billing.Tracker для обновления статуса settlement
		// bi.billingTracker.UpdateSettlementStatus(ctx, payment.SettlementID, "paid")
		log.Printf("[BillingIntegration] Settlement paid: settlement=%s amount=%.2f", payment.SettlementID, payment.Amount)
	}

	return nil
}

// GetUnpaidSettlements возвращает список неоплаченных расчетов с партнерами
func (bi *BillingIntegration) GetUnpaidSettlements(ctx context.Context, partnerType string) ([]*billing.Settlement, error) {
	// TODO: Добавить метод в billing.Tracker для получения списка неоплаченных расчетов
	// return bi.billingTracker.GetUnpaidSettlements(ctx, partnerType)
	log.Printf("[BillingIntegration] Getting unpaid settlements for partner_type=%s", partnerType)
	return nil, nil
}

// AutoPaySettlements автоматически создает платежи для всех неоплаченных расчетов
func (bi *BillingIntegration) AutoPaySettlements(ctx context.Context) error {
	// Получаем неоплаченные расчеты для DSP
	dspSettlements, err := bi.GetUnpaidSettlements(ctx, "dsp")
	if err != nil {
		return fmt.Errorf("failed to get unpaid DSP settlements: %w", err)
	}

	// Создаем платежи для каждого расчета
	for _, settlement := range dspSettlements {
		payment, paymentURL, err := bi.CreatePaymentForSettlement(
			ctx,
			settlement.Type,
			settlement.Partner,
			settlement.StartDate,
			settlement.EndDate,
			"", // Email можно получить из базы партнеров
		)
		if err != nil {
			log.Printf("[BillingIntegration] Failed to create payment for settlement %s: %v", settlement.ID, err)
			continue
		}

		log.Printf("[BillingIntegration] Auto-created payment: invoice=%d url=%s", payment.InvoiceID, paymentURL)
	}

	// Аналогично для SSP
	sspSettlements, err := bi.GetUnpaidSettlements(ctx, "ssp")
	if err != nil {
		return fmt.Errorf("failed to get unpaid SSP settlements: %w", err)
	}

	for _, settlement := range sspSettlements {
		payment, paymentURL, err := bi.CreatePaymentForSettlement(
			ctx,
			settlement.Type,
			settlement.Partner,
			settlement.StartDate,
			settlement.EndDate,
			"",
		)
		if err != nil {
			log.Printf("[BillingIntegration] Failed to create payment for settlement %s: %v", settlement.ID, err)
			continue
		}

		log.Printf("[BillingIntegration] Auto-created payment: invoice=%d url=%s", payment.InvoiceID, paymentURL)
	}

	return nil
}

// GetPaymentStatsByPartner возвращает статистику платежей по партнеру
func (bi *BillingIntegration) GetPaymentStatsByPartner(ctx context.Context, partnerType, partnerName string, startDate, endDate time.Time) (map[string]interface{}, error) {
	// Здесь можно добавить запросы к ClickHouse для получения статистики
	// Например:
	// - Общее количество платежей
	// - Сумма успешных платежей
	// - Количество неудачных платежей
	// - Средняя сумма платежа

	log.Printf("[BillingIntegration] Getting payment stats: partner=%s/%s period=%s to %s",
		partnerType, partnerName,
		startDate.Format("2006-01-02"),
		endDate.Format("2006-01-02"),
	)

	stats := map[string]interface{}{
		"partner_type": partnerType,
		"partner_name": partnerName,
		"start_date":   startDate.Format("2006-01-02"),
		"end_date":     endDate.Format("2006-01-02"),
		// TODO: Добавить реальные данные из БД
		"total_payments":      0,
		"succeeded_payments":  0,
		"failed_payments":     0,
		"total_amount":        0.0,
	}

	return stats, nil
}
