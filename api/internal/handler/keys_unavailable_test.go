package handler

import (
	"bytes"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"mc_web_console_api/internal/config"
	"mc_web_console_api/internal/middleware"
	"mc_web_console_api/pkg/errors"

	"github.com/labstack/echo/v4"
)

// protectedRoutes main.go 에서 ProxyAuthMiddleware(또는 IAM 모드의 AuthMiddleware)를 거치는 라우트
var protectedRoutes = []struct{ method, path string }{
	{http.MethodPost, "/api/verifytoken"},
	{http.MethodPost, "/api/getapihosts"},
	{http.MethodPost, "/api/disklookup"},
	{http.MethodGet, "/api/async-requests"},
	{http.MethodGet, "/api/admin/setup-yaml-check"},
	{http.MethodPost, "/api/mc-infra-manager/GetAllInfra"},
	{http.MethodGet, "/api/hello"},
	{http.MethodPost, "/api/auth/validate"},
	{http.MethodGet, "/api/auth/userinfo"},
	{http.MethodPost, "/api/auth/logout"},
}

// newProtectedRoutesServer main.go 와 같은 위치에 같은 인증 미들웨어를 두고, 핸들러는 실행 수만 센다.
func newProtectedRoutesServer(cfg *config.Config, executed *int) *echo.Echo {
	h := func(c echo.Context) error {
		*executed++
		return c.NoContent(http.StatusOK)
	}
	e := echo.New()
	e.HTTPErrorHandler = errors.CustomErrorHandler
	e.Use(func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			c.Set("config", cfg)
			return next(c)
		}
	})
	api := e.Group("/api")
	auth := api.Group("/auth")
	auth.POST("/login", h)
	auth.POST("/refresh", h)
	auth.POST("/signup", h)
	authProtected := api.Group("/auth")
	authProtected.Use(middleware.AuthMiddleware)
	authProtected.POST("/validate", h)
	authProtected.POST("/logout", h)
	authProtected.GET("/userinfo", h)
	protect := middleware.ProxyAuthMiddleware
	api.POST("/disklookup", h, protect)
	api.POST("/getapihosts", h, protect)
	api.POST("/verifytoken", h, protect)
	asyncReq := api.Group("/async-requests", protect)
	asyncReq.GET("", h)
	adminBFF := api.Group("/admin", protect)
	adminBFF.GET("/setup-yaml-check", h)
	api.Any("/:subsystemName/:operationId", h, protect)
	test := api.Group("", protect)
	test.GET("/hello", h)
	return e
}

func closedBaseURL(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	return "http://" + addr
}

func iamCfg(baseURL string, withCerts bool) *config.Config {
	actions := map[string]config.ActionSpec{}
	if withCerts {
		actions["Getcerts"] = config.ActionSpec{Method: "get", ResourcePath: "/api/auth/certs"}
	}
	return &config.Config{
		MCIAM: config.MCIAMConfig{Use: true},
		ApiSpec: &config.ApiSpec{
			Services:       map[string]config.Service{"mc-iam-manager": {BaseURL: baseURL}},
			ServiceActions: map[string]map[string]config.ActionSpec{"mc-iam-manager": actions},
		},
	}
}

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &buf
}

