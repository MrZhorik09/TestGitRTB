package server

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	miniredis "github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	"gitlab.com/advertisingteam/AdvertisingTeam-project/rtb_exchange/internal/config"
)

// Регистрируем только нужные маршруты (урезанные версии) для теста age-gate.
func registerAgeRoutes(mux *http.ServeMux, cfg *config.Config, rdb *redis.Client, logf func(string, ...any)) {
	// /clk
	mux.HandleFunc("/clk", func(w http.ResponseWriter, r *http.Request) {
		dsp := r.URL.Query().Get("dsp")
		imp := r.URL.Query().Get("impid")
		enc := r.URL.Query().Get("orig")
		dstBytes, _ := base64.URLEncoding.DecodeString(enc)
		dst := string(dstBytes)

		ctx := r.Context()
		if dsp != "" && imp != "" {
			rdb.Incr(ctx, "CLK_ATTEMPT:"+dsp+":"+imp)
			rdb.Expire(ctx, "CLK_ATTEMPT:"+dsp+":"+imp, time.Hour)
		}
		// если age-gate включен и нет cookie — редирект на /age
		if cfg.Server.Age.Enabled {
			if _, err := r.Cookie("age_verified"); err != nil {
				type payload struct{ Dst, DSP, Imp string }
				nonce := "testnonce" // фикс для удобства проверок
				b, _ := json.Marshal(payload{Dst: dst, DSP: dsp, Imp: imp})
				rdb.Set(ctx, "AGE:N:"+nonce, string(b), 15*time.Minute)
				http.Redirect(w, r, "/age?nonce="+nonce, http.StatusFound)
				return
			}
		}
		// иначе «чистый» клик и редирект
		if dsp != "" && imp != "" {
			rdb.Incr(ctx, "CLK:"+dsp+":"+imp)
			rdb.Expire(ctx, "CLK:"+dsp+":"+imp, time.Hour)
		}
		http.Redirect(w, r, dst, http.StatusFound)
	})

	// /age — просто отдаём HTML
	mux.HandleFunc("/age", func(w http.ResponseWriter, r *http.Request) {
		nonce := r.URL.Query().Get("nonce")
		if nonce == "" {
			http.Error(w, "missing nonce", http.StatusBadRequest)
			return
		}
		rdb.Incr(r.Context(), "AGE:VIEW")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<html>Age Gate</html>"))
	})

	// /age/ok — ставим cookie, считаем клик, редиректим на dst
	mux.HandleFunc("/age/ok", func(w http.ResponseWriter, r *http.Request) {
		nonce := r.URL.Query().Get("nonce")
		raw, err := rdb.Get(r.Context(), "AGE:N:"+nonce).Result()
		if err != nil || raw == "" {
			http.Error(w, "expired", http.StatusGone)
			return
		}
		_ = rdb.Del(r.Context(), "AGE:N:"+nonce)

		var p struct{ Dst, DSP, Imp string }
		_ = json.Unmarshal([]byte(raw), &p)

		http.SetCookie(w, &http.Cookie{Name: "age_verified", Value: "1", Path: "/", MaxAge: 86400})
		if p.DSP != "" && p.Imp != "" {
			rdb.Incr(r.Context(), "AGE:YES")
			rdb.Incr(r.Context(), "CLK:"+p.DSP+":"+p.Imp)
			rdb.Expire(r.Context(), "CLK:"+p.DSP+":"+p.Imp, time.Hour)
		}
		http.Redirect(w, r, p.Dst, http.StatusFound)
	})

	// /age/no — блокируем
	mux.HandleFunc("/age/no", func(w http.ResponseWriter, r *http.Request) {
		if n := r.URL.Query().Get("nonce"); n != "" {
			rdb.Del(r.Context(), "AGE:N:"+n)
		}
		rdb.Incr(r.Context(), "AGE:NO")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("Access denied"))
	})
}

