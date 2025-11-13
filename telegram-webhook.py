#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
Telegram Webhook для Alertmanager
Получает алерты от Alertmanager и отправляет в Telegram
"""

import sys
import io
sys.stdout = io.TextIOWrapper(sys.stdout.buffer, encoding='utf-8')

from flask import Flask, request, jsonify
import requests
import os
import json
from datetime import datetime

app = Flask(__name__)

# Конфигурация из переменных окружения
TELEGRAM_BOT_TOKEN = os.getenv('TELEGRAM_BOT_TOKEN', '')
TELEGRAM_CHAT_ID = os.getenv('TELEGRAM_CHAT_ID', '')

def send_telegram_message(text):
    """Отправка сообщения в Telegram"""
    if not TELEGRAM_BOT_TOKEN or not TELEGRAM_CHAT_ID:
        print("❌ TELEGRAM_BOT_TOKEN или TELEGRAM_CHAT_ID не установлены", flush=True)
        return False

    url = f"https://api.telegram.org/bot{TELEGRAM_BOT_TOKEN}/sendMessage"
    payload = {
        "chat_id": TELEGRAM_CHAT_ID,
        "text": text,
        "parse_mode": "Markdown"
    }

    try:
        print(f"📤 Отправка в Telegram...", flush=True)
        # Используем data с json.dumps и ensure_ascii=False для правильной кодировки кириллицы
        response = requests.post(
            url,
            data=json.dumps(payload, ensure_ascii=False).encode('utf-8'),
            headers={'Content-Type': 'application/json; charset=utf-8'},
            timeout=10
        )
        if response.status_code == 200:
            print(f"✅ Сообщение отправлено в Telegram", flush=True)
            return True
        else:
            print(f"❌ Ошибка отправки в Telegram: {response.status_code} - {response.text}", flush=True)
            return False
    except Exception as e:
        print(f"❌ Исключение при отправке в Telegram: {e}", flush=True)
        return False

def format_alert_message(alert_data):
    """Форматирование алерта для Telegram"""
    status = alert_data.get('status', 'unknown').upper()

    # Эмодзи в зависимости от статуса
    if status == 'FIRING':
        emoji = '🚨🔥'
    elif status == 'RESOLVED':
        emoji = '✅'
    else:
        emoji = 'ℹ️'

    message_parts = [f"{emoji} *{status}*\n"]

    # Обработка алертов
    alerts = alert_data.get('alerts', [])
    if not alerts:
        return None

    for alert in alerts:
        labels = alert.get('labels', {})
        annotations = alert.get('annotations', {})

        # Название алерта
        alertname = labels.get('alertname', 'Unknown Alert')
        message_parts.append(f"*Alert:* {alertname}")

        # Severity
        severity = labels.get('severity', 'unknown')
        message_parts.append(f"*Severity:* {severity}")

        # Component
        component = labels.get('component', '')
        if component:
            message_parts.append(f"*Component:* {component}")

        # DSP name
        dsp_name = labels.get('dsp_name', '')
        if dsp_name:
            message_parts.append(f"*DSP:* {dsp_name}")

        # Description
        description = annotations.get('description', '')
        if description:
            message_parts.append(f"\n*Description:*\n{description}")

        # Summary
        summary = annotations.get('summary', '')
        if summary:
            message_parts.append(f"\n📝 {summary}")

        # Timestamp
        starts_at = alert.get('startsAt', '')
        if starts_at:
            try:
                dt = datetime.fromisoformat(starts_at.replace('Z', '+00:00'))
                time_str = dt.strftime('%Y-%m-%d %H:%M:%S')
                message_parts.append(f"\n⏰ {time_str}")
            except:
                pass

        message_parts.append("\n" + "─" * 30 + "\n")

    return "\n".join(message_parts)

@app.route('/health', methods=['GET'])
def health():
    """Health check endpoint"""
    return jsonify({"status": "healthy"}), 200

@app.route('/alert', methods=['POST'])
def webhook():
    """Webhook endpoint для получения алертов от Alertmanager"""
    try:
        data = request.get_json()
        print(f"📥 Получен webhook от Alertmanager", flush=True)
        print(f"📄 Данные: {json.dumps(data, indent=2, ensure_ascii=False)}", flush=True)

        # Форматирование сообщения
        message = format_alert_message(data)

        if message:
            # Отправка в Telegram
            success = send_telegram_message(message)
            if success:
                return jsonify({"status": "ok", "message": "Alert sent to Telegram"}), 200
            else:
                return jsonify({"status": "error", "message": "Failed to send to Telegram"}), 500
        else:
            print("⚠️ Не удалось сформировать сообщение из алерта")
            return jsonify({"status": "ok", "message": "No alerts to process"}), 200

    except Exception as e:
        print(f"❌ Ошибка обработки webhook: {e}")
        import traceback
        traceback.print_exc()
        return jsonify({"status": "error", "message": str(e)}), 500

@app.route('/', methods=['GET'])
def index():
    """Главная страница"""
    return """
    <html>
    <head><title>Telegram Webhook для Alertmanager</title></head>
    <body>
        <h1>🔔 Telegram Webhook для Alertmanager</h1>
        <p>Сервис работает и готов принимать алерты!</p>
        <ul>
            <li><b>Bot Token:</b> {"✅ Установлен" if TELEGRAM_BOT_TOKEN else "❌ Не установлен"}</li>
            <li><b>Chat ID:</b> {"✅ Установлен" if TELEGRAM_CHAT_ID else "❌ Не установлен"}</li>
        </ul>
        <h2>Endpoints:</h2>
        <ul>
            <li><code>GET /health</code> - Health check</li>
            <li><code>POST /alert</code> - Webhook для алертов</li>
        </ul>
    </body>
    </html>
    """, 200

if __name__ == '__main__':
    print("🚀 Запуск Telegram Webhook сервиса")
    print(f"📱 Bot Token: {'✅ Установлен' if TELEGRAM_BOT_TOKEN else '❌ Не установлен'}")
    print(f"💬 Chat ID: {TELEGRAM_CHAT_ID if TELEGRAM_CHAT_ID else '❌ Не установлен'}")

    # Запуск Flask сервера
    app.run(host='0.0.0.0', port=8080, debug=False)
