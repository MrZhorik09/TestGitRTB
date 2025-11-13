-- Таблица для финансовых транзакций
CREATE TABLE IF NOT EXISTS rtb.billing_transactions (
    id String,
    type String, -- 'revenue', 'cost', 'profit', 'win', 'payout'
    status String, -- 'pending', 'confirmed', 'failed', 'settled'
    timestamp DateTime,
    date Date,

    -- Участники
    ssp_name String,
    dsp_name String,

    -- Идентификаторы
    request_id String,
    imp_id String,
    bid_id String,

    -- Финансовые данные
    amount_usd Float64,
    currency String,
    amount_orig Float64, -- Сумма в оригинальной валюте

    -- Расчёты
    ssp_cost_usd Float64, -- Расход на SSP
    dsp_revenue_usd Float64, -- Доход от DSP
    margin_usd Float64, -- Маржа
    margin_percent Float64, -- Процент маржи

    -- Метаданные
    creative_id String,
    country String,
    device_ip String,

    -- Индексы
    INDEX idx_request_id request_id TYPE bloom_filter GRANULARITY 1,
    INDEX idx_imp_id imp_id TYPE bloom_filter GRANULARITY 1,
    INDEX idx_dsp dsp_name TYPE bloom_filter GRANULARITY 1,
    INDEX idx_ssp ssp_name TYPE bloom_filter GRANULARITY 1
) ENGINE = MergeTree()
PARTITION BY toYYYYMM(date)
ORDER BY (date, timestamp, type, dsp_name)
TTL date + INTERVAL 365 DAY
SETTINGS index_granularity = 8192;

-- Таблица для расчётов с партнёрами
CREATE TABLE IF NOT EXISTS rtb.billing_settlements (
    id String,
    type String, -- 'ssp' или 'dsp'
    partner String, -- Название партнёра
    start_date DateTime,
    end_date DateTime,
    created_at DateTime,

    -- Финансовые данные
    total_transactions UInt64,
    total_amount_usd Float64,
    currency String,
    status String, -- 'pending', 'paid', 'failed'

    -- Для SSP (расходы)
    total_cost_usd Float64,

    -- Для DSP (доходы)
    total_revenue_usd Float64,

    -- Метаданные
    notes String,
    paid_at DateTime,
    error_message String,

    -- Индексы
    INDEX idx_partner partner TYPE bloom_filter GRANULARITY 1,
    INDEX idx_type type TYPE bloom_filter GRANULARITY 1
) ENGINE = MergeTree()
ORDER BY (created_at, type, partner)
TTL created_at + INTERVAL 730 DAY
SETTINGS index_granularity = 8192;

-- Таблица для дневных финансовых отчётов (материализованное представление)
CREATE MATERIALIZED VIEW IF NOT EXISTS rtb.billing_daily_reports
ENGINE = SummingMergeTree()
PARTITION BY toYYYYMM(date)
ORDER BY (date, dsp_name, ssp_name)
POPULATE
AS SELECT
    date,
    dsp_name,
    ssp_name,

    -- Счётчики
    count() AS total_transactions,
    countIf(status = 'confirmed') AS confirmed_transactions,
    countIf(status = 'pending') AS pending_transactions,
    countIf(status = 'failed') AS failed_transactions,

    -- Финансовые показатели
    sumIf(amount_usd, type = 'revenue') AS total_revenue_usd,
    sumIf(amount_usd, type = 'cost') AS total_cost_usd,
    sumIf(amount_usd, type = 'profit') AS total_margin_usd,
    avgIf(margin_percent, type = 'profit') AS avg_margin_percent,

    -- Средние значения
    avg(amount_usd) AS avg_transaction_usd,

    -- Минимумы и максимумы
    minIf(amount_usd, type = 'profit') AS min_margin_usd,
    maxIf(amount_usd, type = 'profit') AS max_margin_usd
FROM rtb.billing_transactions
GROUP BY date, dsp_name, ssp_name;

-- Таблица для трекинга платёжных событий (win notices, impressions, clicks)
CREATE TABLE IF NOT EXISTS rtb.billing_events (
    event_time DateTime,
    event_date Date,
    event_type String, -- 'auction_win', 'win_notice', 'impression', 'click', 'conversion'

    -- Идентификаторы
    request_id String,
    imp_id String,
    bid_id String,

    -- Участники
    ssp_name String,
    dsp_name String,

    -- Финансовые данные
    amount_usd Float64,
    currency String,

    -- Метаданные
    device_ip String,
    country String,
    user_agent String,

    -- Статус
    confirmed Bool,
    error_message String,

    -- Индексы
    INDEX idx_request_id request_id TYPE bloom_filter GRANULARITY 1,
    INDEX idx_event_type event_type TYPE bloom_filter GRANULARITY 1
) ENGINE = MergeTree()
PARTITION BY toYYYYMM(event_date)
ORDER BY (event_date, event_time, event_type, dsp_name)
TTL event_date + INTERVAL 180 DAY
SETTINGS index_granularity = 8192;

-- Создаём индексы для быстрых запросов
-- Индекс для поиска по партнёрам и датам
CREATE INDEX IF NOT EXISTS idx_billing_partner_date
ON rtb.billing_transactions (dsp_name, ssp_name, date)
TYPE minmax GRANULARITY 4;

-- Индекс для поиска по статусу
CREATE INDEX IF NOT EXISTS idx_billing_status
ON rtb.billing_transactions (status)
TYPE set(100) GRANULARITY 4;

-- Комментарии к таблицам
ALTER TABLE rtb.billing_transactions
COMMENT 'Таблица для хранения всех финансовых транзакций между SSP, медиатором и DSP';

ALTER TABLE rtb.billing_settlements
COMMENT 'Таблица для хранения расчётов с партнёрами (SSP и DSP)';

ALTER TABLE rtb.billing_events
COMMENT 'Таблица для трекинга событий связанных с платежами (win notices, показы, клики)';
