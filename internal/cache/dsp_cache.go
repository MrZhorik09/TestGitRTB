package cache

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/jmoiron/sqlx"
)

// DSP структура для хранения DSP
type DSP struct {
	ID                    string   `json:"id" db:"id"`
	Name                  string   `json:"name" db:"name"`
	Endpoint              string   `json:"endpoint" db:"endpoint"`
	TimeoutMS             int      `json:"timeout_ms" db:"timeout_ms"`
	Status                string   `json:"status" db:"status"`
	Priority              int      `json:"priority" db:"priority"`
	QPS                   int      `json:"qps" db:"qps"`
	AuthAPIKey            string   `json:"auth_api_key" db:"auth_api_key"`
	AuthType              string   `json:"auth_type" db:"auth_type"`
	GeoAllowedCountries   []string `json:"geo_allowed_countries" db:"geo_allowed_countries"`
	DeviceTypes           []string `json:"device_types" db:"device_types"`
	FloorPrice            float64  `json:"floor_price" db:"floor_price"`
	RevenueShare          float64  `json:"revenue_share" db:"revenue_share"`
	Currency              string   `json:"currency" db:"currency"`
	DailyBudget           float64  `json:"daily_budget" db:"daily_budget"`
	MaxConcurrent         int      `json:"max_concurrent" db:"max_concurrent"`
}

// DSPCache управляет кешированием DSP в Redis
type DSPCache struct {
	redis      *redis.Client
	clickhouse *sqlx.DB
	ctx        context.Context
}

// NewDSPCache создает новый DSP cache
func NewDSPCache(redisClient *redis.Client, clickhouseDB *sqlx.DB) *DSPCache {
	return &DSPCache{
		redis:      redisClient,
		clickhouse: clickhouseDB,
		ctx:        context.Background(),
	}
}

// LoadDSPsFromClickHouseToRedis загружает все DSP из ClickHouse в Redis
// Вызывается при старте RTB пода
func (c *DSPCache) LoadDSPsFromClickHouseToRedis() error {
	fmt.Println("🔄 Загрузка DSP из ClickHouse в Redis...")
	startTime := time.Now()

	// 1. Получить все активные DSP из ClickHouse
	dsps, err := c.getAllDSPsFromClickHouse()
	if err != nil {
		return fmt.Errorf("ошибка загрузки DSP из ClickHouse: %w", err)
	}

	fmt.Printf("📊 Загружено %d DSP из ClickHouse\n", len(dsps))

	// 2. Очистить старые данные в Redis
	if err := c.clearRedisCache(); err != nil {
		return fmt.Errorf("ошибка очистки Redis cache: %w", err)
	}

	// 3. Загрузить DSP в Redis
	if err := c.saveDSPsToRedis(dsps); err != nil {
		return fmt.Errorf("ошибка сохранения DSP в Redis: %w", err)
	}

	elapsed := time.Since(startTime)
	fmt.Printf("✅ Загрузка завершена за %v\n", elapsed)
	fmt.Printf("📦 В Redis сохранено: %d DSP\n", len(dsps))

	return nil
}

// getAllDSPsFromClickHouse получает все DSP из ClickHouse
func (c *DSPCache) getAllDSPsFromClickHouse() ([]*DSP, error) {
	query := `
		SELECT
			id,
			name,
			endpoint,
			timeout_ms,
			status,
			priority,
			qps,
			auth_api_key,
			auth_type,
			geo_allowed_countries,
			device_types,
			floor_price,
			revenue_share,
			currency,
			daily_budget,
			max_concurrent
		FROM rtb.dsp_registry
		WHERE status = 'active'
		ORDER BY priority DESC
	`

	var dsps []*DSP
	err := c.clickhouse.Select(&dsps, query)
	if err != nil {
		return nil, err
	}

	return dsps, nil
}

// clearRedisCache очищает все DSP ключи в Redis
func (c *DSPCache) clearRedisCache() error {
	fmt.Println("🧹 Очистка Redis cache...")

	// Удалить главный список DSP
	c.redis.Del(c.ctx, "dsps:active:all")

	// Удалить все DSP по отдельности (pattern matching)
	iter := c.redis.Scan(c.ctx, 0, "dsp:*", 0).Iterator()
	for iter.Next(c.ctx) {
		c.redis.Del(c.ctx, iter.Val())
	}
	if err := iter.Err(); err != nil {
		return err
	}

	// Удалить географические индексы
	iter2 := c.redis.Scan(c.ctx, 0, "dsps:geo:*", 0).Iterator()
	for iter2.Next(c.ctx) {
		c.redis.Del(c.ctx, iter2.Val())
	}
	if err := iter2.Err(); err != nil {
		return err
	}

	return nil
}

