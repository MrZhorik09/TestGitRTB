#!/usr/bin/env python3
"""
DSP Manager API - Динамический менеджер DSP конфигураций
Позволяет загружать YAML файлы через веб-интерфейс и автоматически синхронизировать в ClickHouse
"""

from flask import Flask, request, jsonify, render_template_string
from flask_cors import CORS
import yaml
import requests
import os
from datetime import datetime
from pathlib import Path
import json

app = Flask(__name__)
CORS(app)

# Конфигурация ClickHouse
CLICKHOUSE_URL = "https://c-c9q6hhq1nmkdkquusg49.rw.mdb.yandexcloud.net:8443"
CLICKHOUSE_USER = "admin"
CLICKHOUSE_PASSWORD = "12345678"
CLICKHOUSE_DB = "rtb"

# Директория для хранения конфигов
DSP_CONFIGS_DIR = Path("dsp-configs")
DSP_CONFIGS_DIR.mkdir(exist_ok=True)

# HTML шаблон веб-интерфейса
HTML_TEMPLATE = """
<!DOCTYPE html>
<html lang="ru">
<head>
    <meta charset="UTF-8">
    <meta name="viewport" content="width=device-width, initial-scale=1.0">
    <title>DSP Manager - motex-rtb.ru</title>
    <style>
        * {
            margin: 0;
            padding: 0;
            box-sizing: border-box;
        }

        body {
            font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Oxygen, Ubuntu, Cantarell, sans-serif;
            background: linear-gradient(135deg, #667eea 0%, #764ba2 100%);
            min-height: 100vh;
            padding: 20px;
        }

        .container {
            max-width: 1200px;
            margin: 0 auto;
        }

        .header {
            background: white;
            border-radius: 10px;
            padding: 30px;
            margin-bottom: 20px;
            box-shadow: 0 10px 30px rgba(0,0,0,0.2);
        }

        h1 {
            color: #667eea;
            font-size: 2.5em;
            margin-bottom: 10px;
        }

        .subtitle {
            color: #666;
            font-size: 1.1em;
        }

        .card {
            background: white;
            border-radius: 10px;
            padding: 30px;
            margin-bottom: 20px;
            box-shadow: 0 10px 30px rgba(0,0,0,0.2);
        }

        .upload-area {
            border: 3px dashed #667eea;
            border-radius: 10px;
            padding: 40px;
            text-align: center;
            cursor: pointer;
            transition: all 0.3s;
            margin-bottom: 20px;
        }

        .upload-area:hover {
            background: #f8f9ff;
            border-color: #764ba2;
        }

        .upload-area.dragover {
            background: #e8ebff;
            border-color: #667eea;
        }

        .upload-icon {
            font-size: 4em;
            color: #667eea;
            margin-bottom: 10px;
        }

        input[type="file"] {
            display: none;
        }

        .btn {
            background: linear-gradient(135deg, #667eea 0%, #764ba2 100%);
            color: white;
            border: none;
            padding: 12px 30px;
            border-radius: 5px;
            font-size: 1.1em;
            cursor: pointer;
            transition: transform 0.2s;
            margin: 5px;
        }

        .btn:hover {
            transform: translateY(-2px);
            box-shadow: 0 5px 15px rgba(102, 126, 234, 0.4);
        }

        .btn:disabled {
            opacity: 0.6;
            cursor: not-allowed;
        }

        .dsp-list {
            margin-top: 20px;
        }

        .dsp-item {
            background: #f8f9fa;
            padding: 15px;
            margin-bottom: 10px;
            border-radius: 5px;
            border-left: 4px solid #667eea;
            display: flex;
            justify-content: space-between;
            align-items: center;
        }

        .dsp-info {
            flex-grow: 1;
        }

        .dsp-name {
            font-weight: bold;
            font-size: 1.2em;
            color: #333;
        }

        .dsp-details {
            color: #666;
            font-size: 0.9em;
            margin-top: 5px;
        }

        .badge {
            display: inline-block;
            padding: 3px 8px;
            border-radius: 3px;
            font-size: 0.8em;
            margin-right: 5px;
        }

        .badge-success {
            background: #28a745;
            color: white;
        }

        .badge-warning {
            background: #ffc107;
            color: #333;
        }

        .badge-info {
            background: #17a2b8;
            color: white;
        }

        .stats {
            display: grid;
            grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
            gap: 20px;
            margin-bottom: 20px;
        }

        .stat-card {
            background: linear-gradient(135deg, #667eea 0%, #764ba2 100%);
            color: white;
            padding: 20px;
            border-radius: 10px;
            text-align: center;
        }

        .stat-value {
            font-size: 2.5em;
            font-weight: bold;
            margin-bottom: 5px;
        }

        .stat-label {
            font-size: 1em;
            opacity: 0.9;
        }

        .message {
            padding: 15px;
            border-radius: 5px;
            margin-bottom: 20px;
        }

        .message-success {
            background: #d4edda;
            border: 1px solid #c3e6cb;
            color: #155724;
        }

        .message-error {
            background: #f8d7da;
            border: 1px solid #f5c6cb;
            color: #721c24;
        }

        .message-info {
            background: #d1ecf1;
            border: 1px solid #bee5eb;
            color: #0c5460;
        }

        .loading {
            display: none;
            text-align: center;
            padding: 20px;
        }

        .spinner {
            border: 4px solid #f3f3f3;
            border-top: 4px solid #667eea;
            border-radius: 50%;
            width: 40px;
            height: 40px;
            animation: spin 1s linear infinite;
            margin: 0 auto;
        }

        @keyframes spin {
            0% { transform: rotate(0deg); }
            100% { transform: rotate(360deg); }
        }

        .yaml-preview {
            background: #2d2d2d;
            color: #f8f8f2;
            padding: 20px;
            border-radius: 5px;
            overflow-x: auto;
            font-family: 'Courier New', monospace;
            font-size: 0.9em;
            max-height: 400px;
            margin-top: 10px;
        }
    </style>
</head>
<body>
    <div class="container">
        <div class="header">
            <h1>🚀 DSP Manager</h1>
            <p class="subtitle">Динамический менеджер DSP конфигураций для motex-rtb.ru</p>
        </div>

        <div class="stats" id="stats">
            <div class="stat-card">
                <div class="stat-value" id="totalDSPs">-</div>
                <div class="stat-label">Всего DSP</div>
            </div>
            <div class="stat-card">
                <div class="stat-value" id="activeDSPs">-</div>
                <div class="stat-label">Активных</div>
            </div>
            <div class="stat-card">
                <div class="stat-value" id="totalRevenue">-</div>
                <div class="stat-label">Avg Revenue Share</div>
            </div>
        </div>

        <div class="card">
            <h2>📤 Загрузить новый DSP конфиг</h2>
            <div class="upload-area" id="uploadArea">
                <div class="upload-icon">📁</div>
                <h3>Перетащите YAML файл сюда</h3>
                <p>или нажмите для выбора файла</p>
                <input type="file" id="fileInput" accept=".yaml,.yml">
                <button class="btn" onclick="document.getElementById('fileInput').click()">
                    Выбрать файл
                </button>
            </div>

            <div id="message"></div>
            <div class="loading" id="loading">
                <div class="spinner"></div>
                <p>Загрузка и синхронизация...</p>
            </div>

            <div id="yamlPreview"></div>
        </div>

        <div class="card">
            <h2>📋 Текущие DSP конфигурации</h2>
            <button class="btn" onclick="loadDSPs()">🔄 Обновить список</button>
            <button class="btn" onclick="syncAll()">⚡ Синхронизировать все</button>
            <div class="dsp-list" id="dspList">
                <p>Загрузка...</p>
            </div>
        </div>
    </div>

    <script>
        // Drag & Drop
        const uploadArea = document.getElementById('uploadArea');
        const fileInput = document.getElementById('fileInput');

        uploadArea.addEventListener('dragover', (e) => {
            e.preventDefault();
            uploadArea.classList.add('dragover');
        });

        uploadArea.addEventListener('dragleave', () => {
            uploadArea.classList.remove('dragover');
        });

        uploadArea.addEventListener('drop', (e) => {
            e.preventDefault();
            uploadArea.classList.remove('dragover');
            const files = e.dataTransfer.files;
            if (files.length > 0) {
                handleFile(files[0]);
            }
        });

        fileInput.addEventListener('change', (e) => {
            if (e.target.files.length > 0) {
                handleFile(e.target.files[0]);
            }
        });

        function handleFile(file) {
            if (!file.name.match(/\.(yaml|yml)$/)) {
                showMessage('Пожалуйста, выберите YAML файл', 'error');
                return;
            }

            const reader = new FileReader();
            reader.onload = (e) => {
                const content = e.target.result;
                uploadYAML(file.name, content);
            };
            reader.readAsText(file);
        }

        function uploadYAML(filename, content) {
            document.getElementById('loading').style.display = 'block';
            document.getElementById('message').innerHTML = '';

            fetch('/api/upload', {
                method: 'POST',
                headers: {
                    'Content-Type': 'application/json',
                },
                body: JSON.stringify({
                    filename: filename,
                    content: content
                })
            })
            .then(response => response.json())
            .then(data => {
                document.getElementById('loading').style.display = 'none';
                if (data.success) {
                    showMessage(
                        `✅ Успешно загружено! DSP: ${data.dsp_count}, Синхронизировано: ${data.synced}`,
                        'success'
                    );
                    loadDSPs();
                    loadStats();
                } else {
                    showMessage(`❌ Ошибка: ${data.error}`, 'error');
                }
            })
            .catch(error => {
                document.getElementById('loading').style.display = 'none';
                showMessage(`❌ Ошибка: ${error}`, 'error');
            });
        }

        function loadDSPs() {
            fetch('/api/dsps')
                .then(response => response.json())
                .then(data => {
                    const list = document.getElementById('dspList');
                    if (data.dsps.length === 0) {
                        list.innerHTML = '<p>Нет DSP конфигураций</p>';
                        return;
                    }

                    list.innerHTML = data.dsps.map(dsp => `
                        <div class="dsp-item">
                            <div class="dsp-info">
                                <div class="dsp-name">${dsp.name}</div>
                                <div class="dsp-details">
                                    <span class="badge badge-success">Priority: ${dsp.priority}</span>
                                    <span class="badge badge-info">QPS: ${dsp.qps}</span>
                                    <span class="badge badge-warning">${dsp.currency}</span>
                                    Revenue: ${(dsp.revenue_share * 100).toFixed(0)}%
                                </div>
                            </div>
                        </div>
                    `).join('');
                });
        }

        function loadStats() {
            fetch('/api/stats')
                .then(response => response.json())
                .then(data => {
                    document.getElementById('totalDSPs').textContent = data.total;
                    document.getElementById('activeDSPs').textContent = data.active;
                    document.getElementById('totalRevenue').textContent =
                        (data.avg_revenue * 100).toFixed(1) + '%';
                });
        }

        function syncAll() {
            document.getElementById('loading').style.display = 'block';
            fetch('/api/sync-all', { method: 'POST' })
                .then(response => response.json())
                .then(data => {
                    document.getElementById('loading').style.display = 'none';
                    if (data.success) {
                        showMessage(
                            `✅ Синхронизировано ${data.synced} DSP конфигураций`,
                            'success'
                        );
                        loadStats();
                    } else {
                        showMessage(`❌ Ошибка: ${data.error}`, 'error');
                    }
                })
                .catch(error => {
                    document.getElementById('loading').style.display = 'none';
                    showMessage(`❌ Ошибка: ${error}`, 'error');
                });
        }

        function showMessage(text, type) {
            const messageDiv = document.getElementById('message');
            messageDiv.className = `message message-${type}`;
            messageDiv.textContent = text;
            setTimeout(() => {
                messageDiv.innerHTML = '';
            }, 5000);
        }

        // Загрузка при старте
        loadDSPs();
        loadStats();

        // Автообновление каждые 30 секунд
        setInterval(() => {
            loadDSPs();
            loadStats();
        }, 30000);
    </script>
</body>
</html>
"""

