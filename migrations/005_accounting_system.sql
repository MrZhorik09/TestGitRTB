-- ============================================================
-- RTB Exchange - Full Accounting System (Double-Entry Bookkeeping)
-- Based on IFRS 15/ASC 606 Principal Accounting
-- ============================================================

-- ============================================================
-- 1. COUNTERPARTIES (SSP and DSP partners)
-- ============================================================
CREATE TABLE IF NOT EXISTS accounting.counterparties (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    kind TEXT NOT NULL CHECK (kind IN ('SSP', 'DSP')),
    code TEXT UNIQUE NOT NULL,           -- GAM, GADX, APPNEXUS, etc.
    legal_name TEXT NOT NULL,
    legal_entity TEXT,                   -- legal entity name
    tax_id TEXT,                         -- VAT/Tax ID
    currency CHAR(3) NOT NULL DEFAULT 'USD',

    -- Credit terms
    net_terms INT NOT NULL DEFAULT 30,   -- NET-30, NET-60, etc.
    credit_limit NUMERIC(18,2) NOT NULL DEFAULT 0,
    holdback_percent NUMERIC(5,2) NOT NULL DEFAULT 0,  -- 10-20% holdback

    -- Billing settings
    billing_source TEXT NOT NULL DEFAULT 'MIN' CHECK (billing_source IN ('SSP', 'DSP', 'MIN', 'MAX')),
    discrepancy_cap_percent NUMERIC(5,2) NOT NULL DEFAULT 10.0,

    -- Status
    status TEXT NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE', 'SUSPENDED', 'CLOSED')),
    paused_reason TEXT,

    -- Metadata
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    meta JSONB
);

CREATE INDEX idx_counterparties_kind ON accounting.counterparties(kind);
CREATE INDEX idx_counterparties_status ON accounting.counterparties(status);

-- ============================================================
-- 2. CHART OF ACCOUNTS
-- ============================================================
CREATE TABLE IF NOT EXISTS accounting.accounts (
    id SERIAL PRIMARY KEY,
    code TEXT UNIQUE NOT NULL,           -- REVENUE_MEDIA, COGS_MEDIA, AP_SSP_GAM, AR_DSP_GADX, CASH, FX_GAIN, FX_LOSS
    name TEXT NOT NULL,
    account_type TEXT NOT NULL CHECK (account_type IN ('ASSET', 'LIABILITY', 'EQUITY', 'REVENUE', 'EXPENSE')),
    currency CHAR(3) NOT NULL DEFAULT 'USD',
    normal_balance TEXT NOT NULL CHECK (normal_balance IN ('DEBIT', 'CREDIT')),

    -- Account hierarchy
    parent_id INT REFERENCES accounting.accounts(id),
    level INT NOT NULL DEFAULT 1,

    -- Settings
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    is_system BOOLEAN NOT NULL DEFAULT FALSE,  -- system accounts cannot be deleted

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    meta JSONB
);

CREATE INDEX idx_accounts_type ON accounting.accounts(account_type);
CREATE INDEX idx_accounts_parent ON accounting.accounts(parent_id);

-- ============================================================
-- 3. JOURNAL ENTRIES (Double-Entry Bookkeeping)
-- ============================================================
CREATE TABLE IF NOT EXISTS accounting.journal_entries (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    entry_date DATE NOT NULL,
    happened_at TIMESTAMPTZ NOT NULL,
    entry_type TEXT NOT NULL CHECK (entry_type IN ('ACCRUAL', 'PAYMENT', 'ADJUSTMENT', 'FX_REVALUATION', 'CLOSING')),
    description TEXT,

    -- Reference to source transaction
    source_type TEXT,                    -- BID, WIN, IMPRESSION, CLICK, INVOICE, PAYMENT
    source_id TEXT,                      -- request_id, invoice_id, payment_id

    -- Status
    status TEXT NOT NULL DEFAULT 'POSTED' CHECK (status IN ('DRAFT', 'POSTED', 'VOID')),
    posted_by TEXT,
    voided_at TIMESTAMPTZ,
    voided_by TEXT,
    void_reason TEXT,

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    meta JSONB
);

