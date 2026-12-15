package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mc_web_console_api/internal/config"
	"mc_web_console_api/internal/service"

	"github.com/labstack/echo/v4"
)

// fakeIAM 레지스트리 조회(POST /api/mcmp-apis/list)와 토큰 갱신 호출 수를 센다.
type fakeIAM struct {
	srv          *httptest.Server
	mode         atomic.Value // "ok" | "fail" | "empty" | "hang" | "unauthorized"
	listCalls    atomic.Int64
	refreshCalls atomic.Int64
	backendCalls atomic.Int64
	hang         time.Duration
}

func newFakeIAM(t *testing.T, mode string) *fakeIAM {
	t.Helper()
	f := &fakeIAM{hang: 30 * time.Second}
	f.mode.Store(mode)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/mcmp-apis/list", func(w http.ResponseWriter, r *http.Request) {
		f.listCalls.Add(1)
		switch f.mode.Load().(string) {
		case "fail":
			w.WriteHeader(http.StatusInternalServerError)
		case "unauthorized":
			w.WriteHeader(http.StatusUnauthorized)
		case "empty":
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"Services": map[string]interface{}{}})
		case "hang":
			select {
			case <-time.After(f.hang):
			case <-r.Context().Done():
			}
			w.WriteHeader(http.StatusGatewayTimeout)
		default:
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
		}
	})
	mux.HandleFunc("/api/auth/refresh", func(w http.ResponseWriter, r *http.Request) {
		f.refreshCalls.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	})
	backend := func(w http.ResponseWriter, r *http.Request) {
		f.backendCalls.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]string{"ok": "true"})
	}
	mux.HandleFunc("/ping", backend)
	mux.HandleFunc("/only", backend)
	mux.HandleFunc("/backend/ping", backend)
	mux.HandleFunc("/backend/only", backend)
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeIAM) setMode(m string) { f.mode.Store(m) }

func newRegistryTestConfig(f *fakeIAM) *config.Config {
	return &config.Config{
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
				},
				"mc-infra-manager": {
					"Ping": {Method: "get", ResourcePath: "/ping"},
				},
			},
		},
		RegistryCache: service.NewRegistryCache(60 * time.Second),
	}
}

// doProxy SubsystemAnyController 한 번 호출
func doProxy(cfg *config.Config, subsystem, op string) int {
	e := echo.New()
	req := httptest.NewRequest(http.MethodPost, "/api/"+subsystem+"/"+op, nil)
	req.Header.Set("Authorization", "Bearer test-access")
	req.AddCookie(&http.Cookie{Name: "RefreshToken", Value: "test-refresh"})
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.SetParamNames("subsystemName", "operationId")
	c.SetParamValues(subsystem, op)
	c.Set("config", cfg)
	if err := SubsystemAnyController(c); err != nil {
		if he, ok := err.(*echo.HTTPError); ok {
			return he.Code
		}
		return 500
	}
	return rec.Code
}

func doApiHosts(cfg *config.Config) int {
	e := echo.New()
	req := httptest.NewRequest(http.MethodPost, "/api/getapihosts", nil)
	req.Header.Set("Authorization", "Bearer test-access")
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.Set("config", cfg)
	_ = GetApiHosts(c)
	return rec.Code
}

func runConcurrent(n int, fn func()) {
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func() { defer wg.Done(); fn() }()
	}
	wg.Wait()
}

// WEB-BUG-152: IAM 모드에서 레지스트리(POST /api/mcmp-apis/list) 조회 횟수
// 수정 전 측정: 실패 시 순차 50건=50회, 동시 50건=50회, getapihosts 20건=20회, 401 20건=조회 20+토큰 갱신 20회,
// 빈 목록 50건=50회, 정상 동시 50건(콜드)=19회, 프록시된 ListMcmpApisServices 1건=2회, 응답 없는 레지스트리=제한 없음

func TestRegistryLookup_FailingRegistryLookedUpOncePerRetryInterval(t *testing.T) {
	f := newFakeIAM(t, "fail")
	cfg := newRegistryTestConfig(f)

	for i := 0; i < 50; i++ {
		if code := doProxy(cfg, "mc-infra-manager", "Ping"); code != http.StatusOK {
			t.Fatalf("proxy status = %d, want 200 (api.yaml fallback)", code)
		}
	}
	runConcurrent(50, func() { doProxy(cfg, "mc-infra-manager", "Ping") })
	for i := 0; i < 20; i++ {
		doApiHosts(cfg)
	}
	doProxy(cfg, "mc-infra-manager", "OnlyInRegistry")
	if got := f.listCalls.Load(); got != 1 {
		t.Fatalf("registry lookups = %d, want 1 within the retry interval", got)
	}
	if got := f.backendCalls.Load(); got != 100 {
		t.Fatalf("backend calls = %d, want 100", got)
	}
}

