package store

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"rtb-exchange/internal/arbitrage/policy"
)

func TestRedisStore_SaveAndLoadArms(t *testing.T) {
	// Создаем мини Redis для тестов
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("Failed to start miniredis: %v", err)
	}
	defer mr.Close()

	rdb := redis.NewClient(&redis.Options{
		Addr: mr.Addr(),
	})
	defer rdb.Close()

	store := NewRedisStore(rdb, 30*time.Minute)
	ctx := context.Background()

	// Тестовые данные
	seg := "US|iOS|mobile|banner"
	arms := policy.Arms{
		"dsp1": {
			Calls:     100,
			Reward:    150.0,
			LatencyMS: 50.5,
			WinRate:   0.45,
		},
		"dsp2": {
			Calls:     200,
			Reward:    180.0,
			LatencyMS: 60.2,
			WinRate:   0.38,
		},
	}

	// Сохраняем
	err = store.SaveArms(ctx, seg, arms)
	if err != nil {
		t.Fatalf("Failed to save arms: %v", err)
	}

	// Загружаем
	loaded, err := store.LoadArms(ctx, seg)
	if err != nil {
		t.Fatalf("Failed to load arms: %v", err)
	}

	// Проверяем
	if len(loaded) != len(arms) {
		t.Errorf("Expected %d arms, got %d", len(arms), len(loaded))
	}

	for dsp, original := range arms {
		loadedArm, exists := loaded[dsp]
		if !exists {
			t.Errorf("DSP %s not found in loaded arms", dsp)
			continue
		}

		if loadedArm.Calls != original.Calls {
			t.Errorf("DSP %s: calls mismatch: expected %d, got %d", dsp, original.Calls, loadedArm.Calls)
		}
		if loadedArm.Reward != original.Reward {
			t.Errorf("DSP %s: reward mismatch: expected %.2f, got %.2f", dsp, original.Reward, loadedArm.Reward)
		}
		if loadedArm.LatencyMS != original.LatencyMS {
			t.Errorf("DSP %s: latency mismatch: expected %.2f, got %.2f", dsp, original.LatencyMS, loadedArm.LatencyMS)
		}
		if loadedArm.WinRate != original.WinRate {
			t.Errorf("DSP %s: winrate mismatch: expected %.3f, got %.3f", dsp, original.WinRate, loadedArm.WinRate)
		}
	}
}

func TestRedisStore_LoadArms_EmptySegment(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("Failed to start miniredis: %v", err)
	}
	defer mr.Close()

	rdb := redis.NewClient(&redis.Options{
		Addr: mr.Addr(),
	})
	defer rdb.Close()

	store := NewRedisStore(rdb, 30*time.Minute)
	ctx := context.Background()

	// Загружаем несуществующий сегмент
	arms, err := store.LoadArms(ctx, "nonexistent_segment")
	if err != nil {
		t.Fatalf("Expected no error for empty segment, got: %v", err)
	}

	if len(arms) != 0 {
		t.Errorf("Expected empty arms for nonexistent segment, got %d arms", len(arms))
	}
}

func TestRedisStore_SaveArms_MultipleSegments(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("Failed to start miniredis: %v", err)
	}
	defer mr.Close()

	rdb := redis.NewClient(&redis.Options{
		Addr: mr.Addr(),
	})
	defer rdb.Close()

	store := NewRedisStore(rdb, 30*time.Minute)
	ctx := context.Background()

	// Сохраняем несколько сегментов
	segments := map[string]policy.Arms{
		"US|iOS|mobile|banner": {
			"dsp1": {Calls: 100, Reward: 150.0, LatencyMS: 50.0, WinRate: 0.45},
		},
		"RU|Android|mobile|banner": {
			"dsp2": {Calls: 200, Reward: 180.0, LatencyMS: 60.0, WinRate: 0.38},
		},
		"US|Android|tablet|video": {
			"dsp3": {Calls: 50, Reward: 75.0, LatencyMS: 70.0, WinRate: 0.30},
		},
	}

	for seg, arms := range segments {
		if err := store.SaveArms(ctx, seg, arms); err != nil {
			t.Fatalf("Failed to save segment %s: %v", seg, err)
		}
	}

	// Проверяем, что каждый сегмент загружается корректно
	for seg, expected := range segments {
		loaded, err := store.LoadArms(ctx, seg)
		if err != nil {
			t.Fatalf("Failed to load segment %s: %v", seg, err)
		}

		if len(loaded) != len(expected) {
			t.Errorf("Segment %s: expected %d arms, got %d", seg, len(expected), len(loaded))
		}
	}
}

