#!/usr/bin/env python3
"""
Применение миграции для добавления расширенных полей в dsp_registry
"""

import requests
import sys

# Конфигурация ClickHouse для домена motex
CLICKHOUSE_URL = "https://c-c9q6hhq1nmkdkquusg49.rw.mdb.yandexcloud.net:8443"
CLICKHOUSE_USER = "admin"
CLICKHOUSE_PASSWORD = "12345678"

# Список ALTER TABLE команд
ALTER_COMMANDS = [
    # Аутентификация
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS api_key String DEFAULT ''",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS auth_token String DEFAULT ''",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS secret String DEFAULT ''",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS auth_type String DEFAULT 'none'",

    # География и таргетинг
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS allowed_countries Array(String) DEFAULT []",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS blocked_countries Array(String) DEFAULT []",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS allowed_regions Array(String) DEFAULT []",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS device_types Array(String) DEFAULT ['desktop', 'mobile', 'tablet']",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS connection_types Array(String) DEFAULT ['wifi', 'cellular']",

    # Финансовые параметры
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS floor_price Float64 DEFAULT 0.01",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS revenue_share Float64 DEFAULT 0.70",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS currency String DEFAULT 'USD'",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS payment_terms String DEFAULT 'net30'",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS billing_type String DEFAULT 'cpm'",

    # Лимиты и ограничения
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS daily_budget Float64 DEFAULT 0.0",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS max_qps UInt32 DEFAULT 1000",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS max_concurrent UInt32 DEFAULT 100",

    # Rate limit
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS rate_limit_window_seconds UInt32 DEFAULT 60",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS rate_limit_max_requests UInt32 DEFAULT 50000",

    # Retry configuration
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS retry_max_retries UInt8 DEFAULT 3",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS retry_delay_ms UInt32 DEFAULT 100",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS retry_backoff_multiplier Float32 DEFAULT 2.0",

    # Дополнительные настройки
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS support_video Bool DEFAULT true",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS support_native Bool DEFAULT true",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS support_banner Bool DEFAULT true",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS min_bid Float64 DEFAULT 0.01",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS max_bid Float64 DEFAULT 100.0",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS use_compression Bool DEFAULT true",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS connection_pool_size UInt32 DEFAULT 50",

    # Метаданные
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS last_bid_time DateTime DEFAULT now()",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS total_requests UInt64 DEFAULT 0",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS total_wins UInt64 DEFAULT 0",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS total_revenue Float64 DEFAULT 0.0",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS win_rate Float32 DEFAULT 0.0",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS avg_response_time_ms UInt32 DEFAULT 0",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS error_count UInt64 DEFAULT 0",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS last_error String DEFAULT ''",
    "ALTER TABLE rtb.dsp_registry ADD COLUMN IF NOT EXISTS last_error_time DateTime DEFAULT toDateTime('1970-01-01 00:00:00')",
]

def apply_migration():
    print("=" * 60)
    print("Применение миграции для dsp_registry")
    print(f"Всего команд: {len(ALTER_COMMANDS)}")
    print("=" * 60)

    success_count = 0
    error_count = 0

    for i, cmd in enumerate(ALTER_COMMANDS, 1):
        try:
            response = requests.post(
                CLICKHOUSE_URL,
                auth=(CLICKHOUSE_USER, CLICKHOUSE_PASSWORD),
                data=cmd,
                verify=False,
                timeout=30
            )

            if response.status_code == 200:
                print(f"✅ [{i}/{len(ALTER_COMMANDS)}] OK")
                success_count += 1
            else:
                print(f"❌ [{i}/{len(ALTER_COMMANDS)}] Ошибка: {response.text}")
                error_count += 1
        except Exception as e:
            print(f"❌ [{i}/{len(ALTER_COMMANDS)}] Исключение: {e}")
            error_count += 1

    print("\n" + "=" * 60)
    print(f"✅ Успешно: {success_count}")
    print(f"❌ Ошибок: {error_count}")
    print("=" * 60)

    return error_count == 0

if __name__ == '__main__':
    try:
        success = apply_migration()
        sys.exit(0 if success else 1)
    except Exception as e:
        print(f"\n❌ Критическая ошибка: {e}")
        sys.exit(1)
