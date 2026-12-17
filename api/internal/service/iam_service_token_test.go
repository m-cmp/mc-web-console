package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mc_web_console_api/internal/config"
)

// fakeLogin mc-iam-manager POST /api/auth/login 흉내. 로그인할 때마다 다른 토큰을 준다.
type fakeLogin struct {
	srv       *httptest.Server
	calls     atomic.Int64
	status    atomic.Int64
	expiresIn atomic.Int64 // 0이면 expires_in 생략
	delay     time.Duration
	lastBody  atomic.Value
}

func newFakeLogin(t *testing.T) *fakeLogin {
	t.Helper()
	f := &fakeLogin{}
	f.status.Store(http.StatusOK)
	f.expiresIn.Store(300)
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := f.calls.Add(1)
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.lastBody.Store(body)
		if f.delay > 0 {
			time.Sleep(f.delay)
		}
		if st := int(f.status.Load()); st != http.StatusOK {
			w.WriteHeader(st)
			_, _ = w.Write([]byte(`{"error":"Authentication failed"}`))
			return
		}
		resp := map[string]interface{}{"access_token": fmt.Sprintf("svc-token-%d", n), "token_type": "Bearer"}
		if e := f.expiresIn.Load(); e > 0 {
			resp["expires_in"] = e
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func TestIAMServiceToken_LoginOnceAndReuseUntilExpiry(t *testing.T) {
	f := newFakeLogin(t)
	ts := NewIAMServiceToken(f.srv.URL, "svc-id", "svc-pw", nil)

	for i := 0; i < 5; i++ {
		tok, err := ts.Token(context.Background())
		if err != nil || tok != "svc-token-1" {
			t.Fatalf("Token() = %q, %v; want svc-token-1", tok, err)
		}
	}
	if got := f.calls.Load(); got != 1 {
		t.Fatalf("login calls = %d, want 1", got)
	}
	body, _ := f.lastBody.Load().(map[string]string)
	if body["id"] != "svc-id" || body["password"] != "svc-pw" {
		t.Fatalf("login body = %v, want id/password", body)
	}
}

func TestIAMServiceToken_ReloginWhenExpired(t *testing.T) {
	f := newFakeLogin(t)
	f.expiresIn.Store(1) // 만료 여유(margin)보다 짧으면 매번 다시 로그인
	ts := NewIAMServiceToken(f.srv.URL, "svc-id", "svc-pw", nil)

	t1, _ := ts.Token(context.Background())
	t2, _ := ts.Token(context.Background())
	if t1 == t2 {
		t.Fatalf("expired token reused: %q", t1)
	}
	if got := f.calls.Load(); got != 2 {
		t.Fatalf("login calls = %d, want 2", got)
	}
}

func TestIAMServiceToken_ExpiryFromJWTWhenExpiresInMissing(t *testing.T) {
	exp := time.Now().Add(10 * time.Minute).Unix()
	payload := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(`{"exp":%d}`, exp)))
	jwt := "eyJhbGciOiJSUzI1NiJ9." + payload + ".sig"
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": jwt})
	}))
	defer srv.Close()

	ts := NewIAMServiceToken(srv.URL, "svc-id", "svc-pw", nil)
	for i := 0; i < 3; i++ {
		if tok, err := ts.Token(context.Background()); err != nil || tok != jwt {
			t.Fatalf("Token() = %q, %v", tok, err)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("login calls = %d, want 1 (exp from JWT)", got)
	}
}

func TestIAMServiceToken_InvalidateForcesRelogin(t *testing.T) {
	f := newFakeLogin(t)
	ts := NewIAMServiceToken(f.srv.URL, "svc-id", "svc-pw", nil)

	t1, _ := ts.Token(context.Background())
	ts.Invalidate("some-other-token") // 다른 토큰이면 무시
	if t2, _ := ts.Token(context.Background()); t2 != t1 {
		t.Fatalf("token changed after invalidating a different token")
	}
	ts.Invalidate(t1)
	t3, _ := ts.Token(context.Background())
	if t3 == t1 {
		t.Fatalf("token not renewed after Invalidate")
	}
	if got := f.calls.Load(); got != 2 {
		t.Fatalf("login calls = %d, want 2", got)
	}
}