CREATE INDEX idx_journal_entries_date ON accounting.journal_entries(entry_date);
CREATE INDEX idx_journal_entries_type ON accounting.journal_entries(entry_type);
CREATE INDEX idx_journal_entries_source ON accounting.journal_entries(source_type, source_id);
CREATE INDEX idx_journal_entries_status ON accounting.journal_entries(status);

-- ============================================================
-- 4. JOURNAL LINES (Debits and Credits)
-- ============================================================
CREATE TABLE IF NOT EXISTS accounting.journal_lines (
    id BIGSERIAL PRIMARY KEY,
    entry_id UUID NOT NULL REFERENCES accounting.journal_entries(id) ON DELETE CASCADE,
    line_number INT NOT NULL,

    -- Account and counterparty
    account_id INT NOT NULL REFERENCES accounting.accounts(id),
    counterparty_id UUID REFERENCES accounting.counterparties(id),

    -- Amount (Dr > 0, Cr < 0)
    amount NUMERIC(18,6) NOT NULL,
    currency CHAR(3) NOT NULL DEFAULT 'USD',
    fx_rate NUMERIC(18,8) NOT NULL DEFAULT 1.0,
    amount_usd NUMERIC(18,6) NOT NULL,   -- amount * fx_rate

    -- Transaction details
    impressions BIGINT,
    cpm NUMERIC(18,6),

    -- Metadata
    meta JSONB,                          -- bid_id, imp_id, ssp_id, dsp_id, site, country, device, etc.

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT chk_journal_lines_balanced CHECK (amount != 0)
);

CREATE INDEX idx_journal_lines_entry ON accounting.journal_lines(entry_id);
CREATE INDEX idx_journal_lines_account ON accounting.journal_lines(account_id);
CREATE INDEX idx_journal_lines_counterparty ON accounting.journal_lines(counterparty_id);
CREATE INDEX idx_journal_lines_meta ON accounting.journal_lines USING GIN(meta);

-- ============================================================
-- 5. INVOICES (AR and AP)
-- ============================================================
CREATE TABLE IF NOT EXISTS accounting.invoices (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    invoice_number TEXT UNIQUE NOT NULL,
    counterparty_id UUID NOT NULL REFERENCES accounting.counterparties(id),
    kind TEXT NOT NULL CHECK (kind IN ('PAYABLE', 'RECEIVABLE')),  -- AP or AR

    -- Dates
    period_start DATE NOT NULL,
    period_end DATE NOT NULL,
    issue_date DATE NOT NULL,
    due_date DATE NOT NULL,

    -- Amounts
    currency CHAR(3) NOT NULL DEFAULT 'USD',
    subtotal NUMERIC(18,6) NOT NULL,
    tax NUMERIC(18,6) NOT NULL DEFAULT 0,
    total NUMERIC(18,6) NOT NULL,
    paid_amount NUMERIC(18,6) NOT NULL DEFAULT 0,
    balance NUMERIC(18,6) NOT NULL,

    -- Status
    status TEXT NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT', 'SENT', 'PARTIAL', 'PAID', 'OVERDUE', 'VOID')),

    -- Payment terms
    net_terms INT NOT NULL,
    payment_terms TEXT,

    -- Files and references
    pdf_url TEXT,
    external_invoice_number TEXT,

    -- Journal entry reference
    journal_entry_id UUID REFERENCES accounting.journal_entries(id),

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    sent_at TIMESTAMPTZ,
    paid_at TIMESTAMPTZ,
    voided_at TIMESTAMPTZ,

    meta JSONB
);

CREATE INDEX idx_invoices_counterparty ON accounting.invoices(counterparty_id);
CREATE INDEX idx_invoices_kind ON accounting.invoices(kind);
CREATE INDEX idx_invoices_status ON accounting.invoices(status);
CREATE INDEX idx_invoices_period ON accounting.invoices(period_start, period_end);
CREATE INDEX idx_invoices_due_date ON accounting.invoices(due_date);

