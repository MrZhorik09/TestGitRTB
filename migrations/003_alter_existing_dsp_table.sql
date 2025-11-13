-- Миграция: Добавление расширенных полей в существующую таблицу dsp_registry
-- Дата: 2025-10-18
-- Описание: ALTER TABLE для добавления полей аутентификации, географии, финансов и лимитов

-- ============================================================
-- Добавление полей в существующую таблицу DSP Registry
-- ============================================================

-- Аутентификация
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS api_key String DEFAULT '';
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS auth_token String DEFAULT '';
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS secret String DEFAULT '';
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS auth_type String DEFAULT 'none';

-- География и таргетинг
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS allowed_countries Array(String) DEFAULT [];
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS blocked_countries Array(String) DEFAULT [];
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS allowed_regions Array(String) DEFAULT [];
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS device_types Array(String) DEFAULT ['desktop', 'mobile', 'tablet'];
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS connection_types Array(String) DEFAULT ['wifi', 'cellular'];

-- Финансовые параметры
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS floor_price Float64 DEFAULT 0.01;
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS revenue_share Float64 DEFAULT 0.70;
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS currency String DEFAULT 'USD';
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS payment_terms String DEFAULT 'net30';
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS billing_type String DEFAULT 'cpm';

-- Лимиты и ограничения
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS daily_budget Float64 DEFAULT 0.0;
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS max_qps UInt32 DEFAULT 1000;
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS max_concurrent UInt32 DEFAULT 100;

-- Rate limit
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS rate_limit_window_seconds UInt32 DEFAULT 60;
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS rate_limit_max_requests UInt32 DEFAULT 50000;

-- Retry configuration
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS retry_max_retries UInt8 DEFAULT 3;
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS retry_delay_ms UInt32 DEFAULT 100;
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS retry_backoff_multiplier Float32 DEFAULT 2.0;

-- Дополнительные настройки
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS support_video Bool DEFAULT true;
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS support_native Bool DEFAULT true;
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS support_banner Bool DEFAULT true;
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS min_bid Float64 DEFAULT 0.01;
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS max_bid Float64 DEFAULT 100.0;
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS use_compression Bool DEFAULT true;
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS connection_pool_size UInt32 DEFAULT 50;

-- Метаданные
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS last_bid_time DateTime DEFAULT now();
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS total_requests UInt64 DEFAULT 0;
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS total_wins UInt64 DEFAULT 0;
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS total_revenue Float64 DEFAULT 0.0;
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS win_rate Float32 DEFAULT 0.0;
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS avg_response_time_ms UInt32 DEFAULT 0;
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS error_count UInt64 DEFAULT 0;
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS last_error String DEFAULT '';
ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS last_error_time DateTime DEFAULT toDateTime('1970-01-01 00:00:00');

-- ============================================================
-- Проверка добавленных полей
-- ============================================================
-- DESCRIBE rtb.dsp_registry;
