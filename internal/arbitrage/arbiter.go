package arbitrage

import (
	"context"
	"fmt"
	"log"
	"rtb-exchange/internal/arbitrage/policy"
	"rtb-exchange/internal/arbitrage/store"
)

// Arbiter управляет выбором DSP и параметрами вызова
type Arbiter struct {
	Store  store.Store
	Policy policy.Policy
}

// NewArbiter создает новый арбитр с UCB политикой
func NewArbiter(st store.Store, pol policy.Policy) *Arbiter {
	return &Arbiter{
		Store:  st,
		Policy: pol,
	}
}

// PickDSPs выбирает DSP для данного сегмента
func (a *Arbiter) PickDSPs(ctx context.Context, seg string, fallbackDSPs []string) policy.Decision {
	arms, err := a.Store.LoadArms(ctx, seg)
	if err != nil {
		log.Printf("[Arbiter] Failed to load arms for seg=%s: %v, using fallback", seg, err)
		return a.fallbackDecision(fallbackDSPs)
	}

	if len(arms) == 0 {
		log.Printf("[Arbiter] No arms found for seg=%s, using fallback", seg)
		return a.fallbackDecision(fallbackDSPs)
	}

	decision := a.Policy.Decide(seg, arms)

	log.Printf("[Arbiter] Segment=%s Decision: order=%v timeouts=%v softFloors=%v explore=%v",
		seg, decision.Order, decision.TimeoutMS, decision.SoftFloor, decision.Exploration)

	return decision
}

// fallbackDecision возвращает дефолтное решение при отсутствии данных
func (a *Arbiter) fallbackDecision(dsps []string) policy.Decision {
	timeouts := make(map[string]int)
	softFloors := make(map[string]float64)

	for _, dsp := range dsps {
		timeouts[dsp] = 70   // Дефолтный таймаут
		softFloors[dsp] = 0.0 // Без uplift
	}

	return policy.Decision{
		Order:       dsps,
		TimeoutMS:   timeouts,
		SoftFloor:   softFloors,
		Exploration: false,
	}
}

// BuildSegment строит ключ сегмента из параметров запроса
func BuildSegment(country, os, device, slot string) string {
	return fmt.Sprintf("%s|%s|%s|%s", country, os, device, slot)
}

// SimplifiedSegment строит упрощенный ключ (без slot, если нужно)
func SimplifiedSegment(country, os, device string) string {
	return fmt.Sprintf("%s|%s|%s", country, os, device)
}
