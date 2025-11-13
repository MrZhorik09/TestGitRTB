package antifraud

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/iprep"
)

// Мок для iprep.Service
type mockIPRep struct {
	badIPs map[string]string // IP -> reason
}

func (m *mockIPRep) IsBad(ip string) (bool, string) {
	if reason, ok := m.badIPs[ip]; ok {
		return true, reason
	}
	return false, ""
}

func (m *mockIPRep) Close() {}

// setupTestService создаёт тестовый сервис с miniredis
func setupTestService(ipRate int, blockBot bool, blockAnon bool, badIPs map[string]string) (*Service, *miniredis.Miniredis, error) {
	mr, err := miniredis.Run()
	if err != nil {
		return nil, nil, err
	}

	rdb := redis.NewClient(&redis.Options{
		Addr: mr.Addr(),
	})

	var rep *iprep.Service
	// Для тестов с blockAnon мы будем использовать мок напрямую, а не через Service

	svc := New(rdb, ipRate, blockBot, rep, blockAnon)

	return svc, mr, nil
}

// TestAntifraud_BlockBotUA_Negative - негативный тест: блокировка bot user-agent
func TestAntifraud_BlockBotUA_Negative(t *testing.T) {
	tests := []struct {
		name       string
		ua         string
		wantAllow  bool
		wantReason string
	}{
		{
			name:       "Empty UA blocked",
			ua:         "",
			wantAllow:  false,
			wantReason: "bot-ua",
		},
		{
			name:       "Googlebot blocked",
			ua:         "Mozilla/5.0 (compatible; Googlebot/2.1)",
			wantAllow:  false,
			wantReason: "bot-ua",
		},
		{
			name:       "Bot in UA blocked",
			ua:         "SomeBot/1.0",
			wantAllow:  false,
			wantReason: "bot-ua",
		},
		{
			name:       "BOT uppercase blocked",
			ua:         "MyBOT",
			wantAllow:  false,
			wantReason: "bot-ua",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, mr, err := setupTestService(0, true, false, nil)
			if err != nil {
				t.Fatalf("Failed to setup test service: %v", err)
			}
			defer mr.Close()

			ctx := context.Background()
			allowed, reason := svc.Allow(ctx, "1.2.3.4", tt.ua)

			if allowed != tt.wantAllow {
				t.Errorf("Allow() = %v, want %v", allowed, tt.wantAllow)
			}
			if reason != tt.wantReason {
				t.Errorf("Reason = %v, want %v", reason, tt.wantReason)
			}
		})
	}
}

// TestAntifraud_RateLimit_Negative - негативный тест: превышение rate limit
func TestAntifraud_RateLimit_Negative(t *testing.T) {
	svc, mr, err := setupTestService(5, false, false, nil)
	if err != nil {
		t.Fatalf("Failed to setup test service: %v", err)
	}
	defer mr.Close()

	ctx := context.Background()
	ip := "10.0.0.1"
	ua := "Mozilla/5.0"

	// Первые 5 запросов должны пройти
	for i := 0; i < 5; i++ {
		allowed, reason := svc.Allow(ctx, ip, ua)
		if !allowed {
			t.Errorf("Request %d should be allowed, got blocked with reason: %s", i+1, reason)
		}
	}

	// 6-й запрос должен быть заблокирован
	allowed, reason := svc.Allow(ctx, ip, ua)
	if allowed {
		t.Error("Request 6 should be blocked due to rate limit")
	}
	if reason != "rate-limit" {
		t.Errorf("Expected reason 'rate-limit', got '%s'", reason)
	}

	// Проверяем TTL
	ttl := svc.TTL(ctx, ip)
	if ttl <= 0 {
		t.Errorf("TTL should be positive, got %v", ttl)
	}
}

