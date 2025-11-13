package dspmanager

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/redis/go-redis/v9"

	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/config"
)

// DSPInfo содержит полную информацию о DSP
type DSPInfo struct {
	ID          string    `json:"id"`           // уникальный ID
	Name        string    `json:"name"`         // имя DSP
	Endpoint    string    `json:"endpoint"`     // URL endpoint
	TimeoutMs   int32     `json:"timeout_ms"`   // таймаут в мс
	Status      string    `json:"status"`       // "active", "paused", "disabled"
	Priority    int32     `json:"priority"`     // приоритет (для сортировки)
	QPS         int32     `json:"qps"`          // максимальный QPS для этого DSP
	CreatedAt   time.Time `json:"created_at"`   // когда добавлен
	UpdatedAt   time.Time `json:"updated_at"`   // когда обновлён
	Tags        []string  `json:"tags"`         // теги для фильтрации
	Description string    `json:"description"`  // описание
}

// DSPManager управляет DSP с hot-reload
type DSPManager struct {
	mu          sync.RWMutex
	dsps        map[string]*DSPInfo // key = ID
	redis       *redis.Client
	clickhouse  driver.Conn
	ctx         context.Context
}

// NewDSPManager создаёт новый менеджер DSP
func NewDSPManager(ctx context.Context, rdb *redis.Client, chAddr, chUser, chPass, chDB string) (*DSPManager, error) {
	mgr := &DSPManager{
		dsps:       make(map[string]*DSPInfo),
		redis:      rdb,
		clickhouse: nil, // может быть nil, если ClickHouse недоступен
		ctx:        ctx,
	}

	// Попытка подключения к ClickHouse (опционально)
	opts := &clickhouse.Options{
		Addr: []string{chAddr},
		Auth: clickhouse.Auth{
			Database: chDB,
			Username: chUser,
			Password: chPass,
		},
		Settings: clickhouse.Settings{
			"max_execution_time": 60,
		},
	}

	// Включаем TLS для Yandex Cloud
	if strings.Contains(chAddr, "mdb.yandexcloud.net") || strings.Contains(chAddr, ":9440") {
		opts.TLS = &tls.Config{
			InsecureSkipVerify: true,
		}
	}

	conn, err := clickhouse.Open(opts)
	if err == nil {
		// Проверка соединения
		if err := conn.Ping(ctx); err == nil {
			// ClickHouse доступен
			mgr.clickhouse = conn

			// Создание таблицы для DSP, если её нет
			query := `
			CREATE TABLE IF NOT EXISTS rtb.dsp_registry (
				id           String,
				name         String,
				endpoint     String,
				timeout_ms   Int32,
				status       String,
				priority     Int32,
				qps          Int32,
				created_at   DateTime,
				updated_at   DateTime,
				tags         Array(String),
				description  String
			) ENGINE = ReplacingMergeTree(updated_at)
			ORDER BY id
			`
			if err := conn.Exec(ctx, query); err != nil {
				fmt.Printf("WARNING: failed to create dsp_registry table: %v\n", err)
			} else {
				// Загружаем DSP из ClickHouse при старте
				if err := mgr.loadFromClickHouse(); err != nil {
					fmt.Printf("WARNING: failed to load DSP from clickhouse: %v\n", err)
				}
			}
		} else {
			conn.Close()
			fmt.Printf("INFO: ClickHouse unavailable, using Redis-only mode for DSP management\n")
		}
	} else {
		fmt.Printf("INFO: ClickHouse connection failed, using Redis-only mode for DSP management\n")
	}

	// Загружаем из Redis (кеш или основное хранилище, если CH недоступен)
	if err := mgr.loadFromRedis(); err != nil {
		// Не критично, просто логируем
		fmt.Printf("WARNING: failed to load DSP from redis: %v\n", err)
	}

	return mgr, nil
}

