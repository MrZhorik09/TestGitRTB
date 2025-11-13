#!/usr/bin/env python3
"""
Batch синхронизация DSP/SSP для домена motex-rtb.ru
Этот скрипт загружает конфигурации из YAML файлов в ClickHouse батчами
Поддержка расширенных полей: аутентификация, география, финансы, лимиты
"""

import yaml
import requests
import json
from pathlib import Path
from datetime import datetime

# Конфигурация ClickHouse для домена motex
CLICKHOUSE_URL = "https://c-c9q6hhq1nmkdkquusg49.rw.mdb.yandexcloud.net:8443"
CLICKHOUSE_USER = "admin"
CLICKHOUSE_PASSWORD = "12345678"
CLICKHOUSE_DB = "rtb"

BATCH_SIZE = 100  # Размер батча

# Вспомогательные функции
def safe_get(d, keys, default=''):
    """Безопасное получение вложенных значений из dict"""
    for key in keys if isinstance(keys, list) else [keys]:
        if isinstance(d, dict):
            d = d.get(key, default)
        else:
            return default
    return d

def format_array(arr):
    """Форматирование массива для ClickHouse"""
    if not arr:
        return "[]"
    items = [f"'{item}'" for item in arr]
    return f"[{','.join(items)}]"

def escape_string(s):
    """Экранирование строк для SQL"""
    if s is None:
        return ''
    return str(s).replace("'", "\\'").replace("\\", "\\\\")[:1000]  # Лимит 1000 символов

def load_yaml_configs(directory):
    """Загрузка всех YAML конфигов из директории"""
    configs = []
    yaml_dir = Path(directory)

    if not yaml_dir.exists():
        print(f"⚠️  Директория {directory} не найдена")
        return configs

    for yaml_file in yaml_dir.glob("*.yaml"):
        with open(yaml_file, 'r', encoding='utf-8') as f:
            data = yaml.safe_load(f)
            if 'dsps' in data:
                configs.extend(data['dsps'])
            elif 'id' in data:
                configs.append(data)

    return configs

