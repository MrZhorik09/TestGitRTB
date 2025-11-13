-- ============================================================
-- Migration 007: Payments System (Robokassa Integration)
-- ============================================================
-- Полноценная система платежей с интеграцией Robokassa
-- Включает: invoices, payments, payment_applications, webhooks
-- ============================================================

-- ============================================================
-- 1. Таблица контрагентов (если ещё нет)
-- ============================================================
CREATE TABLE IF NOT EXISTS counterparties (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    type TEXT NOT NULL,                    -- 'dsp', 'ssp'
    name TEXT NOT NULL,                    -- ExampleDSP, ExampleSSP
    email TEXT,
    billing_currency CHAR(3) DEFAULT 'RUB',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    meta JSONB DEFAULT '{}'
);

CREATE INDEX IF NOT EXISTS idx_counterparties_type ON counterparties(type);
CREATE UNIQUE INDEX IF NOT EXISTS idx_counterparties_name ON counterparties(type, name);

-- ============================================================
-- 2. Таблица инвойсов (счетов)
-- ============================================================
CREATE TABLE IF NOT EXISTS invoices (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    public_id TEXT NOT NULL UNIQUE,        -- INV-2025-01-15-001
    counterparty_id UUID NOT NULL REFERENCES counterparties(id),
    kind TEXT NOT NULL,                    -- 'RECEIVABLE' (AR - от DSP), 'PAYABLE' (AP - для SSP)
    status TEXT NOT NULL DEFAULT 'OPEN',   -- 'OPEN', 'SENT', 'PAID', 'CANCELLED', 'PARTIAL'
    currency CHAR(3) NOT NULL,             -- 'RUB', 'USD', 'EUR'
    total NUMERIC(18,6) NOT NULL,          -- Общая сумма к оплате
    paid NUMERIC(18,6) NOT NULL DEFAULT 0, -- Сколько уже оплачено
    description TEXT,
    settlement_id TEXT,                    -- Связь с расчетом (settlement)
    due_date TIMESTAMPTZ,                  -- Срок оплаты
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    meta JSONB DEFAULT '{}'
);

CREATE INDEX IF NOT EXISTS idx_invoices_counterparty ON invoices(counterparty_id);
CREATE INDEX IF NOT EXISTS idx_invoices_status ON invoices(status);
CREATE INDEX IF NOT EXISTS idx_invoices_kind ON invoices(kind);
CREATE INDEX IF NOT EXISTS idx_invoices_settlement ON invoices(settlement_id) WHERE settlement_id IS NOT NULL;

-- ============================================================
-- 3. Таблица платежей
-- ============================================================
CREATE TABLE IF NOT EXISTS payments (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    counterparty_id UUID NOT NULL REFERENCES counterparties(id),
    currency CHAR(3) NOT NULL,
    paid_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    amount NUMERIC(18,6) NOT NULL,         -- Сумма платежа (положительная для входящих, отрицательная для исходящих)
    method TEXT NOT NULL,                  -- 'robokassa', 'wire', 'cash', 'yookassa'
    reference TEXT,                        -- Внешний ID/чек/номер транзакции
    status TEXT NOT NULL DEFAULT 'pending', -- 'pending', 'confirmed', 'failed'
    meta JSONB DEFAULT '{}'                -- Дополнительные данные (от провайдера)
);

CREATE INDEX IF NOT EXISTS idx_payments_counterparty ON payments(counterparty_id);
CREATE INDEX IF NOT EXISTS idx_payments_paid_at ON payments(paid_at);
CREATE INDEX IF NOT EXISTS idx_payments_method ON payments(method);
CREATE INDEX IF NOT EXISTS idx_payments_status ON payments(status);
CREATE INDEX IF NOT EXISTS idx_payments_reference ON payments(reference) WHERE reference IS NOT NULL;

-- ============================================================
-- 4. Таблица применения платежей к инвойсам
-- ============================================================
CREATE TABLE IF NOT EXISTS payment_applications (
    payment_id UUID NOT NULL REFERENCES payments(id),
    invoice_id UUID NOT NULL REFERENCES invoices(id),
    amount NUMERIC(18,6) NOT NULL,         -- Сколько из payment применено к invoice
    applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (payment_id, invoice_id)
);

