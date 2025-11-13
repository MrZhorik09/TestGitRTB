-- Миграция: Добавление расширенных полей для DSP/SSP
-- Дата: 2025-10-17
-- Описание: Добавление полей для аутентификации, географии, финансов и лимитов

-- ============================================================
-- DSP Registry - Расширенная схема
-- ============================================================

-- Удаляем старую таблицу если есть (осторожно в production!)
-- DROP TABLE IF EXISTS rtb.dsp_registry;

CREATE TABLE IF NOT EXISTS rtb.dsp_registry (
    -- Основные поля
    id String,
    name String,
    endpoint String,
    timeout_ms UInt32,
    status String,  -- active, paused, disabled
    priority UInt32,
    qps UInt32,
    created_at DateTime DEFAULT now(),
    updated_at DateTime DEFAULT now(),
    tags Array(String),
    description String,

    -- Аутентификация
    api_key String DEFAULT '',
    auth_token String DEFAULT '',
    secret String DEFAULT '',
    auth_type String DEFAULT 'none',  -- none, bearer, basic, api_key, oauth2, custom

    -- География и таргетинг
    allowed_countries Array(String) DEFAULT [],
    blocked_countries Array(String) DEFAULT [],
    allowed_regions Array(String) DEFAULT [],
    device_types Array(String) DEFAULT ['desktop', 'mobile', 'tablet'],
    connection_types Array(String) DEFAULT ['wifi', 'cellular'],

    -- Финансовые параметры
    floor_price Float64 DEFAULT 0.01,
    revenue_share Float64 DEFAULT 0.70,
    currency String DEFAULT 'USD',
    payment_terms String DEFAULT 'net30',
    billing_type String DEFAULT 'cpm',  -- cpm, cpc, cpa

    -- Лимиты и ограничения
    daily_budget Float64 DEFAULT 0.0,  -- 0 = unlimited
    max_qps UInt32 DEFAULT 1000,
    max_concurrent UInt32 DEFAULT 100,

    -- Rate limit
    rate_limit_window_seconds UInt32 DEFAULT 60,
    rate_limit_max_requests UInt32 DEFAULT 50000,

    -- Retry configuration
    retry_max_retries UInt8 DEFAULT 3,
    retry_delay_ms UInt32 DEFAULT 100,
    retry_backoff_multiplier Float32 DEFAULT 2.0,

    -- Дополнительные настройки
    support_video Bool DEFAULT true,
    support_native Bool DEFAULT true,
    support_banner Bool DEFAULT true,
    min_bid Float64 DEFAULT 0.01,
    max_bid Float64 DEFAULT 100.0,
    use_compression Bool DEFAULT true,
    connection_pool_size UInt32 DEFAULT 50,

    -- Метаданные
    last_bid_time DateTime DEFAULT now(),
    total_requests UInt64 DEFAULT 0,
    total_wins UInt64 DEFAULT 0,
    total_revenue Float64 DEFAULT 0.0,
    win_rate Float32 DEFAULT 0.0,
    avg_response_time_ms UInt32 DEFAULT 0,
    error_count UInt64 DEFAULT 0,
    last_error String DEFAULT '',
    last_error_time DateTime DEFAULT toDateTime('1970-01-01 00:00:00')

) ENGINE = MergeTree()
ORDER BY (priority, id)
SETTINGS index_granularity = 8192;

-- ============================================================
-- SSP Registry - Расширенная схема
-- ============================================================

CREATE TABLE IF NOT EXISTS rtb.ssp_registry (
    -- Основные поля
    id String,
    name String,
    domain String,
    api_key String,
    revenue_share Float32,
    status String,  -- active, paused, disabled
    priority UInt32,
    qps UInt32,
    created_at DateTime DEFAULT now(),
    updated_at DateTime DEFAULT now(),
    tags Array(String),
    description String,
    contact_email String,
    contact_phone String,

    -- Аутентификация (дополнительно к api_key)
    auth_token String DEFAULT '',
    secret String DEFAULT '',
    auth_type String DEFAULT 'api_key',

    -- География и таргетинг
    allowed_countries Array(String) DEFAULT [],
    blocked_countries Array(String) DEFAULT [],
    allowed_regions Array(String) DEFAULT [],
    traffic_types Array(String) DEFAULT ['desktop', 'mobile', 'tablet'],

    -- Финансовые параметры
    floor_price Float64 DEFAULT 0.01,
    currency String DEFAULT 'USD',
    payment_terms String DEFAULT 'net30',
    billing_type String DEFAULT 'cpm',

    -- Лимиты
    daily_budget Float64 DEFAULT 0.0,
    max_qps UInt32 DEFAULT 1000,
    max_concurrent UInt32 DEFAULT 100,

    -- Качество трафика
    min_viewability Float32 DEFAULT 0.5,  -- 50%
    antifraud_level String DEFAULT 'medium',  -- low, medium, high, strict
    allow_popunders Bool DEFAULT false,
    allow_adult_content Bool DEFAULT false,

    -- Метаданные
    last_request_time DateTime DEFAULT now(),
    total_requests UInt64 DEFAULT 0,
    total_impressions UInt64 DEFAULT 0,
    total_revenue Float64 DEFAULT 0.0,
    fill_rate Float32 DEFAULT 0.0,
    avg_cpm Float32 DEFAULT 0.0,
    blocked_requests UInt64 DEFAULT 0,
    last_block_reason String DEFAULT '',
    last_block_time DateTime DEFAULT toDateTime('1970-01-01 00:00:00')

) ENGINE = MergeTree()
ORDER BY (priority, id)
SETTINGS index_granularity = 8192;

