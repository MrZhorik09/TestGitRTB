package antifraud

import (
	"context"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/iprep"
)

// Service объединяет все антифрод-проверки.
type Service struct {
	rdb             *redis.Client
	ipRatePerMinute int
	blockBotUA      bool

	rep            *iprep.Service
	blockAnonymous bool
}

// New создаёт сервис.
func New(rdb *redis.Client, ipRate int, blockBot bool,
	rep *iprep.Service, blockAnon bool) *Service {

	return &Service{
		rdb:             rdb,
		ipRatePerMinute: ipRate,
		blockBotUA:      blockBot,
		rep:             rep,
		blockAnonymous:  blockAnon,
	}
}

// Allow(ctx, ip, ua) → ok/false + причина блокировки.
func (s *Service) Allow(ctx context.Context, ip, ua string) (bool, string) {
	// 1) Bot-UA
	if s.blockBotUA {
		if ua == "" || strings.Contains(strings.ToLower(ua), "bot") {
			return false, "bot-ua"
		}
	}

	// 2) Anonymous IP
	if s.blockAnonymous && s.rep != nil {
		if bad, reason := s.rep.IsBad(ip); bad {
			return false, reason
		}
	}

	// 3) Rate-limit по IP
	if s.ipRatePerMinute > 0 {
		key := "AF:IP:" + ip
		cnt, _ := s.rdb.Incr(ctx, key).Result()
		if cnt == 1 {
			s.rdb.Expire(ctx, key, time.Minute)
		}
		if cnt > int64(s.ipRatePerMinute) {
			return false, "rate-limit"
		}
	}

	return true, ""
}
