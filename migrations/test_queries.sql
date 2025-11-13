-- Тестовые запросы для проверки новых таблиц

-- 1. Статистика выигрышей по DSP за последний час
SELECT
    winner_dsp,
    country,
    total_wins,
    total_revenue_usd,
    total_margin_usd,
    avg_price
FROM rtb.win_stats_hourly
WHERE hour >= now() - INTERVAL 1 HOUR
ORDER BY total_revenue_usd DESC;

-- 2. Топ причин проигрыша в аукционах
SELECT
    dsp_name,
    loss_reason,
    loss_count,
    avg_losing_price,
    avg_winning_price,
    (avg_winning_price - avg_losing_price) AS price_gap
FROM rtb.loss_reasons_hourly
WHERE hour >= now() - INTERVAL 1 HOUR
ORDER BY loss_count DESC;

-- 3. Мониторинг здоровья участников
SELECT
    participant_type,
    participant_name,
    latest_health_status,
    error_count,
    total_actions,
    (error_count * 100.0 / total_actions) AS error_rate,
    avg_response_ms,
    latest_qps
FROM rtb.participant_health_hourly
WHERE hour >= now() - INTERVAL 1 HOUR
ORDER BY error_rate DESC;

-- 4. Детальная информация о последних выигрышах
SELECT
    win_time,
    winner_dsp,
    winner_price,
    currency,
    margin_usd,
    auction_duration_ms,
    country,
    site_domain
FROM rtb.win_logs
ORDER BY win_time DESC
LIMIT 10;

-- 5. Анализ ставок конкретного DSP
SELECT
    bid_time,
    dsp_name,
    bid_price,
    won,
    loss_reason,
    latency_ms,
    country
FROM rtb.bid_history
WHERE dsp_name = 'DSP_B'
ORDER BY bid_time DESC
LIMIT 10;

-- 6. Конверсионная воронка (impressions -> clicks -> conversions)
SELECT
    winner_dsp,
    country,
    sum(total_wins) AS total_wins,
    sum(impressions) AS impressions,
    sum(clicks) AS clicks,
    sum(conversions) AS conversions,
    (sum(clicks) * 100.0 / sum(impressions)) AS ctr,
    (sum(conversions) * 100.0 / sum(clicks)) AS conversion_rate
FROM rtb.win_stats_hourly
WHERE hour >= now() - INTERVAL 24 HOUR
GROUP BY winner_dsp, country
HAVING impressions > 0 AND clicks > 0
ORDER BY conversions DESC;