// saveDSPsToRedis сохраняет DSP в Redis
func (c *DSPCache) saveDSPsToRedis(dsps []*DSP) error {
	fmt.Println("💾 Сохранение DSP в Redis...")

	// 1. Сохранить полный список DSP
	allDSPsJSON, err := json.Marshal(dsps)
	if err != nil {
		return err
	}

	err = c.redis.Set(c.ctx, "dsps:active:all", allDSPsJSON, 5*time.Minute).Err()
	if err != nil {
		return err
	}

	// 2. Сохранить каждый DSP отдельно
	for _, dsp := range dsps {
		dspJSON, err := json.Marshal(dsp)
		if err != nil {
			continue
		}

		key := fmt.Sprintf("dsp:%s", dsp.ID)
		c.redis.Set(c.ctx, key, dspJSON, 10*time.Minute)
	}

	// 3. Создать географические индексы
	c.createGeoIndexes(dsps)

	// 4. Создать индекс по priority
	c.createPriorityIndex(dsps)

	return nil
}

// createGeoIndexes создает индексы DSP по странам
func (c *DSPCache) createGeoIndexes(dsps []*DSP) {
	geoMap := make(map[string][]*DSP)

	// Группировать DSP по странам
	for _, dsp := range dsps {
		for _, country := range dsp.GeoAllowedCountries {
			geoMap[country] = append(geoMap[country], dsp)
		}
	}

	// Сохранить каждый географический индекс
	for country, countryDSPs := range geoMap {
		dspJSON, err := json.Marshal(countryDSPs)
		if err != nil {
			continue
		}

		key := fmt.Sprintf("dsps:geo:%s", country)
		c.redis.Set(c.ctx, key, dspJSON, 5*time.Minute)
	}

	fmt.Printf("📍 Создано %d географических индексов\n", len(geoMap))
}

// createPriorityIndex создает индексы по priority levels
func (c *DSPCache) createPriorityIndex(dsps []*DSP) {
	high := []*DSP{}     // Priority 90-100
	medium := []*DSP{}   // Priority 70-89
	low := []*DSP{}      // Priority 50-69

	for _, dsp := range dsps {
		if dsp.Priority >= 90 {
			high = append(high, dsp)
		} else if dsp.Priority >= 70 {
			medium = append(medium, dsp)
		} else {
			low = append(low, dsp)
		}
	}

	// Сохранить индексы
	if len(high) > 0 {
		highJSON, _ := json.Marshal(high)
		c.redis.Set(c.ctx, "dsps:priority:high", highJSON, 5*time.Minute)
	}

	if len(medium) > 0 {
		mediumJSON, _ := json.Marshal(medium)
		c.redis.Set(c.ctx, "dsps:priority:medium", mediumJSON, 5*time.Minute)
	}

	if len(low) > 0 {
		lowJSON, _ := json.Marshal(low)
		c.redis.Set(c.ctx, "dsps:priority:low", lowJSON, 5*time.Minute)
	}

	fmt.Printf("⚡ Priority индексы: High=%d, Medium=%d, Low=%d\n", len(high), len(medium), len(low))
}

// GetActiveDSPs получает все активные DSP из Redis
func (c *DSPCache) GetActiveDSPs() ([]*DSP, error) {
	// Попытка получить из Redis
	cachedData, err := c.redis.Get(c.ctx, "dsps:active:all").Result()
	if err == redis.Nil {
		// Cache miss - перезагрузить из ClickHouse
		fmt.Println("⚠️  Redis cache miss - перезагрузка из ClickHouse")
		if err := c.LoadDSPsFromClickHouseToRedis(); err != nil {
			return nil, err
		}

		// Повторная попытка получить из Redis
		cachedData, err = c.redis.Get(c.ctx, "dsps:active:all").Result()
		if err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}

	// Десериализовать
	var dsps []*DSP
	if err := json.Unmarshal([]byte(cachedData), &dsps); err != nil {
		return nil, err
	}

	return dsps, nil
}

// GetDSPsByGeo получает DSP для конкретной страны
func (c *DSPCache) GetDSPsByGeo(country string) ([]*DSP, error) {
	key := fmt.Sprintf("dsps:geo:%s", country)

	cachedData, err := c.redis.Get(c.ctx, key).Result()
	if err == redis.Nil {
		// Нет данных для этой страны
		return []*DSP{}, nil
	} else if err != nil {
		return nil, err
	}

	var dsps []*DSP
	if err := json.Unmarshal([]byte(cachedData), &dsps); err != nil {
		return nil, err
	}

	return dsps, nil
}

// GetDSP получает один DSP по ID
func (c *DSPCache) GetDSP(dspID string) (*DSP, error) {
	key := fmt.Sprintf("dsp:%s", dspID)

	cachedData, err := c.redis.Get(c.ctx, key).Result()
	if err != nil {
		return nil, err
	}

	var dsp DSP
	if err := json.Unmarshal([]byte(cachedData), &dsp); err != nil {
		return nil, err
	}

	return &dsp, nil
}

// RefreshCache принудительно обновляет кеш из ClickHouse
func (c *DSPCache) RefreshCache() error {
	fmt.Println("🔄 Принудительное обновление кеша...")
	return c.LoadDSPsFromClickHouseToRedis()
}