func TestIAMServiceToken_LoginFailureReturnsErrorWithoutSecrets(t *testing.T) {
	f := newFakeLogin(t)
	f.status.Store(http.StatusUnauthorized)
	ts := NewIAMServiceToken(f.srv.URL, "svc-id", "very-secret-pw", nil)

	_, err := ts.Token(context.Background())
	if err == nil {
		t.Fatal("Token() error = nil, want login failure")
	}
	if strings.Contains(err.Error(), "very-secret-pw") {
		t.Fatalf("error leaks password: %v", err)
	}
	// 실패는 캐시하지 않는다(재시도 간격은 RegistryCache가 관리)
	f.status.Store(http.StatusOK)
	if tok, err := ts.Token(context.Background()); err != nil || tok == "" {
		t.Fatalf("Token() after recovery = %q, %v", tok, err)
	}
}

func TestIAMServiceToken_ConcurrentCallersLoginOnce(t *testing.T) {
	f := newFakeLogin(t)
	f.delay = 50 * time.Millisecond
	ts := NewIAMServiceToken(f.srv.URL, "svc-id", "svc-pw", nil)

	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := ts.Token(context.Background()); err != nil {
				t.Errorf("Token() error: %v", err)
			}
		}()
	}
	wg.Wait()
	if got := f.calls.Load(); got != 1 {
		t.Fatalf("login calls = %d, want 1", got)
	}
}

func TestSetupRegistryTokenSource(t *testing.T) {
	newCfg := func(use bool, id, pw string) *config.Config {
		return &config.Config{
			MCIAM: config.MCIAMConfig{Use: use, ServiceID: id, ServicePassword: pw},
			ApiSpec: &config.ApiSpec{
				Services: map[string]config.Service{"mc-iam-manager": {BaseURL: "http://iam.invalid"}},
				ServiceActions: map[string]map[string]config.ActionSpec{
					"mc-iam-manager": {"Login": {Method: "post", ResourcePath: "/api/auth/login"}},
				},
			},
		}
	}

	t.Run("service account", func(t *testing.T) {
		cfg := newCfg(true, "svc-id", "secret-pw")
		msg := SetupRegistryTokenSource(cfg)
		if cfg.RegistryTokenSource == nil {
			t.Fatal("RegistryTokenSource = nil, want service account source")
		}
		if !strings.Contains(msg, "service account") || strings.Contains(msg, "secret-pw") {
			t.Fatalf("log = %q", msg)
		}
	})
	t.Run("env not set keeps user token", func(t *testing.T) {
		cfg := newCfg(true, "", "")
		msg := SetupRegistryTokenSource(cfg)
		if cfg.RegistryTokenSource != nil {
			t.Fatal("RegistryTokenSource set without env")
		}
		if !strings.Contains(msg, "user token") {
			t.Fatalf("log = %q", msg)
		}
	})
	t.Run("only id set keeps user token", func(t *testing.T) {
		cfg := newCfg(true, "svc-id", "")
		msg := SetupRegistryTokenSource(cfg)
		if cfg.RegistryTokenSource != nil || !strings.Contains(msg, "MC_WEB_CONSOLE_IAM_SERVICE_PASSWORD") {
			t.Fatalf("source=%v log=%q", cfg.RegistryTokenSource, msg)
		}
	})
	t.Run("self mode does nothing", func(t *testing.T) {
		cfg := newCfg(false, "svc-id", "secret-pw")
		if msg := SetupRegistryTokenSource(cfg); cfg.RegistryTokenSource != nil || msg != "" {
			t.Fatalf("self mode source=%v log=%q", cfg.RegistryTokenSource, msg)
		}
	})
}