func TestAgeGate_FlowYes(t *testing.T) {
	// in-memory Redis
	mr, _ := miniredis.Run()
	defer mr.Close()
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})

	cfg := &config.Config{
		Server: config.ServerConfig{
			Age: config.AgeGateConfig{Enabled: true, MinAge: 18, RememberDays: 1},
		},
		Redis: config.RedisConfig{TTL: config.TTLConfig{ClkTTL: 3600}},
	}
	logf := func(string, ...any) {}

	mux := http.NewServeMux()
	registerAgeRoutes(mux, cfg, rdb, logf)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	dst := "https://example.org/"
	orig := base64.URLEncoding.EncodeToString([]byte(dst))

	cli := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse },
	}

	// 1) первый клик -> 302 на /age?nonce=...
	req1, _ := http.NewRequest("GET", srv.URL+"/clk?dsp=dspA&impid=imp1&orig="+url.QueryEscape(orig), nil)
	res1, _ := cli.Do(req1)
	if res1.StatusCode != http.StatusFound {
		t.Fatalf("want 302, got %d", res1.StatusCode)
	}
	loc1 := res1.Header.Get("Location")
	if !strings.HasPrefix(loc1, "/age?nonce=") {
		t.Fatalf("want redirect to /age?nonce=..., got %s", loc1)
	}
	if !mr.Exists("AGE:N:testnonce") {
		t.Fatalf("want AGE:N:testnonce in redis")
	}
	if v, _ := mr.Get("CLK:dspA:imp1"); v != "" {
		t.Fatalf("click must not be counted before age OK")
	}

	// 2) подтверждение возраста
	req2, _ := http.NewRequest("GET", srv.URL+"/age/ok?nonce=testnonce", nil)
	res2, _ := cli.Do(req2)
	if res2.StatusCode != http.StatusFound {
		t.Fatalf("want 302 from /age/ok, got %d", res2.StatusCode)
	}
	if res2.Header.Get("Location") != dst {
		t.Fatalf("want redirect to %s, got %s", dst, res2.Header.Get("Location"))
	}
	if setCookie := res2.Header.Get("Set-Cookie"); !strings.Contains(setCookie, "age_verified=1") {
		t.Fatalf("age_verified cookie not set")
	}
	if v, _ := mr.Get("CLK:dspA:imp1"); v != "1" {
		t.Fatalf("want CLK:dspA:imp1 == 1, got %s", v)
	}
	if mr.Exists("AGE:N:testnonce") {
		t.Fatalf("nonce must be deleted after /age/ok")
	}

	// 3) повторный клик с cookie -> сразу редирект и второй клик
	req3, _ := http.NewRequest("GET", srv.URL+"/clk?dsp=dspA&impid=imp1&orig="+url.QueryEscape(orig), nil)
	req3.Header.Set("Cookie", "age_verified=1")
	res3, _ := cli.Do(req3)
	if res3.StatusCode != http.StatusFound {
		t.Fatalf("want 302, got %d", res3.StatusCode)
	}
	if v, _ := mr.Get("CLK:dspA:imp1"); v != "2" {
		t.Fatalf("want CLK:dspA:imp1 == 2, got %s", v)
	}
}

func TestAgeGate_No(t *testing.T) {
	mr, _ := miniredis.Run()
	defer mr.Close()
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})

	cfg := &config.Config{Server: config.ServerConfig{Age: config.AgeGateConfig{Enabled: true}}}
	mux := http.NewServeMux()
	registerAgeRoutes(mux, cfg, rdb, func(string, ...any) {})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	// подготовим цель напрямую в miniredis (можно и через rdb.Set(context.Background(), ...))
	payload := `{"Dst":"https://example.org/","DSP":"dspA","Imp":"imp1"}`
	mr.Set("AGE:N:testnonce2", payload)

	cli := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}

	res, _ := cli.Get(srv.URL + "/age/no?nonce=testnonce2")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("want 200, got %d", res.StatusCode)
	}
	if v, _ := mr.Get("AGE:NO"); v != "1" {
		t.Fatalf("want AGE:NO == 1, got %s", v)
	}
	if mr.Exists("AGE:N:testnonce2") {
		t.Fatalf("nonce must be deleted after /age/no")
	}
}