// 공개키를 한 번도 받지 못했고 조회도 실패하면 공유 미들웨어를 쓰는 모든 라우트가 503이다(결정 2 A).
func TestProtectedRoutes_KeysUnavailable503(t *testing.T) {
	key := newRSAKey(t)
	logs := captureLog(t)
	executed := 0
	e := newProtectedRoutesServer(iamCfg(closedBaseURL(t), true), &executed)

	// 시간이 맞는 토큰(서명 확인 불가) → 503
	token := signIAMToken(t, key, "kid-unavailable-marker", iamClaims("alice", time.Hour))
	for _, rt := range protectedRoutes {
		t.Run(rt.path, func(t *testing.T) {
			code, body := callAuth(e, rt.method, rt.path, "Bearer "+token, "")
			if code != http.StatusServiceUnavailable {
				t.Fatalf("code = %d, want 503", code)
			}
			status, _ := body["status"].(map[string]interface{})
			if _, ok := body["responseData"]; !ok || body["responseData"] != nil || status["code"] != float64(503) || status["message"] == "" {
				t.Fatalf("body = %v, want CommonResponse 503", body)
			}
		})
	}
	// 키가 없어도 만료·형식 오류·토큰 없음은 401
	expired := signIAMToken(t, key, "kid-unavailable-marker", iamClaims("alice", -time.Minute))
	for _, rt := range protectedRoutes {
		for name, header := range map[string]string{"no token": "", "malformed": "Bearer abc.def.ghi", "expired": "Bearer " + expired} {
			t.Run(rt.path+"/"+name, func(t *testing.T) {
				if code, _ := callAuth(e, rt.method, rt.path, header, ""); code != http.StatusUnauthorized {
					t.Fatalf("code = %d, want 401", code)
				}
			})
		}
	}
	// 공개 경로는 그대로
	for _, p := range []string{"/api/auth/login", "/api/auth/refresh", "/api/auth/signup"} {
		if code, _ := callAuth(e, http.MethodPost, p, "", ""); code != http.StatusOK {
			t.Fatalf("%s: code = %d, want 200", p, code)
		}
	}
	if executed != 3 {
		t.Fatalf("handlers executed = %d, want 3 (public routes only)", executed)
	}
	out := logs.String()
	if strings.Contains(out, token) || strings.Contains(out, "kid-unavailable-marker") || strings.Contains(out, strings.Split(token, ".")[0]) {
		t.Fatalf("log contains token or kid: %q", out)
	}
	if !strings.Contains(out, "unavailable") {
		t.Fatalf("log does not record unavailable keys: %q", out)
	}
}

// Getcerts 설정 누락은 503이 아니라 기존처럼 500이다.
func TestProtectedRoutes_CertsConfigMissing500(t *testing.T) {
	key := newRSAKey(t)
	executed := 0
	e := newProtectedRoutesServer(iamCfg(closedBaseURL(t), false), &executed)
	token := signIAMToken(t, key, authTestKid, iamClaims("alice", time.Hour))
	for _, rt := range protectedRoutes {
		if code, _ := callAuth(e, rt.method, rt.path, "Bearer "+token, ""); code != http.StatusInternalServerError {
			t.Fatalf("%s: code = %d, want 500", rt.path, code)
		}
	}
	if executed != 0 {
		t.Fatalf("handlers executed = %d", executed)
	}
}

// 공개키를 받은 뒤 IAM이 꺼지면 아는 kid는 통과, 모르는 kid는 401 (503 아님).
func TestProtectedRoutes_StoredKeysIAMDown(t *testing.T) {
	key, otherKey := newRSAKey(t), newRSAKey(t)
	up := true
	certs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		json.NewEncoder(w).Encode(map[string]interface{}{"keys": []map[string]string{jwkOf(authTestKid, key)}})
	}))
	defer certs.Close()
	executed := 0
	e := newProtectedRoutesServer(iamCfg(certs.URL, true), &executed)
	valid := "Bearer " + signIAMToken(t, key, authTestKid, iamClaims("alice", time.Hour))
	if code, _ := callAuth(e, http.MethodPost, "/api/verifytoken", valid, ""); code != http.StatusOK {
		t.Fatalf("warm-up: code = %d", code)
	}
	up = false
	forged := "Bearer " + signIAMToken(t, otherKey, "forged-kid", iamClaims("alice", time.Hour))
	for _, rt := range protectedRoutes {
		if code, _ := callAuth(e, rt.method, rt.path, valid, ""); code != http.StatusOK {
			t.Fatalf("%s valid: code = %d, want 200", rt.path, code)
		}
		if code, _ := callAuth(e, rt.method, rt.path, forged, ""); code != http.StatusUnauthorized {
			t.Fatalf("%s forged kid: code = %d, want 401", rt.path, code)
		}
	}
	if want := 1 + len(protectedRoutes); executed != want {
		t.Fatalf("executed = %d, want %d", executed, want)
	}
}

func jwkOf(kid string, key *rsa.PrivateKey) map[string]string {
	return map[string]string{
		"kid": kid, "kty": "RSA", "alg": "RS256", "use": "sig",
		"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
		"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
	}
}