CREATE INDEX IF NOT EXISTS idx_payment_applications_invoice ON payment_applications(invoice_id);

-- ============================================================
-- 5. Таблица логов вебхуков (для идемпотентности)
-- ============================================================
CREATE TABLE IF NOT EXISTS payment_webhooks (
    id BIGSERIAL PRIMARY KEY,
    provider TEXT NOT NULL,                -- 'robokassa', 'yookassa'
    external_id TEXT NOT NULL,             -- InvId от Robokassa, payment_id от YooKassa
    payload JSONB NOT NULL,                -- Полные данные вебхука
    received_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    processed BOOLEAN NOT NULL DEFAULT FALSE,
    UNIQUE (provider, external_id)
);

CREATE INDEX IF NOT EXISTS idx_payment_webhooks_provider ON payment_webhooks(provider);
CREATE INDEX IF NOT EXISTS idx_payment_webhooks_received ON payment_webhooks(received_at);

-- ============================================================
-- 6. Главная книга (для бухгалтерских проводок)
-- ============================================================
CREATE TABLE IF NOT EXISTS ledger_entries (
    id BIGSERIAL PRIMARY KEY,
    entry_date TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    account TEXT NOT NULL,                 -- 'CASH', 'AR_DSP_{id}', 'AP_SSP_{id}', 'REVENUE', 'PAYMENT_FEES'
    debit NUMERIC(18,6),                   -- Дебет (Dr)
    credit NUMERIC(18,6),                  -- Кредит (Cr)
    currency CHAR(3) NOT NULL,
    description TEXT,
    reference_type TEXT,                   -- 'payment', 'invoice', 'settlement'
    reference_id UUID,                     -- ID связанной сущности
    created_by TEXT DEFAULT 'system',
    meta JSONB DEFAULT '{}'
);

CREATE INDEX IF NOT EXISTS idx_ledger_account ON ledger_entries(account);
CREATE INDEX IF NOT EXISTS idx_ledger_entry_date ON ledger_entries(entry_date);
CREATE INDEX IF NOT EXISTS idx_ledger_reference ON ledger_entries(reference_type, reference_id);

-- ============================================================
-- 7. Функция обновления updated_at для invoices
-- ============================================================
CREATE OR REPLACE FUNCTION update_invoice_updated_at()
RETURNS TRIGGER AS $$
BEGIN
    NEW.updated_at = NOW();
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER trigger_invoices_updated_at
    BEFORE UPDATE ON invoices
    FOR EACH ROW
    EXECUTE FUNCTION update_invoice_updated_at();

-- ============================================================
-- 8. Функция автоматического обновления статуса инвойса
-- ============================================================
CREATE OR REPLACE FUNCTION update_invoice_status_on_payment()
RETURNS TRIGGER AS $$
DECLARE
    inv_total NUMERIC(18,6);
    inv_paid NUMERIC(18,6);
BEGIN
    -- Получаем общую сумму инвойса
    SELECT total INTO inv_total FROM invoices WHERE id = NEW.invoice_id;

    -- Считаем сколько всего оплачено
    SELECT COALESCE(SUM(amount), 0) INTO inv_paid
    FROM payment_applications
    WHERE invoice_id = NEW.invoice_id;

    -- Обновляем paid и status
    UPDATE invoices
    SET
        paid = inv_paid,
        status = CASE
            WHEN inv_paid >= total THEN 'PAID'
            WHEN inv_paid > 0 THEN 'PARTIAL'
            ELSE status
        END
    WHERE id = NEW.invoice_id;

    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER trigger_update_invoice_on_payment
    AFTER INSERT ON payment_applications
    FOR EACH ROW
    EXECUTE FUNCTION update_invoice_status_on_payment();

-- ============================================================
-- 9. Представления для удобного доступа
-- ============================================================

