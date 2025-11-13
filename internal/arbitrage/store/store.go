package store

import (
	"context"
	"rtb-exchange/internal/arbitrage/policy"
)

// Store интерфейс для загрузки статистики DSP (Arms)
type Store interface {
	// LoadArms загружает статистику DSP для данного сегмента
	LoadArms(ctx context.Context, seg string) (policy.Arms, error)

	// SaveArms сохраняет статистику DSP (используется воркером)
	SaveArms(ctx context.Context, seg string, arms policy.Arms) error
}