-- ============================================================
-- Индексы для быстрого поиска
-- ============================================================

-- Индексы для DSP
-- ALTER TABLE rtb.dsp_registry ADD INDEX idx_status (status) TYPE bloom_filter GRANULARITY 1;
-- ALTER TABLE rtb.dsp_registry ADD INDEX idx_countries (allowed_countries) TYPE bloom_filter GRANULARITY 1;
-- ALTER TABLE rtb.dsp_registry ADD INDEX idx_tags (tags) TYPE bloom_filter GRANULARITY 1;

-- Индексы для SSP
-- ALTER TABLE rtb.ssp_registry ADD INDEX idx_status (status) TYPE bloom_filter GRANULARITY 1;
-- ALTER TABLE rtb.ssp_registry ADD INDEX idx_countries (allowed_countries) TYPE bloom_filter GRANULARITY 1;
-- ALTER TABLE rtb.ssp_registry ADD INDEX idx_tags (tags) TYPE bloom_filter GRANULARITY 1;

-- ============================================================
-- Материализованное представление для статистики DSP
-- ============================================================

CREATE MATERIALIZED VIEW IF NOT EXISTS rtb.dsp_daily_stats
ENGINE = SummingMergeTree()
PARTITION BY toYYYYMM(date)
ORDER BY (date, dsp_id)
AS
SELECT
    toDate(auction_time) AS date,
    winner_dsp AS dsp_id,
    count() AS total_wins,
    sum(winner_price) AS total_revenue,
    avg(winner_price) AS avg_cpm,
    avg(response_time_ms) AS avg_response_time_ms,
    countIf(antifraud_blocked = 1) AS blocked_count
FROM rtb.auction_events
WHERE winner_dsp != ''
GROUP BY date, dsp_id;

-- ============================================================
-- Материализованное представление для статистики SSP
-- ============================================================

CREATE MATERIALIZED VIEW IF NOT EXISTS rtb.ssp_daily_stats
ENGINE = SummingMergeTree()
PARTITION BY toYYYYMM(date)
ORDER BY (date, ssp_id)
AS
SELECT
    toDate(auction_time) AS date,
    ssp_id,
    count() AS total_requests,
    countIf(winner_dsp != '') AS filled_requests,
    sum(winner_price) AS total_revenue,
    avg(winner_price) AS avg_cpm,
    countIf(antifraud_blocked = 1) AS blocked_count
FROM rtb.auction_events
GROUP BY date, ssp_id;

-- ============================================================
-- Примеры запросов для проверки
-- ============================================================

-- Получить активные DSP с высоким приоритетом
-- SELECT id, name, priority, qps, revenue_share, allowed_countries
-- FROM rtb.dsp_registry
-- WHERE status = 'active' AND priority >= 80
-- ORDER BY priority DESC;

-- Получить DSP для России с минимальной ценой
-- SELECT id, name, floor_price, currency, device_types
-- FROM rtb.dsp_registry
-- WHERE status = 'active'
--   AND has(allowed_countries, 'RU')
--   AND floor_price <= 0.05
-- ORDER BY priority DESC;

-- Статистика по DSP за последние 7 дней
-- SELECT
--     dsp_id,
--     sum(total_wins) AS wins,
--     sum(total_revenue) AS revenue,
--     avg(avg_cpm) AS cpm,
--     avg(avg_response_time_ms) AS response_time
-- FROM rtb.dsp_daily_stats
-- WHERE date >= today() - 7
-- GROUP BY dsp_id
-- ORDER BY revenue DESC;