def sync_dsp_batch_to_clickhouse(configs):
    """Синхронизация DSP батча в ClickHouse с расширенными полями"""
    print(f"🔄 Синхронизация {len(configs)} DSP записей...")

    for i in range(0, len(configs), BATCH_SIZE):
        batch = configs[i:i+BATCH_SIZE]

        # Формирование SQL запроса с расширенными полями
        values = []
        for cfg in batch:
            # Базовые поля
            id_val = escape_string(cfg.get('id', ''))
            name = escape_string(cfg.get('name', ''))
            endpoint = escape_string(cfg.get('endpoint', ''))
            timeout_ms = cfg.get('timeout_ms', 100)
            status = escape_string(cfg.get('status', 'active'))
            priority = cfg.get('priority', 50)
            qps = cfg.get('qps', 1000)
            tags = format_array(cfg.get('tags', []))
            description = escape_string(cfg.get('description', ''))

            # Аутентификация
            auth = cfg.get('auth', {})
            api_key = escape_string(auth.get('api_key', ''))
            auth_token = escape_string(auth.get('auth_token', ''))
            secret = escape_string(auth.get('secret', ''))
            auth_type = escape_string(auth.get('auth_type', 'none'))

            # География
            geo = cfg.get('geo_targeting', {})
            allowed_countries = format_array(geo.get('allowed_countries', []))
            blocked_countries = format_array(geo.get('blocked_countries', []))
            allowed_regions = format_array(geo.get('allowed_regions', []))
            device_types = format_array(geo.get('device_types', ['desktop', 'mobile']))
            connection_types = format_array(geo.get('connection_types', ['wifi', 'cellular']))

            # Финансы
            financial = cfg.get('financial', {})
            floor_price = financial.get('floor_price', 0.01)
            revenue_share = financial.get('revenue_share', 0.70)
            currency = escape_string(financial.get('currency', 'USD'))
            payment_terms = escape_string(financial.get('payment_terms', 'net30'))
            billing_type = escape_string(financial.get('billing_type', 'cpm'))

            # Лимиты
            limits = cfg.get('limits', {})
            daily_budget = limits.get('daily_budget', 0.0)
            max_qps = limits.get('max_qps', 1000)
            max_concurrent = limits.get('max_concurrent', 100)

            # Rate limit
            rate_limit = limits.get('rate_limit', {})
            rate_limit_window = rate_limit.get('window_seconds', 60)
            rate_limit_max_req = rate_limit.get('max_requests', 50000)

            # Retry config
            retry = limits.get('retry_config', {})
            retry_max = retry.get('max_retries', 3)
            retry_delay = retry.get('retry_delay_ms', 100)
            retry_backoff = retry.get('backoff_multiplier', 2.0)

            # Дополнительные настройки
            advanced = cfg.get('advanced', {})
            support_video = 1 if advanced.get('support_video', True) else 0
            support_native = 1 if advanced.get('support_native', True) else 0
            support_banner = 1 if advanced.get('support_banner', True) else 0
            min_bid = advanced.get('min_bid', 0.01)
            max_bid = advanced.get('max_bid', 100.0)
            use_compression = 1 if advanced.get('use_compression', True) else 0
            connection_pool_size = advanced.get('connection_pool_size', 50)

            values.append(f"""(
                '{id_val}', '{name}', '{endpoint}', {timeout_ms}, '{status}', {priority}, {qps},
                now(), now(), {tags}, '{description}',
                '{api_key}', '{auth_token}', '{secret}', '{auth_type}',
                {allowed_countries}, {blocked_countries}, {allowed_regions}, {device_types}, {connection_types},
                {floor_price}, {revenue_share}, '{currency}', '{payment_terms}', '{billing_type}',
                {daily_budget}, {max_qps}, {max_concurrent},
                {rate_limit_window}, {rate_limit_max_req},
                {retry_max}, {retry_delay}, {retry_backoff},
                {support_video}, {support_native}, {support_banner}, {min_bid}, {max_bid},
                {use_compression}, {connection_pool_size},
                now(), 0, 0, 0.0, 0.0, 0, 0, '', toDateTime('1970-01-01 00:00:00')
            )""")

        query = f"""
        INSERT INTO {CLICKHOUSE_DB}.dsp_registry
        (id, name, endpoint, timeout_ms, status, priority, qps, created_at, updated_at, tags, description,
         api_key, auth_token, secret, auth_type,
         allowed_countries, blocked_countries, allowed_regions, device_types, connection_types,
         floor_price, revenue_share, currency, payment_terms, billing_type,
         daily_budget, max_qps, max_concurrent,
         rate_limit_window_seconds, rate_limit_max_requests,
         retry_max_retries, retry_delay_ms, retry_backoff_multiplier,
         support_video, support_native, support_banner, min_bid, max_bid, use_compression, connection_pool_size,
         last_bid_time, total_requests, total_wins, total_revenue, win_rate, avg_response_time_ms, error_count, last_error, last_error_time)
        VALUES {','.join(values)}
        """

        # Отправка в ClickHouse
        try:
            response = requests.post(
                CLICKHOUSE_URL,
                auth=(CLICKHOUSE_USER, CLICKHOUSE_PASSWORD),
                data=query,
                verify=False,
                timeout=30
            )

            if response.status_code == 200:
                print(f"✅ DSP Батч {i//BATCH_SIZE + 1}: {len(batch)} записей синхронизировано")
            else:
                print(f"❌ Ошибка DSP батча {i//BATCH_SIZE + 1}: {response.text}")
        except Exception as e:
            print(f"❌ Исключение при синхронизации DSP батча {i//BATCH_SIZE + 1}: {e}")

