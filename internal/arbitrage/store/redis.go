package store

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
	"rtb-exchange/internal/arbitrage/policy"
)

// RedisStore реализует Store через Redis
type RedisStore struct {
	rdb *redis.Client
	ttl time.Duration
}

// NewRedisStore создает новый Redis store
func NewRedisStore(rdb *redis.Client, ttl time.Duration) *RedisStore {
	return &RedisStore{
		rdb: rdb,
		ttl: ttl,
	}
}

// LoadArms загружает статистику DSP из Redis для данного сегмента
// Формат ключей: AA:SEG:{seg}:{dsp} с полями calls, reward, latency, winrate
func (s *RedisStore) LoadArms(ctx context.Context, seg string) (policy.Arms, error) {
	// Ищем все ключи для данного сегмента
	pattern := fmt.Sprintf("AA:SEG:%s:*", seg)
	keys, err := s.rdb.Keys(ctx, pattern).Result()
	if err != nil {
		return nil, fmt.Errorf("redis keys scan failed: %w", err)
	}

	if len(keys) == 0 {
		return policy.Arms{}, nil
	}

	arms := make(policy.Arms)

	// Используем pipeline для эффективной загрузки
	pipe := s.rdb.Pipeline()
	cmds := make(map[string]*redis.MapStringStringCmd)

	for _, key := range keys {
		cmds[key] = pipe.HGetAll(ctx, key)
	}

	_, err = pipe.Exec(ctx)
	if err != nil && err != redis.Nil {
		return nil, fmt.Errorf("redis pipeline exec failed: %w", err)
	}

	// Парсим результаты
	for key, cmd := range cmds {
		data, err := cmd.Result()
		if err != nil {
			continue // Пропускаем ошибочные ключи
		}

		// Извлекаем имя DSP из ключа (AA:SEG:{seg}:{dsp})
		dspName := extractDSPFromKey(key, seg)
		if dspName == "" {
			continue
		}

		arm := &policy.ArmStat{}

		if v, ok := data["calls"]; ok {
			arm.Calls, _ = strconv.ParseUint(v, 10, 64)
		}
		if v, ok := data["reward"]; ok {
			arm.Reward, _ = strconv.ParseFloat(v, 64)
		}
		if v, ok := data["latency"]; ok {
			arm.LatencyMS, _ = strconv.ParseFloat(v, 64)
		}
		if v, ok := data["winrate"]; ok {
			arm.WinRate, _ = strconv.ParseFloat(v, 64)
		}

		arms[dspName] = arm
	}

	return arms, nil
}

// SaveArms сохраняет статистику DSP в Redis
func (s *RedisStore) SaveArms(ctx context.Context, seg string, arms policy.Arms) error {
	pipe := s.rdb.Pipeline()

	for dspName, arm := range arms {
		key := fmt.Sprintf("AA:SEG:%s:%s", seg, dspName)

		pipe.HSet(ctx, key, map[string]interface{}{
			"calls":   arm.Calls,
			"reward":  arm.Reward,
			"latency": arm.LatencyMS,
			"winrate": arm.WinRate,
		})

		// Устанавливаем TTL для автоматической очистки старых данных
		pipe.Expire(ctx, key, s.ttl)
	}

	_, err := pipe.Exec(ctx)
	if err != nil {
		return fmt.Errorf("redis save arms failed: %w", err)
	}

	return nil
}

// extractDSPFromKey извлекает имя DSP из Redis ключа
// Формат: AA:SEG:{seg}:{dsp}
func extractDSPFromKey(key, seg string) string {
	prefix := fmt.Sprintf("AA:SEG:%s:", seg)
	if len(key) > len(prefix) {
		return key[len(prefix):]
	}
	return ""
}
