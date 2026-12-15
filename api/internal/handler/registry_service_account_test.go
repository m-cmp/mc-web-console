package handler

import (
	"context"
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
	"mc_web_console_api/internal/service"
)

// WEB-BUG-154: 레지스트리 조회를 서비스 계정(IAM 로그인 토큰)으로 한다.
// fakeIAMAuth 는 platformAdmin 전용 레지스트리를 흉내 낸다: 서비스 계정 토큰만 200, 그 밖의 토큰은 403,
// 무효화된(만료된) 서비스 토큰은 401.
type fakeIAMAuth struct {
	srv          *httptest.Server
	loginCalls   atomic.Int64
	listCalls    atomic.Int64
	refreshCalls atomic.Int64
	loginStatus  atomic.Int64
	loginDelay   time.Duration

	mu       sync.Mutex
	valid    map[string]bool // 유효한 서비스 토큰
	lastAuth []string        // 레지스트리 조회에 쓰인 Authorization 헤더
}

func newFakeIAMAuth(t *testing.T) *fakeIAMAuth {
	t.Helper()
	f := &fakeIAMAuth{valid: map[string]bool{}}
	f.loginStatus.Store(http.StatusOK)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/auth/login", func(w http.ResponseWriter, r *http.Request) {
		n := f.loginCalls.Add(1)
		if f.loginDelay > 0 {
			time.Sleep(f.loginDelay)
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if st := int(f.loginStatus.Load()); st != http.StatusOK || body["id"] != "svc-id" || body["password"] != "svc-pw" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		tok := fmt.Sprintf("svc-token-%d", n)
		f.mu.Lock()
		f.valid[tok] = true
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"access_token": tok, "expires_in": 300})
	})
	mux.HandleFunc("/api/auth/refresh", func(w http.ResponseWriter, r *http.Request) {
		f.refreshCalls.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	})
	mux.HandleFunc("/api/mcmp-apis/list", func(w http.ResponseWriter, r *http.Request) {
		f.listCalls.Add(1)
		auth := r.Header.Get("Authorization")
		f.mu.Lock()
		f.lastAuth = append(f.lastAuth, auth)
		ok := len(auth) > 7 && f.valid[auth[7:]]
		known := strings.HasPrefix(auth, "Bearer svc-")
		f.mu.Unlock()
		switch {
		case ok:
		case known:
			w.WriteHeader(http.StatusUnauthorized) // 만료된 서비스 토큰
			return
		default:
			w.WriteHeader(http.StatusForbidden) // 일반 사용자 토큰
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"Services": map[string]interface{}{
				"mc-infra-manager": map[string]interface{}{"BaseURL": f.srv.URL + "/backend", "Auth": map[string]string{"Type": "basic"}},
			},
			"ServiceActions": map[string]interface{}{
				"mc-infra-manager": map[string]interface{}{
					"Ping":           map[string]string{"Method": "get", "ResourcePath": "/ping"},
					"OnlyInRegistry": map[string]string{"Method": "get", "ResourcePath": "/only"},
				},
			},
		})
	})
	backend := func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"ok": "true"})
	}
	mux.HandleFunc("/ping", backend)
	mux.HandleFunc("/backend/ping", backend)
	mux.HandleFunc("/backend/only", backend)
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

// expire 발급한 서비스 토큰을 모두 무효로 만든다(IAM 쪽 만료·세션 종료 흉내)
func (f *fakeIAMAuth) expire() {
	f.mu.Lock()
	f.valid = map[string]bool{}
	f.mu.Unlock()
}

func (f *fakeIAMAuth) auths() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.lastAuth...)
}

func newServiceAccountConfig(f *fakeIAMAuth, withServiceAccount bool) *config.Config {
	cfg := &config.Config{
		MCIAM: config.MCIAMConfig{Use: true, UseRegistryURL: true},
		ApiSpec: &config.ApiSpec{
			Services: map[string]config.Service{
				"mc-iam-manager":   {BaseURL: f.srv.URL, Auth: config.AuthConfig{Type: "bearer"}},
				"mc-infra-manager": {BaseURL: f.srv.URL, Auth: config.AuthConfig{Type: "basic"}},
			},
			ServiceActions: map[string]map[string]config.ActionSpec{
				"mc-iam-manager": {
					"ListMcmpApisServices": {Method: "post", ResourcePath: "/api/mcmp-apis/list"},
					"Loginrefresh":         {Method: "post", ResourcePath: "/api/auth/refresh"},
					"Login":                {Method: "post", ResourcePath: "/api/auth/login"},
				},
				"mc-infra-manager": {
					"Ping": {Method: "get", ResourcePath: "/ping"},
				},
			},
		},
		RegistryCache: service.NewRegistryCache(60 * time.Second),
	}
	if withServiceAccount {
		cfg.MCIAM.ServiceID = "svc-id"
		cfg.MCIAM.ServicePassword = "svc-pw"
		service.SetupRegistryTokenSource(cfg)
	}
	return cfg
}

// 일반 사용자 토큰(403)이어도 서비스 계정으로 조회해 레지스트리가 반영된다. 사용자 RefreshToken 은 쓰지 않는다.
func TestServiceAccount_RegistryLoadedEvenIfUserTokenForbidden(t *testing.T) {
	f := newFakeIAMAuth(t)
	cfg := newServiceAccountConfig(f, true)

	if code := doProxy(cfg, "mc-infra-manager", "OnlyInRegistry"); code != http.StatusOK {
		t.Fatalf("registry-only action = %d, want 200 (registry loaded via service account)", code)
	}
	for _, a := range f.auths() {
		if a == "Bearer test-access" {
			t.Fatalf("registry looked up with the user token")
		}
	}
	if r := f.refreshCalls.Load(); r != 0 {
		t.Fatalf("loginrefresh calls = %d, want 0 (user RefreshToken must not be used)", r)
	}
	if l := f.loginCalls.Load(); l != 1 {
		t.Fatalf("login calls = %d, want 1", l)
	}
}