def sync_ssp_batch_to_clickhouse(configs):
    """Синхронизация SSP батча в ClickHouse с расширенными полями"""
    print(f"🔄 Синхронизация {len(configs)} SSP записей...")

    for i in range(0, len(configs), BATCH_SIZE):
        batch = configs[i:i+BATCH_SIZE]

        values = []
        for cfg in batch:
            # Базовые поля
            id_val = escape_string(cfg.get('id', ''))
            name = escape_string(cfg.get('name', ''))
            domain = escape_string(cfg.get('domain', ''))
            api_key = escape_string(cfg.get('api_key', ''))
            revenue_share = cfg.get('revenue_share', 0.70)
            status = escape_string(cfg.get('status', 'active'))
            priority = cfg.get('priority', 50)
            qps = cfg.get('qps', 1000)
            tags = format_array(cfg.get('tags', []))
            description = escape_string(cfg.get('description', ''))
            contact_email = escape_string(cfg.get('contact_email', ''))
            contact_phone = escape_string(cfg.get('contact_phone', ''))

            # Дополнительная аутентификация
            auth_token = escape_string(cfg.get('auth_token', ''))
            secret = escape_string(cfg.get('secret', ''))
            auth_type = escape_string(cfg.get('auth_type', 'api_key'))

            # География
            allowed_countries = format_array(cfg.get('allowed_countries', []))
            blocked_countries = format_array(cfg.get('blocked_countries', []))
            allowed_regions = format_array(cfg.get('allowed_regions', []))
            traffic_types = format_array(cfg.get('traffic_types', ['desktop', 'mobile']))

            # Финансы
            floor_price = cfg.get('floor_price', 0.01)
            currency = escape_string(cfg.get('currency', 'USD'))
            payment_terms = escape_string(cfg.get('payment_terms', 'net30'))
            billing_type = escape_string(cfg.get('billing_type', 'cpm'))

            # Лимиты
            daily_budget = cfg.get('daily_budget', 0.0)
            max_qps = cfg.get('max_qps', 1000)
            max_concurrent = cfg.get('max_concurrent', 100)

            # Качество
            min_viewability = cfg.get('min_viewability', 0.5)
            antifraud_level = escape_string(cfg.get('antifraud_level', 'medium'))
            allow_popunders = 1 if cfg.get('allow_popunders', False) else 0
            allow_adult = 1 if cfg.get('allow_adult_content', False) else 0

            values.append(f"""(
                '{id_val}', '{name}', '{domain}', '{api_key}', {revenue_share}, '{status}', {priority}, {qps},
                now(), now(), {tags}, '{description}', '{contact_email}', '{contact_phone}',
                '{auth_token}', '{secret}', '{auth_type}',
                {allowed_countries}, {blocked_countries}, {allowed_regions}, {traffic_types},
                {floor_price}, '{currency}', '{payment_terms}', '{billing_type}',
                {daily_budget}, {max_qps}, {max_concurrent},
                {min_viewability}, '{antifraud_level}', {allow_popunders}, {allow_adult},
                now(), 0, 0, 0.0, 0.0, 0.0, 0, '', toDateTime('1970-01-01 00:00:00')
            )""")

        query = f"""
        INSERT INTO {CLICKHOUSE_DB}.ssp_registry
        (id, name, domain, api_key, revenue_share, status, priority, qps, created_at, updated_at,
         tags, description, contact_email, contact_phone,
         auth_token, secret, auth_type,
         allowed_countries, blocked_countries, allowed_regions, traffic_types,
         floor_price, currency, payment_terms, billing_type,
         daily_budget, max_qps, max_concurrent,
         min_viewability, antifraud_level, allow_popunders, allow_adult_content,
         last_request_time, total_requests, total_impressions, total_revenue, fill_rate, avg_cpm, blocked_requests, last_block_reason, last_block_time)
        VALUES {','.join(values)}
        """

        try:
            response = requests.post(
                CLICKHOUSE_URL,
                auth=(CLICKHOUSE_USER, CLICKHOUSE_PASSWORD),
                data=query,
                verify=False,
                timeout=30
            )

            if response.status_code == 200:
                print(f"✅ SSP Батч {i//BATCH_SIZE + 1}: {len(batch)} записей синхронизировано")
            else:
                print(f"❌ Ошибка SSP батча {i//BATCH_SIZE + 1}: {response.text}")
        except Exception as e:
            print(f"❌ Исключение при синхронизации SSP батча {i//BATCH_SIZE + 1}: {e}")

def main():
    print("=" * 60)
    print("🚀 Batch синхронизация для домена motex-rtb.ru")
    print("   Расширенная схема с поддержкой:")
    print("   - Аутентификация (API keys, tokens)")
    print("   - География и таргетинг")
    print("   - Финансовые параметры")
    print("   - Лимиты и ограничения")
    print("=" * 60)

    # Синхронизация DSP
    print("\n📦 Загрузка DSP конфигураций...")
    dsp_configs = load_yaml_configs("dsp-configs")
    if dsp_configs:
        print(f"   Найдено {len(dsp_configs)} DSP конфигураций")
        sync_dsp_batch_to_clickhouse(dsp_configs)
    else:
        print("   ⚠️  DSP конфигурации не найдены")

    # Синхронизация SSP
    print("\n📦 Загрузка SSP конфигураций...")
    ssp_configs = load_yaml_configs("ssp-configs")
    if ssp_configs:
        print(f"   Найдено {len(ssp_configs)} SSP конфигураций")
        sync_ssp_batch_to_clickhouse(ssp_configs)
    else:
        print("   ⚠️  SSP конфигурации не найдены")

    print("\n" + "=" * 60)
    print(f"✅ Синхронизация завершена!")
    print(f"   DSP: {len(dsp_configs)} записей")
    print(f"   SSP: {len(ssp_configs)} записей")
    print("\n📊 Проверка данных:")
    print(f"   SELECT COUNT(*) FROM {CLICKHOUSE_DB}.dsp_registry;")
    print(f"   SELECT COUNT(*) FROM {CLICKHOUSE_DB}.ssp_registry;")
    print("=" * 60)

if __name__ == '__main__':
    try:
        main()
    except KeyboardInterrupt:
        print("\n\n⚠️  Прервано пользователем")
    except Exception as e:
        print(f"\n❌ Критическая ошибка: {e}")
        import traceback
        traceback.print_exc()
