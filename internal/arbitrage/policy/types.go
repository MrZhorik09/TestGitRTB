package policy

import (
	"math"
	"math/rand"
	"sort"
)

// ArmStat представляет статистику по DSP в конкретном сегменте
type ArmStat struct {
	Calls     uint64  // Количество вызовов DSP в этом сегменте
	Reward    float64 // Суммарный reward (сумма price_usd)
	LatencyMS float64 // Скользящая средняя латентность (мс)
	WinRate   float64 // win / calls (вероятность победы)
}

// Arms - карта DSP -> статистика
type Arms map[string]*ArmStat

// Decision содержит решение о том, как вызывать DSP
type Decision struct {
	Order       []string           // Порядок вызова DSP
	TimeoutMS   map[string]int     // Таймаут для каждого DSP (мс)
	SoftFloor   map[string]float64 // Uplift floor в USD для каждого DSP
	Exploration bool               // Флаг режима исследования
}

// Policy интерфейс для стратегии выбора DSP
type Policy interface {
	// Decide принимает решение о том, какие DSP вызывать и с какими параметрами
	Decide(seg string, arms Arms) Decision

	// Update обновляет статистику (может быть no-op если обучение вынесено в воркер)
	Update(seg, dsp string, reward float64, won bool, latencyMS int)
}

// UCB реализует Upper Confidence Bound алгоритм
type UCB struct {
	MinCalls      uint64  // Минимальное количество вызовов для холодного старта
	BaseTimeoutMS int     // Базовый таймаут (мс)
	MaxDSP        int     // Максимальное количество DSP для вызова
	ExploreRate   float64 // Процент трафика на исследование (0-1)
}

// NewUCB создает новую UCB политику с дефолтными параметрами
func NewUCB() *UCB {
	return &UCB{
		MinCalls:      50,
		BaseTimeoutMS: 70,
		MaxDSP:        3,
		ExploreRate:   0.05, // 5% трафика
	}
}

// NewUCBWithConfig создает UCB с кастомными параметрами
func NewUCBWithConfig(minCalls uint64, baseTimeout, maxDSP int, exploreRate float64) *UCB {
	return &UCB{
		MinCalls:      minCalls,
		BaseTimeoutMS: baseTimeout,
		MaxDSP:        maxDSP,
		ExploreRate:   exploreRate,
	}
}

type scoredDSP struct {
	dsp   string
	score float64
}

// Decide реализует UCB1 алгоритм для выбора DSP
func (p *UCB) Decide(seg string, arms Arms) Decision {
	if len(arms) == 0 {
		return Decision{
			Order:       []string{},
			TimeoutMS:   map[string]int{},
			SoftFloor:   map[string]float64{},
			Exploration: false,
		}
	}

	// ε-greedy: небольшой процент трафика на исследование
	explore := rand.Float64() < p.ExploreRate

	scores := make([]scoredDSP, 0, len(arms))

	// Вычисляем общее количество вызовов для UCB
	var totalCalls uint64
	for _, a := range arms {
		totalCalls += a.Calls
	}
	lnT := math.Log(float64(max1(totalCalls)))

	// Вычисляем UCB-скор для каждого DSP
	for name, a := range arms {
		if explore || a.Calls < p.MinCalls {
			// Форсируем исследование новых/редких DSP
			scores = append(scores, scoredDSP{
				dsp:   name,
				score: 1e9 - float64(a.Calls), // Чем меньше вызовов, тем выше приоритет
			})
			continue
		}

		// Средний reward (eCPM)
		avgReward := a.Reward / float64(max1(a.Calls))

		// UCB1: avg + sqrt(2 * ln(T) / N)
		ucbBonus := math.Sqrt(2.0 * lnT / float64(a.Calls))

		scores = append(scores, scoredDSP{
			dsp:   name,
			score: avgReward + ucbBonus,
		})
	}

	// Сортируем по убыванию score
	sort.Slice(scores, func(i, j int) bool {
		return scores[i].score > scores[j].score
	})

	// Берем топ-N DSP
	topN := min(p.MaxDSP, len(scores))
	order := make([]string, 0, topN)
	timeouts := map[string]int{}
	softFloors := map[string]float64{}

	for i := 0; i < topN; i++ {
		dsp := scores[i].dsp
		order = append(order, dsp)

		// Адаптивный таймаут: чем выше латентность, тем ниже дедлайн
		timeout := p.calculateTimeout(arms[dsp].LatencyMS)
		timeouts[dsp] = timeout

		// Soft-floor shading: повышаем floor для надежных DSP
		softFloor := p.calculateSoftFloor(arms[dsp])
		softFloors[dsp] = softFloor
	}

	return Decision{
		Order:       order,
		TimeoutMS:   timeouts,
		SoftFloor:   softFloors,
		Exploration: explore,
	}
}

// calculateTimeout вычисляет адаптивный таймаут на основе латентности
func (p *UCB) calculateTimeout(latencyMS float64) int {
	timeout := p.BaseTimeoutMS

	// Чем выше латентность, тем короче таймаут (для защиты p99)
	if latencyMS > 80 {
		timeout = 50
	} else if latencyMS > 60 {
		timeout = 60
	}

	return timeout
}

// calculateSoftFloor вычисляет uplift для floor на основе статистики DSP
func (p *UCB) calculateSoftFloor(arm *ArmStat) float64 {
	if arm.Calls < p.MinCalls {
		return 0.0 // Не повышаем floor для новых DSP
	}

	avgReward := arm.Reward / float64(arm.Calls)

	// Агрессивный uplift для очень надежных DSP (проверяем первым!)
	if arm.WinRate > 0.4 && avgReward > 1.5 {
		return 0.10 // +$0.10 CPM
	}

	// Если WinRate высокий и средний reward хороший - повышаем floor
	if arm.WinRate > 0.25 && avgReward > 0.8 {
		return 0.05 // +$0.05 CPM
	}

	return 0.0
}

// Update обновляет статистику (no-op, т.к. обучение в воркере)
func (p *UCB) Update(seg, dsp string, reward float64, won bool, latencyMS int) {
	// В нашей архитектуре обновление происходит в воркере (ClickHouse -> Redis)
	// Этот метод оставлен для совместимости с интерфейсом
}

// Вспомогательные функции

func max1(u uint64) uint64 {
	if u == 0 {
		return 1
	}
	return u
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
