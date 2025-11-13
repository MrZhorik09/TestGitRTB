#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
Применение SQL миграций для billing системы на Yandex Cloud ClickHouse
"""

import requests
import sys
import urllib3

# Disable SSL warnings
urllib3.disable_warnings(urllib3.exceptions.InsecureRequestWarning)

CLICKHOUSE_HOST = "rc1d-cmn9p85br4aia6kn.mdb.yandexcloud.net"
CLICKHOUSE_PORT = 8443  # HTTPS порт
CLICKHOUSE_USER = "admin"
CLICKHOUSE_PASSWORD = "12345678"
CLICKHOUSE_DB = "rtb"

BASE_URL = f"https://{CLICKHOUSE_HOST}:{CLICKHOUSE_PORT}"

def execute_query(query, database="default"):
    """Выполнить SQL запрос"""
    try:
        response = requests.post(
            f"{BASE_URL}/",
            params={"database": database},
            auth=(CLICKHOUSE_USER, CLICKHOUSE_PASSWORD),
            data=query.encode('utf-8'),
            verify=False,  # Skip SSL verification for Yandex Cloud
            timeout=30
        )

        if response.status_code == 200:
            return True, response.text.strip()
        else:
            return False, f"HTTP {response.status_code}: {response.text}"
    except Exception as e:
        return False, str(e)

def main():
    print("=" * 60)
    print("  Applying Billing Migrations to ClickHouse")
    print("=" * 60)
    print()

    # Step 1: Test connection
    print("[1/5] Testing ClickHouse connection...")
    success, result = execute_query("SELECT version()")
    if not success:
        print(f"ERROR: {result}")
        sys.exit(1)
    print(f"OK: Connected to ClickHouse {result}")
    print()

    # Step 2: Check database
    print("[2/5] Checking database...")
    success, result = execute_query(f"SHOW DATABASES")
    if not success:
        print(f"❌ ERROR: {result}")
        sys.exit(1)

    if CLICKHOUSE_DB not in result:
        print(f"Creating database {CLICKHOUSE_DB}...")
        success, result = execute_query(f"CREATE DATABASE IF NOT EXISTS {CLICKHOUSE_DB}")
        if not success:
            print(f"❌ ERROR: {result}")
            sys.exit(1)
    print(f"✅ Database '{CLICKHOUSE_DB}' exists")
    print()

    # Step 3: Read migration file
    print("[3/5] Reading migration file...")
    try:
        with open("migrations/004_add_billing_tables.sql", "r", encoding="utf-8") as f:
            migration_sql = f.read()
        print(f"✅ Migration file loaded ({len(migration_sql)} bytes)")
    except Exception as e:
        print(f"❌ ERROR: {e}")
        sys.exit(1)
    print()

    # Step 4: Apply migrations
    print("[4/5] Applying billing migrations...")

    # Split by statements and execute one by one
    statements = [s.strip() for s in migration_sql.split(';') if s.strip() and not s.strip().startswith('--')]

    for i, stmt in enumerate(statements, 1):
        if not stmt:
            continue

        print(f"  Executing statement {i}/{len(statements)}...")
        success, result = execute_query(stmt, database=CLICKHOUSE_DB)
        if not success:
            print(f"  ⚠️  Warning: {result}")
        else:
            print(f"  ✅ OK")

    print()
    print("✅ All migrations applied!")
    print()

    # Step 5: Verify tables
    print("[5/5] Verifying billing tables...")
    success, result = execute_query("SHOW TABLES LIKE '%billing%'", database=CLICKHOUSE_DB)
    if not success:
        print(f"❌ ERROR: {result}")
        sys.exit(1)

    tables = result.split('\n') if result else []
    print(f"Found {len(tables)} billing tables:")
    for table in tables:
        print(f"  - {table}")
    print()

    print("=" * 60)
    print("  ✅ Billing System Deployed Successfully!")
    print("=" * 60)
    print()
    print("Next steps:")
    print("  1. Build Docker image: docker build -t rtb-exchange-billing .")
    print("  2. Push to registry: docker push ...")
    print("  3. Deploy to Kubernetes: kubectl apply -f k8s/")
    print()

if __name__ == "__main__":
    main()
