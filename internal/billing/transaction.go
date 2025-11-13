package billing

import (
	"time"
)

// TransactionType определяет тип транзакции
type TransactionType string

const (
	// Входящие транзакции (от DSP к нам)
	TransactionTypeRevenue TransactionType = "revenue" // Доход от DSP
	TransactionTypeWin     TransactionType = "win"     // Подтверждение показа

	// Исходящие транзакции (от нас к SSP)
	TransactionTypeCost    TransactionType = "cost"    // Расход на SSP
	TransactionTypePayout  TransactionType = "payout"  // Выплата SSP

	// Прибыль
	TransactionTypeProfit TransactionType = "profit" // Маржа (revenue - cost)
)

// TransactionStatus определяет статус транзакции
type TransactionStatus string

const (
	TransactionStatusPending   TransactionStatus = "pending"   // Ожидает подтверждения
	TransactionStatusConfirmed TransactionStatus = "confirmed" // Подтверждена
	TransactionStatusFailed    TransactionStatus = "failed"    // Не удалась
	TransactionStatusSettled   TransactionStatus = "settled"   // Рассчитана
)

// Transaction представляет финансовую транзакцию
type Transaction struct {
	ID        string            `json:"id"`
	Type      TransactionType   `json:"type"`
	Status    TransactionStatus `json:"status"`
	Timestamp time.Time         `json:"timestamp"`

	// Участники
	SSPName string `json:"ssp_name"` // SSP, от которого получили запрос
	DSPName string `json:"dsp_name"` // DSP, который выиграл аукцион

	// Идентификаторы запроса
	RequestID string `json:"request_id"` // ID запроса от SSP
	ImpID     string `json:"imp_id"`     // Impression ID
	BidID     string `json:"bid_id"`     // Bid ID от DSP

	// Финансовые данные
	AmountUSD float64 `json:"amount_usd"` // Сумма в USD
	Currency  string  `json:"currency"`   // Валюта
	AmountOrig float64 `json:"amount_orig"` // Сумма в оригинальной валюте

	// Расчёты для маржи
	SSPCostUSD   float64 `json:"ssp_cost_usd"`   // Сколько мы платим SSP
	DSPRevenueUSD float64 `json:"dsp_revenue_usd"` // Сколько получаем от DSP
	MarginUSD     float64 `json:"margin_usd"`     // Маржа (revenue - cost)
	MarginPercent float64 `json:"margin_percent"` // Маржа в процентах

	// Метаданные
	CreativeID string            `json:"creative_id"`
	Country    string            `json:"country"`
	DeviceIP   string            `json:"device_ip"`
	Metadata   map[string]string `json:"metadata"`

	// Дополнительные поля
	SettlementID string    `json:"settlement_id,omitempty"` // ID расчёта
	SettledAt    time.Time `json:"settled_at,omitempty"`    // Время расчёта
	ErrorMessage string    `json:"error_message,omitempty"` // Сообщение об ошибке
}

// AuctionFinancials содержит финансовые данные аукциона
type AuctionFinancials struct {
	RequestID  string
	ImpID      string
	Timestamp  time.Time

	// SSP данные
	SSPName      string
	SSPFloorUSD  float64 // Минимальная цена от SSP (наш расход)
	SSPCurrency  string

	// DSP данные (победитель)
	DSPName      string
	DSPBidUSD    float64 // Цена ставки DSP (наш доход)
	DSPCurrency  string
	BidID        string
	CreativeID   string

	// Расчёты
	RevenueUSD    float64 // Доход от DSP
	CostUSD       float64 // Расход на SSP
	MarginUSD     float64 // Маржа
	MarginPercent float64 // Процент маржи

	// Дополнительно
	Country    string
	DeviceIP   string
	WinConfirmed bool // Подтверждён ли win-notice
}

// Settlement представляет расчёт с партнёром (SSP или DSP)
type Settlement struct {
	ID        string    `json:"id"`
	Type      string    `json:"type"`      // "ssp" или "dsp"
	Partner   string    `json:"partner"`   // Название партнёра
	StartDate time.Time `json:"start_date"`
	EndDate   time.Time `json:"end_date"`
	CreatedAt time.Time `json:"created_at"`

	// Финансовые данные
	TotalTransactions int64   `json:"total_transactions"`
	TotalAmountUSD    float64 `json:"total_amount_usd"`
	Currency          string  `json:"currency"`
	Status            string  `json:"status"` // "pending", "paid", "failed"

	// Для SSP (мы должны заплатить)
	TotalCostUSD float64 `json:"total_cost_usd,omitempty"`

	// Для DSP (мы должны получить)
	TotalRevenueUSD float64 `json:"total_revenue_usd,omitempty"`

	// Дополнительно
	Notes        string    `json:"notes,omitempty"`
	PaidAt       time.Time `json:"paid_at,omitempty"`
	ErrorMessage string    `json:"error_message,omitempty"`
}

// DailyReport представляет дневной финансовый отчёт
type DailyReport struct {
	Date       time.Time `json:"date"`

	// Общие показатели
	TotalImpressions int64   `json:"total_impressions"`
	TotalClicks      int64   `json:"total_clicks"`
	TotalAuctions    int64   `json:"total_auctions"`

	// Финансовые показатели
	TotalRevenueUSD  float64 `json:"total_revenue_usd"`  // От DSP
	TotalCostUSD     float64 `json:"total_cost_usd"`     // На SSP
	TotalMarginUSD   float64 `json:"total_margin_usd"`   // Прибыль
	AvgMarginPercent float64 `json:"avg_margin_percent"` // Средняя маржа

	// По партнёрам
	TopDSPs []PartnerStats `json:"top_dsps"`
	TopSSPs []PartnerStats `json:"top_ssps"`
}

// PartnerStats содержит статистику по партнёру
type PartnerStats struct {
	Name           string  `json:"name"`
	Transactions   int64   `json:"transactions"`
	AmountUSD      float64 `json:"amount_usd"`
	MarginUSD      float64 `json:"margin_usd,omitempty"`
	AvgMarginPercent float64 `json:"avg_margin_percent,omitempty"`
}