-- Представление: полная информация об инвойсах
CREATE OR REPLACE VIEW v_invoices_full AS
SELECT
    i.id,
    i.public_id,
    i.kind,
    i.status,
    i.currency,
    i.total,
    i.paid,
    i.total - i.paid AS balance,
    i.description,
    i.settlement_id,
    i.due_date,
    i.created_at,
    i.updated_at,
    c.type AS counterparty_type,
    c.name AS counterparty_name,
    c.email AS counterparty_email,
    CASE
        WHEN i.due_date < NOW() AND i.status NOT IN ('PAID', 'CANCELLED')
        THEN TRUE
        ELSE FALSE
    END AS is_overdue
FROM invoices i
JOIN counterparties c ON i.counterparty_id = c.id;

-- Представление: платежи с привязкой к инвойсам
CREATE OR REPLACE VIEW v_payments_full AS
SELECT
    p.id,
    p.currency,
    p.paid_at,
    p.amount,
    p.method,
    p.reference,
    p.status,
    c.type AS counterparty_type,
    c.name AS counterparty_name,
    json_agg(
        json_build_object(
            'invoice_id', i.id,
            'invoice_public_id', i.public_id,
            'applied_amount', pa.amount
        )
    ) AS applied_to_invoices
FROM payments p
JOIN counterparties c ON p.counterparty_id = c.id
LEFT JOIN payment_applications pa ON p.id = pa.payment_id
LEFT JOIN invoices i ON pa.invoice_id = i.id
GROUP BY p.id, p.currency, p.paid_at, p.amount, p.method, p.reference, p.status, c.type, c.name;

-- Представление: баланс по контрагентам
CREATE OR REPLACE VIEW v_counterparty_balances AS
SELECT
    c.id,
    c.type,
    c.name,
    COALESCE(SUM(CASE WHEN i.kind = 'RECEIVABLE' THEN (i.total - i.paid) ELSE 0 END), 0) AS ar_balance,
    COALESCE(SUM(CASE WHEN i.kind = 'PAYABLE' THEN (i.total - i.paid) ELSE 0 END), 0) AS ap_balance,
    COUNT(DISTINCT CASE WHEN i.status NOT IN ('PAID', 'CANCELLED') THEN i.id END) AS open_invoices
FROM counterparties c
LEFT JOIN invoices i ON c.id = i.counterparty_id
GROUP BY c.id, c.type, c.name;

-- ============================================================
-- 10. Вставка тестовых данных (опционально)
-- ============================================================

-- Пример DSP контрагента
INSERT INTO counterparties (id, type, name, email, billing_currency)
VALUES
    ('00000000-0000-0000-0000-000000000001', 'dsp', 'ExampleDSP', 'dsp@example.com', 'RUB'),
    ('00000000-0000-0000-0000-000000000002', 'ssp', 'ExampleSSP', 'ssp@example.com', 'RUB')
ON CONFLICT (type, name) DO NOTHING;

-- ============================================================
-- ПРИМЕРЫ ЗАПРОСОВ
-- ============================================================

-- Все открытые инвойсы DSP (AR - мы ждем оплату)
-- SELECT * FROM v_invoices_full
-- WHERE kind = 'RECEIVABLE' AND status IN ('OPEN', 'SENT', 'PARTIAL')
-- ORDER BY due_date;

-- Просроченные инвойсы
-- SELECT * FROM v_invoices_full WHERE is_overdue = TRUE;

-- Баланс по контрагентам
-- SELECT * FROM v_counterparty_balances;

-- Платежи за последние 7 дней
-- SELECT * FROM v_payments_full
-- WHERE paid_at >= NOW() - INTERVAL '7 days'
-- ORDER BY paid_at DESC;

-- Проверка идемпотентности вебхука
-- SELECT * FROM payment_webhooks
-- WHERE provider = 'robokassa' AND external_id = '1234567890';

-- Главная книга за сегодня
-- SELECT * FROM ledger_entries
-- WHERE entry_date >= CURRENT_DATE
-- ORDER BY id;

-- Баланс счета CASH
-- SELECT
--     account,
--     SUM(COALESCE(debit, 0)) - SUM(COALESCE(credit, 0)) AS balance
-- FROM ledger_entries
-- WHERE account = 'CASH'
-- GROUP BY account;
