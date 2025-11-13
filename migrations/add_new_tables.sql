-- Таблица для логов выигрышей (детализированная)
-- Хранит полную информацию о каждом выигрыше в аукционе
CREATE TABLE IF NOT EXISTS rtb.win_logs (
    win_time DateTime64(3) DEFAULT now64(),
    win_date Date DEFAULT toDate(win_time),
    request_id String,
    auction_id String,

    -- Победитель
    winner_dsp String,
    winner_bid_id String,
    winner_price Float64,
    currency String,

    -- Детали аукциона
    bid_floor Float64,
    second_price Float64,  -- цена второго места (для анализа)
    total_bidders Int8,

    -- Impression tracking
    imp_id String,
    creative_id String,

    -- Revenue tracking
    revenue_usd Float64,  -- конвертированная в USD
    cost_usd Float64,     -- стоимость для SSP
    margin_usd Float64,   -- маржа

    -- User & device info
    device_ip String,
    user_agent String,
    country String,
    os String,

    -- Site info
    ssp_id String,
    site_domain String,

    -- Performance
    auction_duration_ms Int32,

    -- Status
    impression_tracked Bool DEFAULT 0,
    click_tracked Bool DEFAULT 0,
    conversion_tracked Bool DEFAULT 0
) ENGINE = MergeTree()
PARTITION BY toYYYYMM(win_date)
ORDER BY (win_date, winner_dsp, win_time)
TTL win_date + INTERVAL 180 DAY  -- 6 месяцев для финансовых данных
SETTINGS index_granularity = 8192;

-- Улучшенная таблица истории ставок
-- Расширенная версия dsp_responses с дополнительными деталями
CREATE TABLE IF NOT EXISTS rtb.bid_history (
    bid_time DateTime64(3) DEFAULT now64(),
    bid_date Date DEFAULT toDate(bid_time),

    -- Request info
    request_id String,
    imp_id String,

    -- DSP info
    dsp_name String,
    dsp_endpoint String,

    -- Bid details
    bid_id String,
    bid_price Float64,
    currency String,
    creative_id String,

    -- Auction context
    bid_floor Float64,
    winning_price Float64,  -- цена победителя (0 если проиграл)

    -- Result
    won Bool DEFAULT 0,
    loss_reason Enum8(
        'lost_auction' = 1,
        'below_floor' = 2,
        'timeout' = 3,
        'error' = 4,
        'invalid_bid' = 5,
        'filtered' = 6,
        'no_bid' = 7
    ),

    -- Performance
    latency_ms Int32,
    response_size_bytes Int32,

    -- Error tracking
    error_code String,
    error_message String,

    -- Device & geo
    device_ip String,
    country String,
    os String,

    -- Site info
    site_domain String
) ENGINE = MergeTree()
PARTITION BY toYYYYMM(bid_date)
ORDER BY (bid_date, dsp_name, won, bid_time)
TTL bid_date + INTERVAL 90 DAY
SETTINGS index_granularity = 8192;

-- Таблица логов участников (SSP/DSP активность)
-- Отслеживает действия и статусы всех участников системы
CREATE TABLE IF NOT EXISTS rtb.participant_logs (
    log_time DateTime64(3) DEFAULT now64(),
    log_date Date DEFAULT toDate(log_time),

    -- Participant info
    participant_type Enum8('SSP' = 1, 'DSP' = 2, 'Exchange' = 3),
    participant_id String,
    participant_name String,

    -- Action
    action_type Enum8(
        'bid_request' = 1,
        'bid_response' = 2,
        'impression' = 3,
        'click' = 4,
        'conversion' = 5,
        'timeout' = 6,
        'error' = 7,
        'connect' = 8,
        'disconnect' = 9,
        'config_change' = 10
    ),

    -- Details
    request_id String,
    status_code Int16,
    response_time_ms Int32,

    -- Error tracking
    error_message String,
    error_count Int32 DEFAULT 1,

    -- Performance metrics
    qps Float64,  -- текущий QPS
    success_rate Float64,  -- процент успешных запросов
    avg_latency_ms Int32,

    -- Health status
    health_status Enum8('healthy' = 1, 'degraded' = 2, 'down' = 3),

    -- Additional context
    metadata String  -- JSON с дополнительными данными
) ENGINE = MergeTree()
PARTITION BY toYYYYMM(log_date)
ORDER BY (log_date, participant_type, participant_id, log_time)
TTL log_date + INTERVAL 30 DAY  -- короткий TTL для логов
SETTINGS index_granularity = 8192;

-- Материализованное представление для анализа выигрышей (почасовая агрегация)
CREATE MATERIALIZED VIEW IF NOT EXISTS rtb.win_stats_hourly
ENGINE = SummingMergeTree()
PARTITION BY toYYYYMM(hour)
ORDER BY (hour, winner_dsp, country)
POPULATE AS
SELECT
    toStartOfHour(win_time) AS hour,
    winner_dsp,
    country,
    count() AS total_wins,
    sum(winner_price) AS total_revenue,
    sum(revenue_usd) AS total_revenue_usd,
    sum(margin_usd) AS total_margin_usd,
    avg(winner_price) AS avg_price,
    avg(auction_duration_ms) AS avg_auction_time,
    countIf(impression_tracked = 1) AS impressions,
    countIf(click_tracked = 1) AS clicks,
    countIf(conversion_tracked = 1) AS conversions
FROM rtb.win_logs
GROUP BY hour, winner_dsp, country;

-- Материализованное представление для анализа причин проигрыша
CREATE MATERIALIZED VIEW IF NOT EXISTS rtb.loss_reasons_hourly
ENGINE = SummingMergeTree()
PARTITION BY toYYYYMM(hour)
ORDER BY (hour, dsp_name, loss_reason)
POPULATE AS
SELECT
    toStartOfHour(bid_time) AS hour,
    dsp_name,
    loss_reason,
    count() AS loss_count,
    avg(bid_price) AS avg_losing_price,
    avg(winning_price) AS avg_winning_price,
    avg(latency_ms) AS avg_latency
FROM rtb.bid_history
WHERE won = 0
GROUP BY hour, dsp_name, loss_reason;

-- Материализованное представление для мониторинга участников
CREATE MATERIALIZED VIEW IF NOT EXISTS rtb.participant_health_hourly
ENGINE = ReplacingMergeTree(last_update)
PARTITION BY toYYYYMM(hour)
ORDER BY (hour, participant_type, participant_id)
POPULATE AS
SELECT
    toStartOfHour(log_time) AS hour,
    participant_type,
    participant_id,
    participant_name,
    max(log_time) AS last_update,
    countIf(action_type IN ('error', 'timeout')) AS error_count,
    count() AS total_actions,
    avg(response_time_ms) AS avg_response_ms,
    argMax(health_status, log_time) AS latest_health_status,
    argMax(qps, log_time) AS latest_qps
FROM rtb.participant_logs
GROUP BY hour, participant_type, participant_id, participant_name;

-- Индексы для быстрого поиска
-- Индекс для поиска по imp_id в win_logs
ALTER TABLE rtb.win_logs ADD INDEX idx_imp_id imp_id TYPE bloom_filter GRANULARITY 1;

-- Индекс для поиска по request_id в bid_history
ALTER TABLE rtb.bid_history ADD INDEX idx_request_id request_id TYPE bloom_filter GRANULARITY 1;

-- Индекс для поиска по participant_id
ALTER TABLE rtb.participant_logs ADD INDEX idx_participant participant_id TYPE bloom_filter GRANULARITY 1;
