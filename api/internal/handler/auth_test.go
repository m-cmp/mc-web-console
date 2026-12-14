package handler

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"database/sql"
	"database/sql/driver"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"mc_web_console_api/internal/config"
	"mc_web_console_api/internal/middleware"
	"mc_web_console_api/internal/repository"
	"mc_web_console_api/pkg/errors"
	"mc_web_console_api/pkg/jwt"

	gojwt "github.com/golang-jwt/jwt/v5"
	"github.com/labstack/echo/v4"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const authTestKid = "auth-test-kid"

var authRoutes = []struct{ method, path string }{
	{http.MethodPost, "/api/auth/validate"},
	{http.MethodGet, "/api/auth/userinfo"},
	{http.MethodPost, "/api/auth/logout"},
}

// newAuthTestServer main.go와 같은 미들웨어로 인증 라우트와 프록시를 등록한다.
// infraHeaders에는 프록시가 mc-infra-manager로 보낸 요청 헤더가 쌓인다.
func newAuthTestServer(t *testing.T, useIAM bool, key *rsa.PublicKey, infraHeaders *[]http.Header) *echo.Echo {
	t.Helper()
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/auth/certs" && key != nil:
			json.NewEncoder(w).Encode(map[string]interface{}{"keys": []map[string]string{{
				"kid": authTestKid, "kty": "RSA", "alg": "RS256", "use": "sig",
				"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
				"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
			}}})
		case r.URL.Path == "/infra":
			*infraHeaders = append(*infraHeaders, r.Header.Clone())
			fmt.Fprint(w, "{}")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(backend.Close)

	cfg := &config.Config{
		MCIAM: config.MCIAMConfig{Use: useIAM},
		ApiSpec: &config.ApiSpec{
			Services: map[string]config.Service{
				"mc-iam-manager":   {BaseURL: backend.URL},
				"mc-infra-manager": {BaseURL: backend.URL},
			},
			ServiceActions: map[string]map[string]config.ActionSpec{
				"mc-iam-manager":   {"Getcerts": {Method: "get", ResourcePath: "/api/auth/certs"}},
				"mc-infra-manager": {"GetAllInfra": {Method: "get", ResourcePath: "/infra"}},
			},
		},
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
	authProtected := api.Group("/auth")
	authProtected.Use(middleware.AuthMiddleware)
	authProtected.POST("/validate", Validate)
	authProtected.POST("/logout", Logout)
	authProtected.GET("/userinfo", UserInfo)
	api.Any("/:subsystemName/:operationId", SubsystemAnyController, middleware.ProxyAuthMiddleware)
	return e
}

func callAuth(e *echo.Echo, method, path, authHeader, credHolder string) (int, map[string]interface{}) {
	req := httptest.NewRequest(method, path, nil)
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	if credHolder != "" {
		req.Header.Set("x-credential-holder", credHolder)
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	var body map[string]interface{}
	json.Unmarshal(rec.Body.Bytes(), &body)
	return rec.Code, body
}

func newRSAKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func signIAMToken(t *testing.T, key *rsa.PrivateKey, kid string, claims gojwt.MapClaims) string {
	t.Helper()
	tok := gojwt.NewWithClaims(gojwt.SigningMethodRS256, claims)
	tok.Header["kid"] = kid
	s, err := tok.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func iamClaims(user string, exp time.Duration) gojwt.MapClaims {
	return gojwt.MapClaims{
		"sub":                "sub-" + user,
		"preferred_username": user,
		"name":               "Name " + user,
		"email":              user + "@example.com",
		"role":               "admin",
		"realm_access":       map[string]interface{}{"roles": []string{"admin", "viewer"}},
		"exp":                time.Now().Add(exp).Unix(),
	}
}

func TestAuthRoutes_IAMMode(t *testing.T) {
	key, otherKey := newRSAKey(t), newRSAKey(t)
	e := newAuthTestServer(t, true, &key.PublicKey, &[]http.Header{})

	valid := signIAMToken(t, key, authTestKid, iamClaims("alice", time.Hour))
	noName := iamClaims("", time.Hour)
	delete(noName, "preferred_username")
	subOnly := signIAMToken(t, key, authTestKid, noName)
	noExp := iamClaims("alice", time.Hour)
	delete(noExp, "exp")
	local, err := jwt.GenerateToken("alice", "Alice", "alice@example.com", "admin", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(valid, ".")
	otherParts := strings.Split(signIAMToken(t, otherKey, authTestKid, iamClaims("bob", time.Hour)), ".")

	rejected := map[string]string{
		"no token":         "",
		"malformed":        "Bearer abc.def.ghi",
		"tampered payload": "Bearer " + parts[0] + "." + otherParts[1] + "." + parts[2],
		"other key":        "Bearer " + signIAMToken(t, otherKey, authTestKid, iamClaims("alice", time.Hour)),
		"expired":          "Bearer " + signIAMToken(t, key, authTestKid, iamClaims("alice", -time.Minute)),
		"no exp":           "Bearer " + signIAMToken(t, key, authTestKid, noExp),
		"unknown kid":      "Bearer " + signIAMToken(t, key, "unknown", iamClaims("alice", time.Hour)),
		"HS256":            "Bearer " + local,
	}

	for _, rt := range authRoutes {
		for name, header := range rejected {
			t.Run(rt.path+"/"+name, func(t *testing.T) {
				code, body := callAuth(e, rt.method, rt.path, header, "")
				if code != http.StatusUnauthorized || body["responseData"] != nil {
					t.Fatalf("code = %d, want 401 without responseData", code)
				}
			})
		}
	}

	profile := func(userID, email, name string) map[string]interface{} {
		return map[string]interface{}{"user_id": userID, "user_name": name, "email": email, "role": ""}
	}
	withValid := func(m map[string]interface{}) map[string]interface{} {
		m["valid"] = true
		return m
	}
	accepted := []struct {
		name, token string
		info        func() map[string]interface{}
	}{
		{"preferred_username", valid, func() map[string]interface{} { return profile("alice", "alice@example.com", "Name alice") }},
		{"sub fallback", subOnly, func() map[string]interface{} { return profile("sub-", "@example.com", "Name ") }},
	}
	for _, tc := range accepted {
		want := []map[string]interface{}{
			withValid(tc.info()),
			tc.info(),
			{"message": "Logged out successfully"},
		}
		for i, rt := range authRoutes {
			t.Run(rt.path+"/valid/"+tc.name, func(t *testing.T) {
				code, body := callAuth(e, rt.method, rt.path, "Bearer "+tc.token, "")
				if code != http.StatusOK {
					t.Fatalf("code = %d, want 200", code)
				}
				if !reflect.DeepEqual(body["responseData"], interface{}(want[i])) {
					t.Fatalf("responseData = %v, want %v", body["responseData"], want[i])
				}
				if status, _ := body["status"].(map[string]interface{}); status["code"] != float64(http.StatusOK) {
					t.Fatalf("status = %v", body["status"])
				}
			})
		}
	}
}

// 토큰의 역할이 프록시의 x-credential-holder로 나가지 않아야 한다.
func TestProxyCredentialHolder_IAMMode(t *testing.T) {
	key := newRSAKey(t)
	var headers []http.Header
	e := newAuthTestServer(t, true, &key.PublicKey, &headers)
	token := "Bearer " + signIAMToken(t, key, authTestKid, iamClaims("alice", time.Hour))

	for _, holder := range []string{"", "holder-a"} {
		headers = nil
		if code, _ := callAuth(e, http.MethodPost, "/api/mc-infra-manager/GetAllInfra", token, holder); code != http.StatusOK {
			t.Fatalf("holder %q: code = %d, want 200", holder, code)
		}
		var want []string
		if holder != "" {
			want = []string{holder}
		}
		if len(headers) != 1 || !reflect.DeepEqual(headers[0].Values("x-credential-holder"), want) {
			t.Fatalf("holder %q: backend requests = %d, want header %v only", holder, len(headers), want)
		}
	}
}

// sessionDB usersesses의 user_id만 흉내 내는 메모리 DB (건수 조회와 user_id 기준 삭제만 지원)
type sessionDB struct{ users map[string]bool }

func (d *sessionDB) Connect(context.Context) (driver.Conn, error) { return d, nil }
func (d *sessionDB) Driver() driver.Driver                        { return nil }
func (d *sessionDB) Prepare(string) (driver.Stmt, error)          { return nil, driver.ErrSkip }
func (d *sessionDB) Close() error                                 { return nil }
func (d *sessionDB) Begin() (driver.Tx, error)                    { return d, nil }
func (d *sessionDB) Commit() error                                { return nil }
func (d *sessionDB) Rollback() error                              { return nil }

func (d *sessionDB) ExecContext(_ context.Context, q string, args []driver.NamedValue) (driver.Result, error) {
	if q != `DELETE FROM "usersesses" WHERE user_id = $1` || len(args) != 1 {
		return nil, fmt.Errorf("unexpected exec: %s", q)
	}
	id, _ := args[0].Value.(string)
	n := 0
	if d.users[id] {
		n = 1
	}
	delete(d.users, id)
	return driver.RowsAffected(n), nil
}

func (d *sessionDB) QueryContext(_ context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	if q != `SELECT count(*) FROM "usersesses" WHERE user_id = $1` || len(args) != 1 {
		return nil, fmt.Errorf("unexpected query: %s", q)
	}
	id, _ := args[0].Value.(string)
	rows := &countRows{}
	if d.users[id] {
		rows.count = 1
	}
	return rows, nil
}

type countRows struct {
	count int64
	done  bool
}

func (r *countRows) Columns() []string { return []string{"count"} }
func (r *countRows) Close() error      { return nil }
func (r *countRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	dest[0] = r.count
	return nil
}

func useSessionDB(t *testing.T, users ...string) *sessionDB {
	t.Helper()
	fake := &sessionDB{users: map[string]bool{}}
	for _, u := range users {
		fake.users[u] = true
	}
	conn := sql.OpenDB(fake)
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: conn}), &gorm.Config{
		DisableAutomaticPing: true,
		Logger:               logger.Discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	previous := repository.DB
	repository.DB = db
	t.Cleanup(func() {
		repository.DB = previous
		conn.Close()
	})
	return fake
}

func TestLogout_IAMMode_DeletesOnlyOwnSession(t *testing.T) {
	key := newRSAKey(t)
	e := newAuthTestServer(t, true, &key.PublicKey, &[]http.Header{})
	fake := useSessionDB(t, "alice", "bob")

	forged := signIAMToken(t, newRSAKey(t), authTestKid, iamClaims("bob", time.Hour))
	if code, _ := callAuth(e, http.MethodPost, "/api/auth/logout", "Bearer "+forged, ""); code != http.StatusUnauthorized {
		t.Fatalf("forged token: code = %d, want 401", code)
	}
	if !reflect.DeepEqual(fake.users, map[string]bool{"alice": true, "bob": true}) {
		t.Fatalf("forged token changed sessions: %v", fake.users)
	}

	token := signIAMToken(t, key, authTestKid, iamClaims("alice", time.Hour))
	for i := 0; i < 2; i++ { // 두 번째는 저장된 세션이 없는 경우
		if code, _ := callAuth(e, http.MethodPost, "/api/auth/logout", "Bearer "+token, ""); code != http.StatusOK {
			t.Fatalf("logout #%d: code = %d, want 200", i+1, code)
		}
		if !reflect.DeepEqual(fake.users, map[string]bool{"bob": true}) {
			t.Fatalf("logout #%d: sessions = %v, want only bob", i+1, fake.users)
		}
	}
}

func TestAuthRoutes_LocalMode(t *testing.T) {
	key := newRSAKey(t)
	e := newAuthTestServer(t, false, &key.PublicKey, &[]http.Header{})
	fake := useSessionDB(t, "local")

	token := func(userID string) string {
		s, err := jwt.GenerateToken(userID, "Local", "local@example.com", "user", time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	for _, rt := range authRoutes {
		for name, header := range map[string]string{
			"no token":   "",
			"raw token":  token("local"),
			"no session": "Bearer " + token("other"),
			"RS256":      "Bearer " + signIAMToken(t, key, authTestKid, iamClaims("local", time.Hour)),
		} {
			if code, _ := callAuth(e, rt.method, rt.path, header, ""); code != http.StatusUnauthorized {
				t.Fatalf("%s %s: code = %d, want 401", rt.path, name, code)
			}
		}
		code, body := callAuth(e, rt.method, rt.path, "Bearer "+token("local"), "")
		if code != http.StatusOK {
			t.Fatalf("%s: code = %d, want 200", rt.path, code)
		}
		data, _ := body["responseData"].(map[string]interface{})
		if rt.path != "/api/auth/logout" && (data["role"] != "user" || data["user_id"] != "local") {
			t.Fatalf("%s: responseData = %v", rt.path, data)
		}
	}
	if len(fake.users) != 0 {
		t.Fatalf("sessions after logout = %v", fake.users)
	}
}
