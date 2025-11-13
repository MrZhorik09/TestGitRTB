-- Таблица для пользовательских событий (до 5000 RPS)
CREATE TABLE IF NOT EXISTS rtb.user_events (
    event_time DateTime64(3) DEFAULT now64(),
    event_date Date DEFAULT toDate(event_time),
    user_id String,
    event_type Enum8('view' = 1, 'click' = 2, 'conversion' = 3, 'sync' = 4),
    ip String,
    user_agent String,
    country String,
    os String,
    dsp_name String,
    imp_id String,
    creative_id String,
    request_id String
) ENGINE = MergeTree()
PARTITION BY toYYYYMM(event_date)
ORDER BY (event_date, event_type, user_id, event_time)
TTL event_date + INTERVAL 90 DAY
SETTINGS index_granularity = 8192;

-- Таблица для торговых событий (до 500 RPS)
CREATE TABLE IF NOT EXISTS rtb.auction_events (
    auction_time DateTime64(3) DEFAULT now64(),
    auction_date Date DEFAULT toDate(auction_time),
    request_id String,
    ssp_id String,
    site_domain String,
    device_ip String,
    country String,
    os String,
    bid_floor Float64,
    banner_width Int32,
    banner_height Int32,
    winner_dsp String,
    winner_price Float64,
    currency String,
    dsp_count Int8,
    response_time_ms Int32,
    antifraud_blocked Bool DEFAULT 0,
    antifraud_reason String
) ENGINE = MergeTree()
PARTITION BY toYYYYMM(auction_date)
ORDER BY (auction_date, winner_dsp, auction_time)
TTL auction_date + INTERVAL 90 DAY
SETTINGS index_granularity = 8192;

-- Таблица для ответов DSP (детализация по каждому DSP)
CREATE TABLE IF NOT EXISTS rtb.dsp_responses (
    response_time DateTime64(3) DEFAULT now64(),
    response_date Date DEFAULT toDate(response_time),
    request_id String,
    dsp_name String,
    dsp_endpoint String,
    price Float64,
    currency String,
    creative_id String,
    bid_id String,
    latency_ms Int32,
    error String,
    won Bool DEFAULT 0
) ENGINE = MergeTree()
PARTITION BY toYYYYMM(response_date)
ORDER BY (response_date, dsp_name, response_time)
TTL response_date + INTERVAL 90 DAY
SETTINGS index_granularity = 8192;

-- Агрегированная таблица для быстрой аналитики по DSP (материализованное представление)
CREATE MATERIALIZED VIEW IF NOT EXISTS rtb.dsp_stats_hourly
ENGINE = SummingMergeTree()
PARTITION BY toYYYYMM(hour)
ORDER BY (hour, dsp_name)
POPULATE AS
SELECT
    toStartOfHour(response_time) AS hour,
    dsp_name,
    countIf(error = '') AS total_bids,
    countIf(error != '') AS errors,
    countIf(won = 1) AS wins,
    avg(price) AS avg_price,
    avg(latency_ms) AS avg_latency_ms,
    max(price) AS max_price
FROM rtb.dsp_responses
GROUP BY hour, dsp_name;

-- Агрегированная таблица для пользовательских событий по часам
CREATE MATERIALIZED VIEW IF NOT EXISTS rtb.user_events_hourly
ENGINE = SummingMergeTree()
PARTITION BY toYYYYMM(hour)
ORDER BY (hour, event_type, country)
POPULATE AS
SELECT
    toStartOfHour(event_time) AS hour,
    event_type,
    country,
    os,
    count() AS event_count,
    uniq(user_id) AS unique_users
FROM rtb.user_events
GROUP BY hour, event_type, country, os;