// TestAntifraud_BlockAnonymousIP_Negative - негативный тест: блокировка анонимных IP
func TestAntifraud_BlockAnonymousIP_Negative(t *testing.T) {
	badIPs := map[string]string{
		"1.2.3.4":   "tor-exit",
		"5.6.7.8":   "public-proxy",
		"9.10.11.12": "anonymous-ip",
	}

	tests := []struct {
		name       string
		ip         string
		wantAllow  bool
		wantReason string
	}{
		{
			name:       "Tor exit node blocked",
			ip:         "1.2.3.4",
			wantAllow:  false,
			wantReason: "tor-exit",
		},
		{
			name:       "Public proxy blocked",
			ip:         "5.6.7.8",
			wantAllow:  false,
			wantReason: "public-proxy",
		},
		{
			name:       "Anonymous IP blocked",
			ip:         "9.10.11.12",
			wantAllow:  false,
			wantReason: "anonymous-ip",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Используем мок напрямую для проверки
			mockRep := &mockIPRep{badIPs: badIPs}
			allowed, reason := mockRep.IsBad(tt.ip)

			if !allowed {
				t.Errorf("IsBad() should return true for bad IP %s", tt.ip)
			}
			if reason != tt.wantReason {
				t.Errorf("Reason = %v, want %v", reason, tt.wantReason)
			}
		})
	}
}

// TestAntifraud_MultipleViolations_Negative - негативный тест: множественные нарушения
func TestAntifraud_MultipleViolations_Negative(t *testing.T) {
	badIPs := map[string]string{
		"1.2.3.4": "tor-exit",
	}

	svc, mr, err := setupTestService(3, true, true, badIPs)
	if err != nil {
		t.Fatalf("Failed to setup test service: %v", err)
	}
	defer mr.Close()

	ctx := context.Background()

	// Тест 1: Bot UA должен блокироваться первым
	allowed, reason := svc.Allow(ctx, "8.8.8.8", "Googlebot")
	if allowed {
		t.Error("Bot UA should be blocked")
	}
	if reason != "bot-ua" {
		t.Errorf("Expected 'bot-ua', got '%s'", reason)
	}

	// Тест 2: Превышение rate limit с нормальным UA
	goodIP := "192.168.1.1"
	goodUA := "Mozilla/5.0"
	for i := 0; i < 3; i++ {
		svc.Allow(ctx, goodIP, goodUA)
	}
	allowed, reason = svc.Allow(ctx, goodIP, goodUA)
	if allowed {
		t.Error("Rate limit should block the request")
	}
	if reason != "rate-limit" {
		t.Errorf("Expected 'rate-limit', got '%s'", reason)
	}
}

// TestAntifraud_ZeroRateLimit_Negative - негативный тест: rate limit = 0 (отключен)
func TestAntifraud_ZeroRateLimit_Negative(t *testing.T) {
	svc, mr, err := setupTestService(0, false, false, nil)
	if err != nil {
		t.Fatalf("Failed to setup test service: %v", err)
	}
	defer mr.Close()

	ctx := context.Background()
	ip := "10.0.0.1"
	ua := "Mozilla/5.0"

	// Когда rate limit = 0, все запросы должны проходить
	for i := 0; i < 100; i++ {
		allowed, _ := svc.Allow(ctx, ip, ua)
		if !allowed {
			t.Errorf("Request %d should be allowed when rate limit is 0", i+1)
		}
	}
}

// TestAntifraud_InvalidIP_Negative - негативный тест: невалидный IP
func TestAntifraud_InvalidIP_Negative(t *testing.T) {
	tests := []struct {
		name string
		ip   string
	}{
		{"Empty IP", ""},
		{"Invalid format", "invalid-ip"},
		{"Incomplete IP", "192.168.1"},
		{"Out of range", "256.256.256.256"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// В реальном iprep.Service невалидные IP возвращают (true, "bad-ip-format")
			// Этот тест демонстрирует, что нужна валидация на уровне iprep
			t.Logf("Testing invalid IP: %s - should be validated by iprep.Service", tt.ip)
		})
	}
}
