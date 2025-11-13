-- ============================================================
-- RTB Billing System - Demo Data for Defense
-- Run these commands in Yandex Cloud ClickHouse Console
-- ============================================================

-- Step 1: Create billing_transactions table
CREATE TABLE IF NOT EXISTS rtb.billing_transactions (
    id String,
    type String,
    status String,
    timestamp DateTime,
    date Date,
    ssp_name String,
    dsp_name String,
    request_id String,
    imp_id String,
    bid_id String,
    amount_usd Float64,
    currency String,
    amount_orig Float64,
    ssp_cost_usd Float64,
    dsp_revenue_usd Float64,
    margin_usd Float64,
    margin_percent Float64,
    creative_id String,
    country String,
    device_ip String,
    INDEX idx_request_id request_id TYPE bloom_filter GRANULARITY 1,
    INDEX idx_dsp dsp_name TYPE bloom_filter GRANULARITY 1
) ENGINE = MergeTree()
PARTITION BY toYYYYMM(date)
ORDER BY (date, timestamp, type, dsp_name)
TTL date + INTERVAL 365 DAY;

-- Step 2: Insert test data (4 auctions = 12 transactions)
INSERT INTO rtb.billing_transactions VALUES
-- Auction 1: SSP1 → DSP1 (confirmed)
('TX-2024-001', 'cost', 'confirmed', now(), today(), 'SSP1', 'DSP1', 'req-001', 'imp-001', 'bid-001', 1.80, 'USD', 1.80, 1.80, 2.50, 0.70, 28.0, 'cr-001', 'US', '1.2.3.4'),
('TX-2024-002', 'revenue', 'confirmed', now(), today(), 'SSP1', 'DSP1', 'req-001', 'imp-001', 'bid-001', 2.50, 'USD', 2.50, 1.80, 2.50, 0.70, 28.0, 'cr-001', 'US', '1.2.3.4'),
('TX-2024-003', 'profit', 'confirmed', now(), today(), 'SSP1', 'DSP1', 'req-001', 'imp-001', 'bid-001', 0.70, 'USD', 0.70, 1.80, 2.50, 0.70, 28.0, 'cr-001', 'US', '1.2.3.4'),

-- Auction 2: SSP1 → DSP2 (confirmed)
('TX-2024-004', 'cost', 'confirmed', now(), today(), 'SSP1', 'DSP2', 'req-002', 'imp-002', 'bid-002', 2.00, 'USD', 2.00, 2.00, 3.50, 1.50, 42.9, 'cr-002', 'RU', '5.6.7.8'),
('TX-2024-005', 'revenue', 'confirmed', now(), today(), 'SSP1', 'DSP2', 'req-002', 'imp-002', 'bid-002', 3.50, 'USD', 3.50, 2.00, 3.50, 1.50, 42.9, 'cr-002', 'RU', '5.6.7.8'),
('TX-2024-006', 'profit', 'confirmed', now(), today(), 'SSP1', 'DSP2', 'req-002', 'imp-002', 'bid-002', 1.50, 'USD', 1.50, 2.00, 3.50, 1.50, 42.9, 'cr-002', 'RU', '5.6.7.8'),

-- Auction 3: SSP2 → DSP1 (confirmed)
('TX-2024-007', 'cost', 'confirmed', now(), today(), 'SSP2', 'DSP1', 'req-003', 'imp-003', 'bid-003', 1.20, 'USD', 1.20, 1.20, 2.00, 0.80, 40.0, 'cr-003', 'DE', '9.10.11.12'),
('TX-2024-008', 'revenue', 'confirmed', now(), today(), 'SSP2', 'DSP1', 'req-003', 'imp-003', 'bid-003', 2.00, 'USD', 2.00, 1.20, 2.00, 0.80, 40.0, 'cr-003', 'DE', '9.10.11.12'),
('TX-2024-009', 'profit', 'confirmed', now(), today(), 'SSP2', 'DSP1', 'req-003', 'imp-003', 'bid-003', 0.80, 'USD', 0.80, 1.20, 2.00, 0.80, 40.0, 'cr-003', 'DE', '9.10.11.12'),