func TestRegistryLookup_UnauthorizedDoesNotRepeatTokenRefresh(t *testing.T) {
	f := newFakeIAM(t, "unauthorized")
	cfg := newRegistryTestConfig(f)
	for i := 0; i < 20; i++ {
		doProxy(cfg, "mc-infra-manager", "Ping")
	}
	if l, r := f.listCalls.Load(), f.refreshCalls.Load(); l != 1 || r != 1 {
		t.Fatalf("lookups=%d loginrefresh=%d, want 1 and 1", l, r)
	}
}

func TestRegistryLookup_EmptyListCachedAsFailure(t *testing.T) {
	f := newFakeIAM(t, "empty")
	cfg := newRegistryTestConfig(f)
	for i := 0; i < 50; i++ {
		doProxy(cfg, "mc-infra-manager", "Ping")
	}
	if got := f.listCalls.Load(); got != 1 {
		t.Fatalf("registry lookups = %d, want 1", got)
	}
}

func TestRegistryLookup_ColdConcurrentRequestsShareOneLookup(t *testing.T) {
	f := newFakeIAM(t, "ok")
	cfg := newRegistryTestConfig(f)
	runConcurrent(50, func() { doProxy(cfg, "mc-infra-manager", "Ping") })
	if got := f.listCalls.Load(); got != 1 {
		t.Fatalf("registry lookups = %d, want 1", got)
	}
	// 레지스트리 BaseURL(/backend)로 프록시됐는지
	if code := doProxy(cfg, "mc-infra-manager", "OnlyInRegistry"); code != http.StatusOK {
		t.Fatalf("registry-only action status = %d, want 200", code)
	}
}

func TestRegistryLookup_ProxiedListMcmpApisServicesIsNotLookedUpTwice(t *testing.T) {
	f := newFakeIAM(t, "ok")
	cfg := newRegistryTestConfig(f)
	doProxy(cfg, "mc-iam-manager", "ListMcmpApisServices")
	if got := f.listCalls.Load(); got != 1 {
		t.Fatalf("registry lookups = %d, want 1 (the proxied call itself)", got)
	}
	// 통과한 응답이 캐시에 저장돼 다음 요청은 조회하지 않는다
	doProxy(cfg, "mc-infra-manager", "Ping")
	if got := f.listCalls.Load(); got != 1 {
		t.Fatalf("registry lookups = %d, want 1", got)
	}
}

func TestRegistryLookup_HangingRegistryIsBounded(t *testing.T) {
	f := newFakeIAM(t, "hang")
	cfg := newRegistryTestConfig(f)
	cfg.RegistryCache.(*service.RegistryCache).WithRetryPolicy(time.Minute, time.Minute, 200*time.Millisecond)

	start := time.Now()
	runConcurrent(10, func() { doProxy(cfg, "mc-infra-manager", "Ping") })
	if el := time.Since(start); el > 2*time.Second {
		t.Fatalf("requests blocked %v by a hanging registry", el)
	}
	start = time.Now()
	for i := 0; i < 20; i++ {
		doProxy(cfg, "mc-infra-manager", "Ping")
	}
	if el := time.Since(start); el > time.Second {
		t.Fatalf("requests after timeout took %v, should not wait again", el)
	}
	if got := f.listCalls.Load(); got != 1 {
		t.Fatalf("registry lookups = %d, want 1", got)
	}
}

func TestRegistryLookup_RecoversAfterRegistryComesBack(t *testing.T) {
	f := newFakeIAM(t, "fail")
	cfg := newRegistryTestConfig(f)
	cfg.RegistryCache.(*service.RegistryCache).WithRetryPolicy(100*time.Millisecond, 100*time.Millisecond, time.Second)

	doProxy(cfg, "mc-infra-manager", "Ping")
	f.setMode("ok")
	if code := doProxy(cfg, "mc-infra-manager", "OnlyInRegistry"); code != http.StatusNotFound {
		t.Fatalf("before retry interval registry-only action = %d, want 404", code)
	}
	time.Sleep(150 * time.Millisecond)
	if code := doProxy(cfg, "mc-infra-manager", "OnlyInRegistry"); code != http.StatusOK {
		t.Fatalf("after recovery registry-only action = %d, want 200", code)
	}
	if got := f.listCalls.Load(); got != 2 {
		t.Fatalf("registry lookups = %d, want 2", got)
	}
}

func TestRegistryLookup_SelfModeNeverLooksUp(t *testing.T) {
	f := newFakeIAM(t, "ok")
	cfg := newRegistryTestConfig(f)
	cfg.MCIAM.Use = false
	for i := 0; i < 10; i++ {
		doProxy(cfg, "mc-infra-manager", "Ping")
		doApiHosts(cfg)
	}
	if got := f.listCalls.Load(); got != 0 {
		t.Fatalf("registry lookups in self mode = %d, want 0", got)
	}
}