-- ============================================================
-- 6. INVOICE LINES (Line items)
-- ============================================================
CREATE TABLE IF NOT EXISTS accounting.invoice_lines (
    id BIGSERIAL PRIMARY KEY,
    invoice_id UUID NOT NULL REFERENCES accounting.invoices(id) ON DELETE CASCADE,
    line_number INT NOT NULL,

    line_kind TEXT NOT NULL CHECK (line_kind IN ('MEDIA', 'FEE', 'ADJUSTMENT', 'TAX', 'DISCOUNT')),
    description TEXT NOT NULL,

    -- Quantities
    impressions BIGINT,
    clicks BIGINT,
    conversions BIGINT,

    -- Pricing
    cpm NUMERIC(18,6),
    cpc NUMERIC(18,6),
    cpa NUMERIC(18,6),

    -- Amount
    amount NUMERIC(18,6) NOT NULL,

    -- Metadata
    meta JSONB,                          -- ssp_id, dsp_id, campaign_id, geo, device, etc.

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX idx_invoice_lines_invoice ON accounting.invoice_lines(invoice_id);
CREATE INDEX idx_invoice_lines_kind ON accounting.invoice_lines(line_kind);

-- ============================================================
-- 7. PAYMENTS (Cash in/out)
-- ============================================================
CREATE TABLE IF NOT EXISTS accounting.payments (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    payment_number TEXT UNIQUE NOT NULL,
    counterparty_id UUID NOT NULL REFERENCES accounting.counterparties(id),

    -- Amount (positive = incoming, negative = outgoing)
    currency CHAR(3) NOT NULL DEFAULT 'USD',
    amount NUMERIC(18,6) NOT NULL,
    fx_rate NUMERIC(18,8) NOT NULL DEFAULT 1.0,
    amount_usd NUMERIC(18,6) NOT NULL,

    -- Payment details
    paid_at TIMESTAMPTZ NOT NULL,
    payment_method TEXT,                 -- WIRE, ACH, CARD, PAYPAL, CRYPTO
    reference TEXT,                      -- bank reference, transaction ID

    -- Status
    status TEXT NOT NULL DEFAULT 'PENDING' CHECK (status IN ('PENDING', 'CLEARED', 'FAILED', 'VOID')),

    -- Journal entry reference
    journal_entry_id UUID REFERENCES accounting.journal_entries(id),

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    cleared_at TIMESTAMPTZ,

    meta JSONB
);

CREATE INDEX idx_payments_counterparty ON accounting.payments(counterparty_id);
CREATE INDEX idx_payments_paid_at ON accounting.payments(paid_at);
CREATE INDEX idx_payments_status ON accounting.payments(status);

-- ============================================================
-- 8. PAYMENT APPLICATIONS (Apply payments to invoices)
-- ============================================================
CREATE TABLE IF NOT EXISTS accounting.payment_applications (
    payment_id UUID NOT NULL REFERENCES accounting.payments(id) ON DELETE CASCADE,
    invoice_id UUID NOT NULL REFERENCES accounting.invoices(id) ON DELETE CASCADE,
    amount NUMERIC(18,6) NOT NULL,

    applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    PRIMARY KEY(payment_id, invoice_id)
);

CREATE INDEX idx_payment_applications_payment ON accounting.payment_applications(payment_id);
CREATE INDEX idx_payment_applications_invoice ON accounting.payment_applications(invoice_id);

-- ============================================================
-- 9. FX RATES (Foreign Exchange Rates)
-- ============================================================
CREATE TABLE IF NOT EXISTS accounting.fx_rates (
    currency_from CHAR(3) NOT NULL,
    currency_to CHAR(3) NOT NULL,
    rate_date DATE NOT NULL,
    rate NUMERIC(18,8) NOT NULL,
    source TEXT NOT NULL,                -- ECB, OFX, MANUAL

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    PRIMARY KEY(currency_from, currency_to, rate_date)
);

CREATE INDEX idx_fx_rates_date ON accounting.fx_rates(rate_date);

-- ============================================================
-- 10. RECONCILIATION LOGS
-- ============================================================
CREATE TABLE IF NOT EXISTS accounting.reconciliations (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    counterparty_id UUID NOT NULL REFERENCES accounting.counterparties(id),

    period_start DATE NOT NULL,
    period_end DATE NOT NULL,

    -- Our numbers
    our_impressions BIGINT NOT NULL,
    our_amount NUMERIC(18,6) NOT NULL,

    -- Partner numbers
    partner_impressions BIGINT NOT NULL,
    partner_amount NUMERIC(18,6) NOT NULL,

    -- Discrepancy
    discrepancy_impressions BIGINT NOT NULL,
    discrepancy_amount NUMERIC(18,6) NOT NULL,
    discrepancy_percent NUMERIC(5,2) NOT NULL,

    -- Resolution
    billing_source TEXT NOT NULL,        -- SSP, DSP, MIN, MAX
    final_impressions BIGINT NOT NULL,
    final_amount NUMERIC(18,6) NOT NULL,
    adjustment_amount NUMERIC(18,6) NOT NULL DEFAULT 0,

    -- Status
    status TEXT NOT NULL DEFAULT 'PENDING' CHECK (status IN ('PENDING', 'RESOLVED', 'DISPUTED')),
    notes TEXT,

    -- Journal entry reference
    journal_entry_id UUID REFERENCES accounting.journal_entries(id),

    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    resolved_at TIMESTAMPTZ,
    resolved_by TEXT,

    meta JSONB
);

CREATE INDEX idx_reconciliations_counterparty ON accounting.reconciliations(counterparty_id);
CREATE INDEX idx_reconciliations_period ON accounting.reconciliations(period_start, period_end);
CREATE INDEX idx_reconciliations_status ON accounting.reconciliations(status);

-- ============================================================
-- 11. VIEWS FOR REPORTING
-- ============================================================

-- Account Balances
CREATE OR REPLACE VIEW accounting.account_balances AS
SELECT
    a.id AS account_id,
    a.code AS account_code,
    a.name AS account_name,
    a.account_type,
    a.currency,
    COALESCE(SUM(jl.amount_usd), 0) AS balance_usd,
    COUNT(jl.id) AS transaction_count,
    MAX(je.happened_at) AS last_transaction_at
FROM accounting.accounts a
LEFT JOIN accounting.journal_lines jl ON jl.account_id = a.id
LEFT JOIN accounting.journal_entries je ON je.id = jl.entry_id AND je.status = 'POSTED'
GROUP BY a.id, a.code, a.name, a.account_type, a.currency;

-- AR Aging (Accounts Receivable)
CREATE OR REPLACE VIEW accounting.ar_aging AS
SELECT
    i.counterparty_id,
    c.code AS counterparty_code,
    c.legal_name AS counterparty_name,
    i.invoice_number,
    i.issue_date,
    i.due_date,
    i.total AS invoice_total,
    i.balance AS amount_due,
    CURRENT_DATE - i.due_date AS days_overdue,
    CASE
        WHEN i.status = 'PAID' THEN 'PAID'
        WHEN CURRENT_DATE <= i.due_date THEN 'CURRENT'
        WHEN CURRENT_DATE - i.due_date <= 30 THEN '1-30 DAYS'
        WHEN CURRENT_DATE - i.due_date <= 60 THEN '31-60 DAYS'
        WHEN CURRENT_DATE - i.due_date <= 90 THEN '61-90 DAYS'
        ELSE '90+ DAYS'
    END AS aging_bucket
FROM accounting.invoices i
JOIN accounting.counterparties c ON c.id = i.counterparty_id
WHERE i.kind = 'RECEIVABLE' AND i.status != 'VOID';

-- AP Aging (Accounts Payable)
CREATE OR REPLACE VIEW accounting.ap_aging AS
SELECT
    i.counterparty_id,
    c.code AS counterparty_code,
    c.legal_name AS counterparty_name,
    i.invoice_number,
    i.issue_date,
    i.due_date,
    i.total AS invoice_total,
    i.balance AS amount_due,
    CURRENT_DATE - i.due_date AS days_overdue,
    CASE
        WHEN i.status = 'PAID' THEN 'PAID'
        WHEN CURRENT_DATE <= i.due_date THEN 'CURRENT'
        WHEN CURRENT_DATE - i.due_date <= 30 THEN '1-30 DAYS'
        WHEN CURRENT_DATE - i.due_date <= 60 THEN '31-60 DAYS'
        WHEN CURRENT_DATE - i.due_date <= 90 THEN '61-90 DAYS'
        ELSE '90+ DAYS'
    END AS aging_bucket
FROM accounting.invoices i
JOIN accounting.counterparties c ON c.id = i.counterparty_id
WHERE i.kind = 'PAYABLE' AND i.status != 'VOID';

-- Cash Flow
CREATE OR REPLACE VIEW accounting.cash_flow AS
SELECT
    DATE_TRUNC('day', p.paid_at) AS payment_date,
    p.counterparty_id,
    c.code AS counterparty_code,
    c.kind AS counterparty_kind,
    SUM(CASE WHEN p.amount > 0 THEN p.amount_usd ELSE 0 END) AS cash_in,
    SUM(CASE WHEN p.amount < 0 THEN ABS(p.amount_usd) ELSE 0 END) AS cash_out,
    SUM(p.amount_usd) AS net_cash_flow
FROM accounting.payments p
JOIN accounting.counterparties c ON c.id = p.counterparty_id
WHERE p.status = 'CLEARED'
GROUP BY DATE_TRUNC('day', p.paid_at), p.counterparty_id, c.code, c.kind;

-- ============================================================
-- 12. SEED DATA: Chart of Accounts
-- ============================================================

INSERT INTO accounting.accounts (code, name, account_type, normal_balance, is_system) VALUES
-- Assets
('1000', 'Cash', 'ASSET', 'DEBIT', TRUE),
('1100', 'Accounts Receivable - DSP', 'ASSET', 'DEBIT', TRUE),
('1200', 'Prepaid Expenses', 'ASSET', 'DEBIT', TRUE),

-- Liabilities
('2000', 'Accounts Payable - SSP', 'LIABILITY', 'CREDIT', TRUE),
('2100', 'Accrued Expenses', 'LIABILITY', 'CREDIT', TRUE),
('2200', 'Deferred Revenue', 'LIABILITY', 'CREDIT', TRUE),

-- Equity
('3000', 'Retained Earnings', 'EQUITY', 'CREDIT', TRUE),

-- Revenue
('4000', 'Media Revenue', 'REVENUE', 'CREDIT', TRUE),
('4100', 'Fee Revenue', 'REVENUE', 'CREDIT', TRUE),
('4900', 'FX Gain', 'REVENUE', 'CREDIT', TRUE),

-- Expenses
('5000', 'Cost of Goods Sold - Media', 'EXPENSE', 'DEBIT', TRUE),
('5100', 'Operating Expenses', 'EXPENSE', 'DEBIT', TRUE),
('5900', 'FX Loss', 'EXPENSE', 'DEBIT', TRUE)
ON CONFLICT (code) DO NOTHING;

-- ============================================================
-- COMMENTS
-- ============================================================

COMMENT ON TABLE accounting.counterparties IS 'SSP and DSP partners with credit terms and billing settings';
COMMENT ON TABLE accounting.accounts IS 'Chart of accounts for double-entry bookkeeping';
COMMENT ON TABLE accounting.journal_entries IS 'Journal entries with debits and credits';
COMMENT ON TABLE accounting.journal_lines IS 'Individual debit/credit lines (Dr > 0, Cr < 0)';
COMMENT ON TABLE accounting.invoices IS 'AR (Receivable) and AP (Payable) invoices';
COMMENT ON TABLE accounting.payments IS 'Payment transactions (incoming/outgoing)';
COMMENT ON TABLE accounting.payment_applications IS 'Link payments to invoices';
COMMENT ON TABLE accounting.reconciliations IS 'Monthly reconciliation with SSP/DSP reports';
