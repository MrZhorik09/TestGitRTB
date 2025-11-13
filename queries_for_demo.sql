-- ============================================================
-- SQL запросы для демонстрации платежей в Yandex Cloud
-- ============================================================

-- 1. Показать структуру таблицы payments
DESCRIBE rtb.payments;

-- 2. Последние 10 платежей (для презентации)
SELECT
    id,
    invoice_id,
    amount,
    currency,
    status,
    partner_type,
    partner_name,
    created_at,
    formatDateTime(created_at, '%Y-%m-%d %H:%M:%S') AS created_at_formatted
FROM rtb.payments
ORDER BY created_at DESC
LIMIT 10;

-- 3. Статистика платежей за сегодня
SELECT
    toDate(created_at) AS date,
    count(*) AS total_payments,
    countIf(status = 'succeeded') AS succeeded,
    countIf(status = 'pending') AS pending,
    countIf(status = 'failed') AS failed,
    sum(CASE WHEN status = 'succeeded' THEN amount ELSE 0 END) AS total_amount_rub,
    round(countIf(status = 'succeeded') * 100.0 / count(*), 2) AS success_rate_percent
FROM rtb.payments
WHERE created_at >= today()
GROUP BY date;

-- 4. Платежи по партнерам (топ-10)
SELECT
    partner_type,
    partner_name,
    count(*) AS total_payments,
    countIf(status = 'succeeded') AS succeeded_payments,
    sum(CASE WHEN status = 'succeeded' THEN amount ELSE 0 END) AS total_paid_rub,
    avg(CASE WHEN status = 'succeeded' THEN amount ELSE 0 END) AS avg_payment_rub,
    round(countIf(status = 'succeeded') * 100.0 / count(*), 2) AS success_rate
FROM rtb.payments
WHERE created_at >= today() - 7
GROUP BY partner_type, partner_name
ORDER BY total_paid_rub DESC
LIMIT 10;

-- 5. Платежи по дням за последнюю неделю
SELECT
    toDate(created_at) AS date,
    count(*) AS total_payments,
    countIf(status = 'succeeded') AS succeeded,
    sum(CASE WHEN status = 'succeeded' THEN amount ELSE 0 END) AS daily_revenue_rub
FROM rtb.payments
WHERE created_at >= today() - 7
GROUP BY date
ORDER BY date DESC;

-- 6. Конверсия платежей (распределение по статусам)
SELECT
    status,
    count(*) AS count,
    round(count(*) * 100.0 / sum(count(*)) OVER (), 2) AS percentage
FROM rtb.payments
WHERE created_at >= today() - 7
GROUP BY status
ORDER BY count DESC;

-- 7. Средняя сумма платежа по типу партнера
SELECT
    partner_type,
    count(*) AS payments,
    avg(amount) AS avg_amount_rub,
    min(amount) AS min_amount_rub,
    max(amount) AS max_amount_rub,
    sum(amount) AS total_amount_rub
FROM rtb.payments
WHERE status = 'succeeded'
  AND created_at >= today() - 30
GROUP BY partner_type;

-- 8. Платежи с расчетами (JOIN с billing_settlements)
SELECT
    p.id AS payment_id,
    p.invoice_id,
    p.amount AS payment_amount,
    p.status AS payment_status,
    p.partner_name,
    s.id AS settlement_id,
    s.total_amount_usd AS settlement_amount,
    s.status AS settlement_status,
    formatDateTime(p.created_at, '%Y-%m-%d %H:%M:%S') AS payment_date
FROM rtb.payments p
LEFT JOIN rtb.billing_settlements s
    ON p.settlement_id = s.id
WHERE p.created_at >= today() - 7
  AND p.settlement_id != ''
ORDER BY p.created_at DESC
LIMIT 20;

-- 9. Общая статистика платежной системы
SELECT
    count(*) AS total_payments_all_time,
    countIf(status = 'succeeded') AS total_succeeded,
    sum(CASE WHEN status = 'succeeded' THEN amount ELSE 0 END) AS total_revenue_rub,
    avg(CASE WHEN status = 'succeeded' THEN amount ELSE 0 END) AS avg_payment_rub,
    min(created_at) AS first_payment_date,
    max(created_at) AS last_payment_date,
    dateDiff('day', min(created_at), max(created_at)) AS days_in_operation
FROM rtb.payments;

-- 10. Платежи за последний час (real-time)
SELECT
    formatDateTime(created_at, '%H:%M:%S') AS time,
    invoice_id,
    amount,
    status,
    partner_name
FROM rtb.payments
WHERE created_at >= NOW() - INTERVAL 1 HOUR
ORDER BY created_at DESC;

-- 11. Количество платежей по часам (для графика)
SELECT
    toStartOfHour(created_at) AS hour,
    count(*) AS payments_count,
    sum(CASE WHEN status = 'succeeded' THEN amount ELSE 0 END) AS hourly_revenue
FROM rtb.payments
WHERE created_at >= today()
GROUP BY hour
ORDER BY hour;

-- 12. Топ способов оплаты
SELECT
    payment_method,
    count(*) AS count,
    sum(amount) AS total_amount_rub
FROM rtb.payments
WHERE status = 'succeeded'
  AND payment_method != ''
  AND created_at >= today() - 30
GROUP BY payment_method
ORDER BY count DESC
LIMIT 10;

-- 13. Проверка целостности данных
SELECT
    'Total payments' AS metric,
    count(*)::String AS value
FROM rtb.payments

UNION ALL

SELECT
    'With settlement_id',
    count(*)::String
FROM rtb.payments
WHERE settlement_id != ''

UNION ALL

SELECT
    'Without settlement_id',
    count(*)::String
FROM rtb.payments
WHERE settlement_id = ''

UNION ALL

SELECT
    'Succeeded payments',
    count(*)::String
FROM rtb.payments
WHERE status = 'succeeded'

UNION ALL

SELECT
    'Pending payments',
    count(*)::String
FROM rtb.payments
WHERE status = 'pending';

-- 14. Платежи по валютам
SELECT
    currency,
    count(*) AS payments,
    sum(amount) AS total_amount
FROM rtb.payments
WHERE status = 'succeeded'
GROUP BY currency
ORDER BY payments DESC;

-- 15. Время обработки платежей (для платежей с processed_at)
SELECT
    invoice_id,
    amount,
    status,
    formatDateTime(created_at, '%Y-%m-%d %H:%M:%S') AS created,
    formatDateTime(processed_at, '%Y-%m-%d %H:%M:%S') AS processed,
    dateDiff('second', created_at, processed_at) AS processing_time_seconds
FROM rtb.payments
WHERE processed_at IS NOT NULL
  AND created_at >= today() - 7
ORDER BY processing_time_seconds DESC
LIMIT 20;

-- ============================================================
-- Команды для быстрой проверки перед презентацией
-- ============================================================

-- Проверить, что таблица существует
SHOW TABLES FROM rtb LIKE 'payments';

-- Проверить количество записей
SELECT count(*) AS total_payments FROM rtb.payments;

-- Проверить последний платеж
SELECT * FROM rtb.payments ORDER BY created_at DESC LIMIT 1;

-- Очистить таблицу (если нужно начать заново)
-- TRUNCATE TABLE rtb.payments;