-- Auction 4: SSP1 → DSP3 (pending - no win-notice yet)
('TX-2024-010', 'cost', 'pending', now(), today(), 'SSP1', 'DSP3', 'req-004', 'imp-004', 'bid-004', 1.80, 'USD', 1.80, 1.80, 3.00, 1.20, 40.0, 'cr-004', 'FR', '13.14.15.16'),
('TX-2024-011', 'revenue', 'pending', now(), today(), 'SSP1', 'DSP3', 'req-004', 'imp-004', 'bid-004', 3.00, 'USD', 3.00, 1.80, 3.00, 1.20, 40.0, 'cr-004', 'FR', '13.14.15.16'),
('TX-2024-012', 'profit', 'pending', now(), today(), 'SSP1', 'DSP3', 'req-004', 'imp-004', 'bid-004', 1.20, 'USD', 1.20, 1.80, 3.00, 1.20, 40.0, 'cr-004', 'FR', '13.14.15.16');

-- Step 3: Verify data inserted
SELECT 'Total rows:' as check_name, count() as value FROM rtb.billing_transactions
UNION ALL
SELECT 'Confirmed transactions:', countIf(status = 'confirmed') FROM rtb.billing_transactions
UNION ALL
SELECT 'Pending transactions:', countIf(status = 'pending') FROM rtb.billing_transactions;

-- ============================================================
-- Demo Queries for Demonstration
-- ============================================================

-- Query 1: Top DSP by profit
SELECT
    dsp_name,
    count(DISTINCT request_id) AS auctions,
    round(sum(margin_usd), 2) AS total_profit_usd,
    round(avg(margin_percent), 1) AS avg_margin_percent
FROM rtb.billing_transactions
WHERE type = 'profit' AND status = 'confirmed'
GROUP BY dsp_name
ORDER BY total_profit_usd DESC;

-- Query 2: Transaction status breakdown
SELECT
    status,
    count() AS total_transactions,
    round(sum(margin_usd), 2) AS total_margin_usd,
    round(avg(margin_percent), 1) AS avg_margin_percent
FROM rtb.billing_transactions
WHERE type = 'profit'
GROUP BY status;

-- Query 3: Daily financial report
SELECT
    date,
    count(DISTINCT request_id) AS total_auctions,
    round(sumIf(amount_usd, type = 'cost'), 2) AS total_cost_usd,
    round(sumIf(amount_usd, type = 'revenue'), 2) AS total_revenue_usd,
    round(sumIf(amount_usd, type = 'profit'), 2) AS total_margin_usd,
    round(avgIf(margin_percent, type = 'profit'), 1) AS avg_margin_percent
FROM rtb.billing_transactions
WHERE date = today()
GROUP BY date;

-- Query 4: Partner relationships (SSP → DSP)
SELECT
    ssp_name,
    dsp_name,
    count(DISTINCT request_id) AS auctions,
    round(sumIf(amount_usd, type = 'cost'), 2) AS ssp_cost_usd,
    round(sumIf(amount_usd, type = 'revenue'), 2) AS dsp_revenue_usd,
    round(sumIf(amount_usd, type = 'profit'), 2) AS our_margin_usd,
    round(avgIf(margin_percent, type = 'profit'), 1) AS avg_margin_percent
FROM rtb.billing_transactions
WHERE status = 'confirmed'
GROUP BY ssp_name, dsp_name
ORDER BY our_margin_usd DESC;

-- Query 5: All transactions with details
SELECT
    id,
    type,
    status,
    ssp_name,
    dsp_name,
    request_id,
    amount_usd,
    margin_usd,
    margin_percent,
    country,
    timestamp
FROM rtb.billing_transactions
ORDER BY timestamp DESC
LIMIT 20;

-- ============================================================
-- Expected Results Summary
-- ============================================================
-- Total transactions: 12 (4 auctions × 3 transaction types)
-- Confirmed auctions: 3
-- Pending auctions: 1
-- Total margin: $3.00 (confirmed) + $1.20 (pending) = $4.20
-- Average margin: ~37.7%
-- Top DSP: DSP2 ($1.50), DSP1 ($1.50), DSP3 ($1.20 pending)