# Вспомогательные функции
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
    return str(s).replace("'", "\\'").replace("\\", "\\\\")[:1000]

def safe_get(d, keys, default=''):
    """Безопасное получение вложенных значений"""
    for key in keys if isinstance(keys, list) else [keys]:
        if isinstance(d, dict):
            d = d.get(key, default)
        else:
            return default
    return d

def sync_dsp_to_clickhouse(dsp_config):
    """Синхронизация одного DSP в ClickHouse"""
    # Базовые поля
    id_val = escape_string(dsp_config.get('id', ''))
    name = escape_string(dsp_config.get('name', ''))
    endpoint = escape_string(dsp_config.get('endpoint', ''))
    timeout_ms = dsp_config.get('timeout_ms', 100)
    status = escape_string(dsp_config.get('status', 'active'))
    priority = dsp_config.get('priority', 50)
    qps = dsp_config.get('qps', 1000)
    tags = format_array(dsp_config.get('tags', []))
    description = escape_string(dsp_config.get('description', ''))

    # Аутентификация
    auth = dsp_config.get('auth', {})
    api_key = escape_string(auth.get('api_key', ''))
    auth_token = escape_string(auth.get('auth_token', ''))
    secret = escape_string(auth.get('secret', ''))
    auth_type = escape_string(auth.get('auth_type', 'none'))

    # География
    geo = dsp_config.get('geo_targeting', {})
    allowed_countries = format_array(geo.get('allowed_countries', []))
    blocked_countries = format_array(geo.get('blocked_countries', []))
    allowed_regions = format_array(geo.get('allowed_regions', []))
    device_types = format_array(geo.get('device_types', ['desktop', 'mobile']))
    connection_types = format_array(geo.get('connection_types', ['wifi', 'cellular']))

    # Финансы
    financial = dsp_config.get('financial', {})
    floor_price = financial.get('floor_price', 0.01)
    revenue_share = financial.get('revenue_share', 0.70)
    currency = escape_string(financial.get('currency', 'USD'))
    payment_terms = escape_string(financial.get('payment_terms', 'net30'))
    billing_type = escape_string(financial.get('billing_type', 'cpm'))

    # Лимиты
    limits = dsp_config.get('limits', {})
    daily_budget = limits.get('daily_budget', 0.0)
    max_qps = limits.get('max_qps', 1000)
    max_concurrent = limits.get('max_concurrent', 100)

    rate_limit = limits.get('rate_limit', {})
    rate_limit_window = rate_limit.get('window_seconds', 60)
    rate_limit_max_req = rate_limit.get('max_requests', 50000)

    retry = limits.get('retry_config', {})
    retry_max = retry.get('max_retries', 3)
    retry_delay = retry.get('retry_delay_ms', 100)
    retry_backoff = retry.get('backoff_multiplier', 2.0)

    # Дополнительные настройки
    advanced = dsp_config.get('advanced', {})
    support_video = 1 if advanced.get('support_video', True) else 0
    support_native = 1 if advanced.get('support_native', True) else 0
    support_banner = 1 if advanced.get('support_banner', True) else 0
    min_bid = advanced.get('min_bid', 0.01)
    max_bid = advanced.get('max_bid', 100.0)
    use_compression = 1 if advanced.get('use_compression', True) else 0
    connection_pool_size = advanced.get('connection_pool_size', 50)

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
    VALUES (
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
    )
    """

    response = requests.post(
        CLICKHOUSE_URL,
        auth=(CLICKHOUSE_USER, CLICKHOUSE_PASSWORD),
        data=query,
        verify=False,
        timeout=30
    )

    return response.status_code == 200

# API Endpoints
@app.route('/')
def index():
    """Главная страница"""
    return render_template_string(HTML_TEMPLATE)

@app.route('/api/upload', methods=['POST'])
def upload_dsp_config():
    """Загрузка нового DSP конфига"""
    try:
        data = request.json
        filename = data.get('filename')
        content = data.get('content')

        # Парсинг YAML
        dsp_data = yaml.safe_load(content)

        # Сохранение файла
        filepath = DSP_CONFIGS_DIR / filename
        with open(filepath, 'w', encoding='utf-8') as f:
            f.write(content)

        # Извлечение DSP конфигураций
        dsps = []
        if 'dsps' in dsp_data:
            dsps = dsp_data['dsps']
        elif 'id' in dsp_data:
            dsps = [dsp_data]

        # Синхронизация в ClickHouse
        synced = 0
        for dsp in dsps:
            if sync_dsp_to_clickhouse(dsp):
                synced += 1

        return jsonify({
            'success': True,
            'dsp_count': len(dsps),
            'synced': synced,
            'filename': filename
        })

    except Exception as e:
        return jsonify({
            'success': False,
            'error': str(e)
        }), 400

@app.route('/api/dsps', methods=['GET'])
def get_dsps():
    """Получение списка DSP"""
    try:
        query = """
        SELECT name, priority, qps, revenue_share, currency, status
        FROM rtb.dsp_registry
        ORDER BY priority DESC
        LIMIT 100
        FORMAT JSON
        """

        response = requests.post(
            CLICKHOUSE_URL,
            auth=(CLICKHOUSE_USER, CLICKHOUSE_PASSWORD),
            data=query,
            verify=False
        )

        data = response.json()
        return jsonify({
            'dsps': data.get('data', [])
        })

    except Exception as e:
        return jsonify({'dsps': [], 'error': str(e)})

@app.route('/api/stats', methods=['GET'])
def get_stats():
    """Получение статистики"""
    try:
        query = """
        SELECT
            count() as total,
            countIf(status = 'active') as active,
            avg(revenue_share) as avg_revenue
        FROM rtb.dsp_registry
        FORMAT JSON
        """

        response = requests.post(
            CLICKHOUSE_URL,
            auth=(CLICKHOUSE_USER, CLICKHOUSE_PASSWORD),
            data=query,
            verify=False
        )

        data = response.json()
        stats = data.get('data', [{}])[0]

        return jsonify({
            'total': stats.get('total', 0),
            'active': stats.get('active', 0),
            'avg_revenue': stats.get('avg_revenue', 0)
        })

    except Exception as e:
        return jsonify({'total': 0, 'active': 0, 'avg_revenue': 0})

@app.route('/api/sync-all', methods=['POST'])
def sync_all():
    """Синхронизация всех конфигов"""
    try:
        synced = 0
        for yaml_file in DSP_CONFIGS_DIR.glob("*.yaml"):
            with open(yaml_file, 'r', encoding='utf-8') as f:
                data = yaml.safe_load(f)
                dsps = data.get('dsps', [data] if 'id' in data else [])
                for dsp in dsps:
                    if sync_dsp_to_clickhouse(dsp):
                        synced += 1

        return jsonify({
            'success': True,
            'synced': synced
        })

    except Exception as e:
        return jsonify({
            'success': False,
            'error': str(e)
        }), 400

if __name__ == '__main__':
    print("=" * 60)
    print("🚀 DSP Manager API запущен!")
    print("📍 URL: http://localhost:5000")
    print("📊 ClickHouse: c-c9q6hhq1nmkdkquusg49.rw.mdb.yandexcloud.net")
    print("=" * 60)
    app.run(host='0.0.0.0', port=5000, debug=True)
