-- ============================================================
-- Migration 006: Таблица платежей для Robokassa
-- ============================================================

-- Создаём БД если её нет
CREATE DATABASE IF NOT EXISTS rtb;

-- Таблица платежей (payments)
CREATE TABLE IF NOT EXISTS rtb.payments (
    id String,                      -- Уникальный ID платежа (PAY_xxxxx)
    invoice_id Int64,                -- ID заказа в Robokassa
    merchant_login String,           -- Логин магазина
    amount Float64,                  -- Сумма платежа
    currency String,                 -- Валюта (RUB, USD, EUR)
    description String,              -- Описание платежа
    email String,                    -- Email плательщика
    status String,                   -- Статус платежа (pending, succeeded, failed, cancelled)
    payment_method String,           -- Способ оплаты
    partner_type String,             -- Тип партнера (ssp, dsp)
    partner_name String,             -- Имя партнера
    settlement_id String,            -- ID расчета с партнером (связь с billing_settlements)
    created_at DateTime,             -- Дата создания платежа
    processed_at Nullable(DateTime), -- Дата обработки платежа
    date Date,                       -- Дата для партиционирования
    robokassa_params String          -- Дополнительные параметры от Robokassa (JSON)
)
ENGINE = MergeTree()
PARTITION BY toYYYYMM(date)
ORDER BY (date, invoice_id, created_at)
TTL date + INTERVAL 1 YEAR;

-- Индексы для быстрого поиска
-- По invoice_id для получения информации о платеже
CREATE INDEX IF NOT EXISTS idx_payments_invoice ON rtb.payments (invoice_id) TYPE minmax GRANULARITY 1;

-- По partner для получения списка платежей партнера
CREATE INDEX IF NOT EXISTS idx_payments_partner ON rtb.payments (partner_type, partner_name) TYPE set(100) GRANULARITY 4;

-- По статусу для фильтрации
CREATE INDEX IF NOT EXISTS idx_payments_status ON rtb.payments (status) TYPE set(10) GRANULARITY 4;

-- По settlement_id для связи с расчетами
CREATE INDEX IF NOT EXISTS idx_payments_settlement ON rtb.payments (settlement_id) TYPE bloom_filter() GRANULARITY 1;

-- ============================================================
-- Примеры запросов
-- ============================================================

-- Статистика платежей за день
-- SELECT
--     date,
--     count() AS total_payments,
--     sum(CASE WHEN status = 'succeeded' THEN 1 ELSE 0 END) AS succeeded,
--     sum(CASE WHEN status = 'failed' THEN 1 ELSE 0 END) AS failed,
--     sum(CASE WHEN status = 'pending' THEN 1 ELSE 0 END) AS pending,
--     sum(CASE WHEN status = 'succeeded' THEN amount ELSE 0 END) AS total_amount
-- FROM rtb.payments
-- WHERE date = today()
-- GROUP BY date;

-- Платежи по партнеру
-- SELECT
--     partner_name,
--     partner_type,
--     count() AS total_payments,
--     sum(CASE WHEN status = 'succeeded' THEN amount ELSE 0 END) AS total_paid
-- FROM rtb.payments
-- WHERE date >= today() - 30
--   AND status = 'succeeded'
-- GROUP BY partner_name, partner_type
-- ORDER BY total_paid DESC;

-- Поиск платежа по invoice_id
-- SELECT * FROM rtb.payments WHERE invoice_id = 1234567890 LIMIT 1;

-- Платежи по расчету (settlement)
-- SELECT
--     settlement_id,
--     count() AS payments_count,
--     sum(CASE WHEN status = 'succeeded' THEN amount ELSE 0 END) AS total_paid,
--     sum(CASE WHEN status = 'pending' THEN amount ELSE 0 END) AS pending_amount
-- FROM rtb.payments
-- WHERE settlement_id != ''
-- GROUP BY settlement_id;

-- Конверсия платежей (успешные / общее количество)
-- SELECT
--     date,
--     count() AS total,
--     countIf(status = 'succeeded') AS succeeded,
--     round(succeeded / total * 100, 2) AS success_rate_pct
-- FROM rtb.payments
-- WHERE date >= today() - 7
-- GROUP BY date
-- ORDER BY date DESC;