// loadFromClickHouse загружает все активные DSP из ClickHouse
func (m *DSPManager) loadFromClickHouse() error {
	rows, err := m.clickhouse.Query(m.ctx, `
		SELECT id, name, endpoint, timeout_ms, status, priority, qps, created_at, updated_at, tags, description
		FROM rtb.dsp_registry
		FINAL
		WHERE status != 'deleted'
		ORDER BY priority DESC, name
	`)
	if err != nil {
		return err
	}
	defer rows.Close()

	m.mu.Lock()
	defer m.mu.Unlock()

	count := 0
	for rows.Next() {
		var dsp DSPInfo
		if err := rows.Scan(
			&dsp.ID,
			&dsp.Name,
			&dsp.Endpoint,
			&dsp.TimeoutMs,
			&dsp.Status,
			&dsp.Priority,
			&dsp.QPS,
			&dsp.CreatedAt,
			&dsp.UpdatedAt,
			&dsp.Tags,
			&dsp.Description,
		); err != nil {
			return err
		}
		m.dsps[dsp.ID] = &dsp
		count++
	}

	fmt.Printf("Loaded %d DSP from ClickHouse\n", count)
	return nil
}

// loadFromRedis загружает DSP из Redis (кеш)
func (m *DSPManager) loadFromRedis() error {
	keys, err := m.redis.Keys(m.ctx, "DSP:INFO:*").Result()
	if err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	for _, key := range keys {
		data, err := m.redis.Get(m.ctx, key).Result()
		if err != nil {
			continue
		}

		var dsp DSPInfo
		if err := json.Unmarshal([]byte(data), &dsp); err != nil {
			continue
		}

		// Обновляем только если в Redis более свежая версия
		if existing, ok := m.dsps[dsp.ID]; !ok || dsp.UpdatedAt.After(existing.UpdatedAt) {
			m.dsps[dsp.ID] = &dsp
		}
	}

	return nil
}

