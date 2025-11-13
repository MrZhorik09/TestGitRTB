# DSP Auto-Loading Configuration Directory

## Описание

Эта директория используется для автоматической загрузки DSP конфигураций.

Просто поместите YAML или JSON файл с конфигурацией DSP в эту папку, и он будет автоматически загружен при старте сервера или при периодическом обновлении.

## Поддерживаемые форматы

### 1. YAML - Одиночный DSP

```yaml
id: "dsp-001"
name: "My DSP"
endpoint: "https://dsp.example.com/bid"
timeout_ms: 100
status: "active"
priority: 100
qps: 1000
tags:
  - "premium"
description: "My premium DSP"
```

### 2. YAML - Несколько DSP

```yaml
dsps:
  - id: "dsp-001"
    name: "First DSP"
    endpoint: "https://dsp1.example.com/bid"
    timeout_ms: 100
    status: "active"
    priority: 100
    qps: 1000

  - id: "dsp-002"
    name: "Second DSP"
    endpoint: "https://dsp2.example.com/bid"
    timeout_ms: 120
    status: "active"
    priority: 90
    qps: 2000
```

### 3. JSON - Одиночный DSP

```json
{
  "id": "dsp-001",
  "name": "My DSP",
  "endpoint": "https://dsp.example.com/bid",
  "timeout_ms": 100,
  "status": "active",
  "priority": 100,
  "qps": 1000,
  "tags": ["premium"],
  "description": "My premium DSP"
}
```

### 4. JSON - Несколько DSP

```json
{
  "dsps": [
    {
      "id": "dsp-001",
      "name": "First DSP",
      "endpoint": "https://dsp1.example.com/bid",
      "timeout_ms": 100,
      "status": "active",
      "priority": 100,
      "qps": 1000
    },
    {
      "id": "dsp-002",
      "name": "Second DSP",
      "endpoint": "https://dsp2.example.com/bid",
      "timeout_ms": 120,
      "status": "active",
      "priority": 90,
      "qps": 2000
    }
  ]
}
```

## Поля конфигурации

| Поле | Тип | Обязательное | Описание | Значение по умолчанию |
|------|-----|--------------|----------|------------------------|
| `id` | string | Нет* | Уникальный ID DSP | Генерируется автоматически |
| `name` | string | Да | Название DSP | - |
| `endpoint` | string | Да | URL endpoint для bid requests | - |
| `timeout_ms` | int | Нет | Таймаут в миллисекундах | 100 |
| `status` | string | Нет | Статус: active, paused, disabled | active |
| `priority` | int | Нет | Приоритет (0-100, выше = важнее) | 50 |
| `qps` | int | Нет | Максимум запросов в секунду | 1000 |
| `tags` | array | Нет | Теги для категоризации | [] |
| `description` | string | Нет | Описание DSP | "" |

*Если ID не указан, он будет сгенерирован автоматически на основе имени файла и названия DSP.

## Статусы DSP

- **active** - DSP активен и участвует в аукционах
- **paused** - DSP временно приостановлен (легко включить обратно)
- **disabled** - DSP отключен администратором

## Примеры использования

### Быстрое добавление DSP

1. Создайте файл `my-dsp.yaml`:
```yaml
name: "My New DSP"
endpoint: "https://my-dsp.com/bid"
```

2. Положите его в папку `dsp-configs/`
3. DSP автоматически загрузится при следующем старте или обновлении

### Массовое добавление DSP

1. Создайте файл `all-dsps.yaml` со списком:
```yaml
dsps:
  - name: "DSP 1"
    endpoint: "https://dsp1.com/bid"
  - name: "DSP 2"
    endpoint: "https://dsp2.com/bid"
  - name: "DSP 3"
    endpoint: "https://dsp3.com/bid"
```

2. Все DSP будут загружены сразу

### Обновление конфигурации

1. Отредактируйте существующий файл
2. Изменения применятся при следующем обновлении
3. DSP с таким же ID будет обновлён

## Автоматическое обновление

Если в конфигурации включено автообновление (`dsp_auto_reload_interval`), директория будет проверяться периодически на изменения:

```yaml
# config.yaml
dsp:
  dsp_configs_dir: "./dsp-configs"
  dsp_auto_reload_interval: "5m"  # Проверять каждые 5 минут
```

## Важные замечания

1. **Уникальность ID**: Если вы укажете ID вручную, убедитесь что он уникален
2. **Обязательные поля**: `name` и `endpoint` обязательны
3. **Формат URL**: endpoint должен быть валидным URL (http:// или https://)
4. **Приоритет**: Более высокий приоритет означает предпочтение при равных ставках
5. **QPS**: Установите реалистичный лимит QPS для каждого DSP

## Проверка загрузки

После загрузки DSP, проверьте их через:

### Web UI
```
http://localhost:8080/admin/ui
```

### API
```bash
curl http://localhost:8080/admin/dsp/list
```

### Логи
Проверьте логи сервера на сообщения:
```
Loading DSPs from file: dsp-configs/my-dsp.yaml
Imported 1 DSPs from dsp-configs/my-dsp.yaml
```

## Примеры файлов

В этой директории находятся примеры:
- `example-dsp.yaml` - одиночный DSP в YAML
- `example-multiple.yaml` - несколько DSP в YAML
- `example-dsp.json` - одиночный DSP в JSON
- `example-multiple.json` - несколько DSP в JSON

**Удалите или переименуйте эти примеры перед добавлением реальных DSP!**

## Troubleshooting

### DSP не загружается

1. Проверьте формат файла (валидный YAML/JSON)
2. Убедитесь что поля `name` и `endpoint` заполнены
3. Проверьте логи сервера на ошибки
4. Проверьте права доступа к файлу

### DSP дублируется

Если у DSP одинаковые ID, старый будет обновлён. Для создания нового DSP используйте уникальный ID.

### Изменения не применяются

1. Убедитесь что автообновление включено в config.yaml
2. Проверьте интервал обновления
3. Или перезапустите сервер вручную

## Интеграция с CI/CD

Вы можете автоматизировать добавление DSP через CI/CD:

```bash
# Пример скрипта деплоя
cat > dsp-configs/new-dsp.yaml <<EOF
name: "Auto DSP"
endpoint: "https://auto-dsp.com/bid"
status: "active"
priority: 80
EOF

# Сервер автоматически подхватит изменения
```

## Безопасность

1. Не коммитьте конфиденциальные endpoint URL в публичные репозитории
2. Используйте переменные окружения для чувствительных данных
3. Ограничьте доступ к директории `dsp-configs/` на production серверах