func TestRedisStore_UpdateArms(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("Failed to start miniredis: %v", err)
	}
	defer mr.Close()

	rdb := redis.NewClient(&redis.Options{
		Addr: mr.Addr(),
	})
	defer rdb.Close()

	store := NewRedisStore(rdb, 30*time.Minute)
	ctx := context.Background()

	seg := "US|iOS|mobile|banner"

	// Сохраняем исходные данные
	original := policy.Arms{
		"dsp1": {Calls: 100, Reward: 150.0, LatencyMS: 50.0, WinRate: 0.45},
	}
	if err := store.SaveArms(ctx, seg, original); err != nil {
		t.Fatalf("Failed to save original arms: %v", err)
	}

	// Обновляем данные (trainer обновляет статистику)
	updated := policy.Arms{
		"dsp1": {Calls: 150, Reward: 200.0, LatencyMS: 55.0, WinRate: 0.50},
		"dsp2": {Calls: 50, Reward: 60.0, LatencyMS: 70.0, WinRate: 0.35}, // Новый DSP
	}
	if err := store.SaveArms(ctx, seg, updated); err != nil {
		t.Fatalf("Failed to update arms: %v", err)
	}

	// Проверяем, что данные обновились
	loaded, err := store.LoadArms(ctx, seg)
	if err != nil {
		t.Fatalf("Failed to load updated arms: %v", err)
	}

	if len(loaded) != 2 {
		t.Errorf("Expected 2 DSPs after update, got %d", len(loaded))
	}

	// Проверяем обновленные значения для dsp1
	if dsp1 := loaded["dsp1"]; dsp1 != nil {
		if dsp1.Calls != 150 {
			t.Errorf("Expected calls=150, got %d", dsp1.Calls)
		}
		if dsp1.Reward != 200.0 {
			t.Errorf("Expected reward=200.0, got %.2f", dsp1.Reward)
		}
	} else {
		t.Error("dsp1 not found after update")
	}

	// Проверяем новый DSP
	if _, exists := loaded["dsp2"]; !exists {
		t.Error("dsp2 (new DSP) not found after update")
	}
}

func TestRedisStore_ExtractDSPFromKey(t *testing.T) {
	tests := []struct {
		key      string
		seg      string
		expected string
	}{
		{
			key:      "AA:SEG:US|iOS|mobile|banner:dsp1",
			seg:      "US|iOS|mobile|banner",
			expected: "dsp1",
		},
		{
			key:      "AA:SEG:RU|Android|tablet|video:google_adx",
			seg:      "RU|Android|tablet|video",
			expected: "google_adx",
		},
		{
			key:      "AA:SEG:test:dsp_name",
			seg:      "test",
			expected: "dsp_name",
		},
	}

	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			result := extractDSPFromKey(tt.key, tt.seg)
			if result != tt.expected {
				t.Errorf("Expected %s, got %s", tt.expected, result)
			}
		})
	}
}

func TestRedisStore_TTL(t *testing.T) {
	mr, err := miniredis.Run()
	if err != nil {
		t.Fatalf("Failed to start miniredis: %v", err)
	}
	defer mr.Close()

	rdb := redis.NewClient(&redis.Options{
		Addr: mr.Addr(),
	})
	defer rdb.Close()

	ttl := 1 * time.Second
	store := NewRedisStore(rdb, ttl)
	ctx := context.Background()

	seg := "US|iOS|mobile|banner"
	arms := policy.Arms{
		"dsp1": {Calls: 100, Reward: 150.0, LatencyMS: 50.0, WinRate: 0.45},
	}

	// Сохраняем с TTL
	if err := store.SaveArms(ctx, seg, arms); err != nil {
		t.Fatalf("Failed to save arms: %v", err)
	}

	// Проверяем, что данные есть
	loaded, err := store.LoadArms(ctx, seg)
	if err != nil {
		t.Fatalf("Failed to load arms: %v", err)
	}
	if len(loaded) != 1 {
		t.Errorf("Expected 1 arm, got %d", len(loaded))
	}

	// Ждем истечения TTL (в реальном тесте используем Fast-forward miniredis)
	mr.FastForward(2 * time.Second)

	// Проверяем, что данные удалились
	loaded, err = store.LoadArms(ctx, seg)
	if err != nil {
		t.Fatalf("Failed to load arms after TTL: %v", err)
	}
	if len(loaded) != 0 {
		t.Errorf("Expected empty arms after TTL, got %d", len(loaded))
	}
}