// getapihosts 도 서비스 계정으로 조회한다
func TestServiceAccount_ApiHostsUsesServiceAccount(t *testing.T) {
	f := newFakeIAMAuth(t)
	cfg := newServiceAccountConfig(f, true)
	doApiHosts(cfg)
	if got := cfg.RegistryCache.GetAllServices(); got["mc-infra-manager"].BaseURL != f.srv.URL+"/backend" {
		t.Fatalf("registry not loaded via getapihosts: %v", got)
	}
}

// 동시 요청(콜드)에서도 로그인·조회는 한 번
func TestServiceAccount_ConcurrentColdRequestsLoginOnce(t *testing.T) {
	f := newFakeIAMAuth(t)
	f.loginDelay = 30 * time.Millisecond
	cfg := newServiceAccountConfig(f, true)
	runConcurrent(50, func() { doProxy(cfg, "mc-infra-manager", "Ping") })
	if l, n := f.loginCalls.Load(), f.listCalls.Load(); l != 1 || n != 1 {
		t.Fatalf("login=%d lookups=%d, want 1 and 1", l, n)
	}
}

// 캐시된 서비스 토큰을 재사용한다(재조회 때 다시 로그인하지 않음)
func TestServiceAccount_TokenReusedAcrossRefreshes(t *testing.T) {
	f := newFakeIAMAuth(t)
	cfg := newServiceAccountConfig(f, true)
	doProxy(cfg, "mc-infra-manager", "Ping")
	cfg.RegistryCache.Invalidate()
	doProxy(cfg, "mc-infra-manager", "Ping")
	if l, n := f.loginCalls.Load(), f.listCalls.Load(); l != 1 || n != 2 {
		t.Fatalf("login=%d lookups=%d, want 1 and 2", l, n)
	}
}

// 서비스 토큰이 401 이면 한 번 다시 로그인하고 재시도한다
func TestServiceAccount_UnauthorizedTriggersOneRelogin(t *testing.T) {
	f := newFakeIAMAuth(t)
	cfg := newServiceAccountConfig(f, true)
	doProxy(cfg, "mc-infra-manager", "Ping")
	f.expire()
	cfg.RegistryCache.Invalidate()
	if code := doProxy(cfg, "mc-infra-manager", "OnlyInRegistry"); code != http.StatusOK {
		t.Fatalf("after relogin registry-only action = %d, want 200", code)
	}
	if l, n := f.loginCalls.Load(), f.listCalls.Load(); l != 2 || n != 3 {
		t.Fatalf("login=%d lookups=%d, want 2 and 3", l, n)
	}
}

// 로그인이 계속 실패하면 RegistryCache 재시도 간격을 따른다(요청마다 로그인하지 않음), api.yaml 로 동작
func TestServiceAccount_LoginFailureFollowsBackoff(t *testing.T) {
	f := newFakeIAMAuth(t)
	f.loginStatus.Store(http.StatusUnauthorized)
	cfg := newServiceAccountConfig(f, true)
	for i := 0; i < 20; i++ {
		if code := doProxy(cfg, "mc-infra-manager", "Ping"); code != http.StatusOK {
			t.Fatalf("proxy = %d, want 200 (api.yaml fallback)", code)
		}
	}
	if l, n, r := f.loginCalls.Load(), f.listCalls.Load(), f.refreshCalls.Load(); l != 1 || n != 0 || r != 0 {
		t.Fatalf("login=%d lookups=%d refresh=%d, want 1, 0, 0", l, n, r)
	}
}

// 재로그인 후에도 401 이면 실패로 기록하고 더 반복하지 않는다
func TestServiceAccount_PersistentUnauthorizedRetriesOnce(t *testing.T) {
	f := newFakeIAMAuth(t)
	cfg := newServiceAccountConfig(f, true)
	cfg.RegistryTokenSource = staticTokenSource{"svc-revoked"} // 로그인해도 늘 같은(무효) 토큰
	for i := 0; i < 10; i++ {
		doProxy(cfg, "mc-infra-manager", "Ping")
	}
	if n := f.listCalls.Load(); n != 2 {
		t.Fatalf("lookups = %d, want 2 (one retry after relogin)", n)
	}
}

type staticTokenSource struct{ tok string }

func (s staticTokenSource) Token(context.Context) (string, error) {
	return s.tok, nil
}
func (s staticTokenSource) Invalidate(string) {}

// env 미설정이면 지금처럼 사용자 토큰으로 조회한다(하위 호환): 일반 사용자면 403 → api.yaml
func TestServiceAccount_NotConfiguredUsesUserToken(t *testing.T) {
	f := newFakeIAMAuth(t)
	cfg := newServiceAccountConfig(f, false)
	if code := doProxy(cfg, "mc-infra-manager", "OnlyInRegistry"); code != http.StatusNotFound {
		t.Fatalf("registry-only action = %d, want 404 (user token forbidden)", code)
	}
	if l := f.loginCalls.Load(); l != 0 {
		t.Fatalf("login calls = %d, want 0", l)
	}
	if a := f.auths(); len(a) != 1 || a[0] != "Bearer test-access" {
		t.Fatalf("registry auth = %v, want user token", a)
	}
}