// AddDSP добавляет новый DSP
func (m *DSPManager) AddDSP(dsp *DSPInfo) error {
	if dsp.ID == "" {
		return fmt.Errorf("DSP ID is required")
	}
	if dsp.Name == "" {
		return fmt.Errorf("DSP name is required")
	}
	if dsp.Endpoint == "" {
		return fmt.Errorf("DSP endpoint is required")
	}

	// Устанавливаем дефолты
	if dsp.TimeoutMs <= 0 {
		dsp.TimeoutMs = 100
	}
	if dsp.Status == "" {
		dsp.Status = "active"
	}
	if dsp.QPS <= 0 {
		dsp.QPS = 1000
	}

	now := time.Now()
	dsp.CreatedAt = now
	dsp.UpdatedAt = now

	// Сохраняем в ClickHouse (если доступен)
	if m.clickhouse != nil {
		err := m.clickhouse.Exec(m.ctx, `
			INSERT INTO rtb.dsp_registry
			(id, name, endpoint, timeout_ms, status, priority, qps, created_at, updated_at, tags, description)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			dsp.ID,
			dsp.Name,
			dsp.Endpoint,
			dsp.TimeoutMs,
			dsp.Status,
			dsp.Priority,
			dsp.QPS,
			dsp.CreatedAt,
			dsp.UpdatedAt,
			dsp.Tags,
			dsp.Description,
		)
		if err != nil {
			return fmt.Errorf("clickhouse insert: %w", err)
		}
	}

	// Сохраняем в Redis (кеш)
	data, _ := json.Marshal(dsp)
	if err := m.redis.Set(m.ctx, "DSP:INFO:"+dsp.ID, data, 24*time.Hour).Err(); err != nil {
		// Не критично, просто логируем
		fmt.Printf("WARNING: failed to cache DSP in redis: %v\n", err)
	}

	// Обновляем in-memory
	m.mu.Lock()
	m.dsps[dsp.ID] = dsp
	m.mu.Unlock()

	return nil
}

// UpdateDSP обновляет существующий DSP
func (m *DSPManager) UpdateDSP(id string, updates map[string]interface{}) error {
	m.mu.Lock()
	existing, ok := m.dsps[id]
	m.mu.Unlock()

	if !ok {
		return fmt.Errorf("DSP not found: %s", id)
	}

	// Применяем обновления
	if v, ok := updates["name"].(string); ok && v != "" {
		existing.Name = v
	}
	if v, ok := updates["endpoint"].(string); ok && v != "" {
		existing.Endpoint = v
	}
	if v, ok := updates["timeout_ms"].(float64); ok {
		existing.TimeoutMs = int(v)
	}
	if v, ok := updates["status"].(string); ok && v != "" {
		existing.Status = v
	}
	if v, ok := updates["priority"].(float64); ok {
		existing.Priority = int(v)
	}
	if v, ok := updates["qps"].(float64); ok {
		existing.QPS = int(v)
	}
	if v, ok := updates["description"].(string); ok {
		existing.Description = v
	}

	existing.UpdatedAt = time.Now()

	// Сохраняем в ClickHouse (если доступен)
	if m.clickhouse != nil {
		err := m.clickhouse.Exec(m.ctx, `
			INSERT INTO rtb.dsp_registry
			(id, name, endpoint, timeout_ms, status, priority, qps, created_at, updated_at, tags, description)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`,
			existing.ID,
			existing.Name,
			existing.Endpoint,
			existing.TimeoutMs,
			existing.Status,
			existing.Priority,
			existing.QPS,
			existing.CreatedAt,
			existing.UpdatedAt,
			existing.Tags,
			existing.Description,
		)
		if err != nil {
			return fmt.Errorf("clickhouse update: %w", err)
		}
	}

	// Обновляем Redis
	data, _ := json.Marshal(existing)
	m.redis.Set(m.ctx, "DSP:INFO:"+id, data, 24*time.Hour)

	return nil
}

// DeleteDSP удаляет DSP (soft delete - меняет status на "deleted")
func (m *DSPManager) DeleteDSP(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.dsps[id]; !ok {
		return fmt.Errorf("DSP not found: %s", id)
	}

	// Soft delete - обновляем статус (если ClickHouse доступен)
	if m.clickhouse != nil {
		now := time.Now()
		err := m.clickhouse.Exec(m.ctx, `
			INSERT INTO rtb.dsp_registry
			(id, name, endpoint, timeout_ms, status, priority, qps, created_at, updated_at, tags, description)
			SELECT id, name, endpoint, timeout_ms, 'deleted', priority, qps, created_at, ?, tags, description
			FROM rtb.dsp_registry
			WHERE id = ?
			LIMIT 1
		`, now, id)
		if err != nil {
			return fmt.Errorf("clickhouse delete: %w", err)
		}
	}

	// Удаляем из памяти и Redis
	delete(m.dsps, id)
	m.redis.Del(m.ctx, "DSP:INFO:"+id)

	return nil
}

// GetDSP возвращает DSP по ID
func (m *DSPManager) GetDSP(id string) (*DSPInfo, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	dsp, ok := m.dsps[id]
	if !ok {
		return nil, fmt.Errorf("DSP not found: %s", id)
	}

	return dsp, nil
}

// ListDSPs возвращает все активные DSP
func (m *DSPManager) ListDSPs(statusFilter string) []*DSPInfo {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make([]*DSPInfo, 0, len(m.dsps))
	for _, dsp := range m.dsps {
		if statusFilter == "" || dsp.Status == statusFilter {
			result = append(result, dsp)
		}
	}

	return result
}

// GetActiveDSPs возвращает только активные DSP для участия в аукционах
func (m *DSPManager) GetActiveDSPs() []config.DSPConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make([]config.DSPConfig, 0, len(m.dsps))
	for _, dsp := range m.dsps {
		if dsp.Status == "active" {
			result = append(result, config.DSPConfig{
				Name:      dsp.Name,
				Endpoint:  dsp.Endpoint,
				TimeoutMs: int(dsp.TimeoutMs),
			})
		}
	}

	return result
}

// Close закрывает соединения
func (m *DSPManager) Close() error {
	if m.clickhouse != nil {
		return m.clickhouse.Close()
	}
	return nil
}

// ImportFromConfig импортирует DSP из конфигурационного файла (для миграции)
func (m *DSPManager) ImportFromConfig(dsps []config.DSPConfig) error {
	for i, dsp := range dsps {
		dspInfo := &DSPInfo{
			ID:        fmt.Sprintf("cfg_%d_%s", i, dsp.Name),
			Name:      dsp.Name,
			Endpoint:  dsp.Endpoint,
			TimeoutMs: dsp.TimeoutMs,
			Status:    "active",
			Priority:  100 - i, // более ранние в конфиге = выше приоритет
			QPS:       1000,
			Tags:      []string{"imported", "config"},
		}

		// Проверяем, не существует ли уже
		if _, err := m.GetDSP(dspInfo.ID); err == nil {
			// Уже есть, пропускаем
			continue
		}

		if err := m.AddDSP(dspInfo); err != nil {
			return fmt.Errorf("import DSP %s: %w", dsp.Name, err)
		}
	}

	return nil
}
