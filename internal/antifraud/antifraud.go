package antifraud

import (
	"context"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/iprep"
)

type Service struct {
	rdb             *redis.Client
	ipRatePerMinute int
	blockBotUA      bool
	rep             *iprep.Service
	blockAnonymous  bool
}

func New(rdb *redis.Client, ipRate int, blockBot bool, rep *iprep.Service, blockAnon bool) *Service {
	return &Service{
		rdb:             rdb,
		ipRatePerMinute: ipRate,
		blockBotUA:      blockBot,
		rep:             rep,
		blockAnonymous:  blockAnon,
	}
}

func (s *Service) Allow(ctx context.Context, ip, ua string) (bool, string) {
	if s.blockBotUA {
		if ua == "" || strings.Contains(strings.ToLower(ua), "bot") {
			return false, "bot-ua"
		}
	}
	if s.blockAnonymous && s.rep != nil {
		if bad, reason := s.rep.IsBad(ip); bad {
			return false, reason
		}
	}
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

// TTL показывает остаток TTL для ключа лимита конкретного IP.
func (s *Service) TTL(ctx context.Context, ip string) time.Duration {
	key := "AF:IP:" + ip
	ttl, err := s.rdb.TTL(ctx, key).Result()
	if err != nil {
		return -1
	}
	return ttl
}
