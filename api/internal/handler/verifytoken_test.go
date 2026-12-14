package handler

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"mc_web_console_api/internal/config"
	"mc_web_console_api/internal/middleware"
	"mc_web_console_api/pkg/errors"
	"mc_web_console_api/pkg/jwt"

	"github.com/labstack/echo/v4"
)

func TestVerifyToken(t *testing.T) {
	valid, err := jwt.GenerateToken("user", "User", "user@example.com", "user", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	expired, err := jwt.GenerateToken("user", "User", "user@example.com", "user", -time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	// main.go와 같은 순서로 등록해 와일드카드와 충돌하지 않는지 함께 확인한다
	e := echo.New()
	e.HTTPErrorHandler = errors.CustomErrorHandler
	e.Use(func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			c.Set("config", &config.Config{})
			return next(c)
		}
	})
	api := e.Group("/api")
	api.POST("/verifytoken", VerifyToken, middleware.ProxyAuthMiddleware)
	api.Any("/:subsystemName/:operationId", func(c echo.Context) error {
		return c.NoContent(http.StatusTeapot)
	})

	cases := []struct {
		name, path, header string
		want               int
	}{
		{"no token", "/api/verifytoken", "", http.StatusUnauthorized},
		{"invalid", "/api/verifytoken", "Bearer invalid", http.StatusUnauthorized},
		{"expired", "/api/verifytoken", "Bearer " + expired, http.StatusUnauthorized},
		{"valid bearer", "/api/verifytoken", "Bearer " + valid, http.StatusNoContent},
		{"valid raw", "/api/verifytoken", valid, http.StatusNoContent},
		{"proxy wildcard", "/api/mc-infra-manager/GetAllInfra", "", http.StatusTeapot},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, tc.path, nil)
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d", rec.Code, tc.want)
			}
			if tc.want == http.StatusNoContent && rec.Body.Len() != 0 {
				t.Fatalf("body is not empty: %q", rec.Body.String())
			}
		})
	}
}
