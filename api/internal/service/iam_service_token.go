package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"mc_web_console_api/internal/config"
)

// IAMServiceToken mc-iam-manager 서비스 계정 access token 캐시 (WEB-BUG-154).
//
// 레지스트리(ListMcmpApisServices)는 platformAdmin 전용이라 요청 사용자 토큰으로 조회하면
// 일반 사용자일 때 403 이 난다. web API 서버가 서비스 계정으로 로그인(api.yaml mc-iam-manager Login)해
// 받은 토큰을 메모리에 두고 만료 전까지 재사용한다.
//   - 동시에 여러 호출이 와도 로그인은 한 번(mutex 로 직렬화, 기다린 호출은 새 토큰을 그대로 쓴다)
//   - 만료(expires_in, 없으면 JWT exp) tokenExpiryMargin 전부터는 다시 로그인한다
//   - 401 을 받은 호출이 Invalidate 하면 다음 Token 이 다시 로그인한다
//   - 로그인 실패는 캐시하지 않는다(재시도 간격은 RegistryCache 가 관리)
type IAMServiceToken struct {
	loginURL string
	id       string
	password string
	client   *http.Client

	mu        sync.Mutex
	token     string
	expiresAt time.Time
}

const (
	serviceLoginTimeout     = 5 * time.Second
	tokenExpiryMargin       = 30 * time.Second
	defaultServiceTokenLife = 60 * time.Second // 만료 정보를 알 수 없을 때
)

// NewIAMServiceToken loginURL(mc-iam-manager /api/auth/login)에 id/password 로 로그인하는 토큰 공급자.
// client 가 nil 이면 5초 제한의 기본 클라이언트를 쓴다.
func NewIAMServiceToken(loginURL, id, password string, client *http.Client) *IAMServiceToken {
	if client == nil {
		client = &http.Client{Timeout: serviceLoginTimeout}
	}
	return &IAMServiceToken{loginURL: loginURL, id: id, password: password, client: client}
}

// Token 캐시된 토큰이 유효하면 반환하고, 없거나 만료가 가까우면 로그인해 새로 받는다.
func (s *IAMServiceToken) Token(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.token != "" && time.Now().Add(tokenExpiryMargin).Before(s.expiresAt) {
		return s.token, nil
	}
	tok, exp, err := s.login(ctx)
	if err != nil {
		s.token = ""
		return "", err
	}
	s.token, s.expiresAt = tok, exp
	return tok, nil
}

// Invalidate token 이 지금 캐시된 토큰이면 버린다. 이미 다른 호출이 새로 받았으면 그대로 둔다.
func (s *IAMServiceToken) Invalidate(token string) {
	s.mu.Lock()
	if s.token == token {
		s.token = ""
		s.expiresAt = time.Time{}
	}
	s.mu.Unlock()
}

func (s *IAMServiceToken) login(ctx context.Context) (string, time.Time, error) {
	body, _ := json.Marshal(map[string]string{"id": s.id, "password": s.password})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.loginURL, bytes.NewReader(body))
	if err != nil {
		return "", time.Time{}, fmt.Errorf("service account login request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.client.Do(req)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("service account login call failed: %w", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		// 응답 본문은 남기지 않는다(자격증명 관련 문구가 섞일 수 있음)
		return "", time.Time{}, fmt.Errorf("service account login returned %d", resp.StatusCode)
	}

	var data struct {
		AccessToken string  `json:"access_token"`
		ExpiresIn   float64 `json:"expires_in"`
	}
	if err := json.Unmarshal(respBody, &data); err != nil {
		return "", time.Time{}, fmt.Errorf("service account login response parse failed: %w", err)
	}
	if data.AccessToken == "" {
		return "", time.Time{}, fmt.Errorf("access_token not found in service account login response")
	}

	now := time.Now()
	exp := now.Add(defaultServiceTokenLife)
	if data.ExpiresIn > 0 {
		exp = now.Add(time.Duration(data.ExpiresIn * float64(time.Second)))
	} else if jwtExp, ok := jwtExpiry(data.AccessToken); ok {
		exp = jwtExp
	}
	return data.AccessToken, exp, nil
}

// jwtExpiry JWT payload 의 exp(서명 검증 없이 만료 시각만 읽는다. 캐시 수명 판단용)
func jwtExpiry(token string) (time.Time, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return time.Time{}, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return time.Time{}, false
	}
	var claims struct {
		Exp float64 `json:"exp"`
	}
	if json.Unmarshal(payload, &claims) != nil || claims.Exp <= 0 {
		return time.Time{}, false
	}
	return time.Unix(int64(claims.Exp), 0), true
}

// SetupRegistryTokenSource IAM 모드에서 서비스 계정 env 가 모두 있으면 cfg.RegistryTokenSource 를 만든다.
// 반환값은 시작 로그 한 줄(비밀번호·계정 값은 넣지 않는다). self 모드면 아무것도 하지 않고 "" 반환.
func SetupRegistryTokenSource(cfg *config.Config) string {
	if cfg == nil || !cfg.MCIAM.Use {
		return ""
	}
	cfg.RegistryTokenSource = nil
	id, pw := cfg.MCIAM.ServiceID, cfg.MCIAM.ServicePassword
	switch {
	case id == "" && pw == "":
		return "[RegistryCache] registry lookup uses the requesting user token (MC_WEB_CONSOLE_IAM_SERVICE_ID/MC_WEB_CONSOLE_IAM_SERVICE_PASSWORD not set)"
	case id == "":
		return "[RegistryCache] MC_WEB_CONSOLE_IAM_SERVICE_ID is empty; registry lookup uses the requesting user token"
	case pw == "":
		return "[RegistryCache] MC_WEB_CONSOLE_IAM_SERVICE_PASSWORD is empty; registry lookup uses the requesting user token"
	}
	svc, action, err := cfg.ApiSpec.GetAction("mc-iam-manager", "Login")
	if err != nil {
		return fmt.Sprintf("[RegistryCache] mc-iam-manager Login not found in api.yaml (%v); registry lookup uses the requesting user token", err)
	}
	cfg.RegistryTokenSource = NewIAMServiceToken(svc.BaseURL+action.ResourcePath, id, pw, nil)
	return "[RegistryCache] registry lookup uses the IAM service account (MC_WEB_CONSOLE_IAM_SERVICE_ID)"
}
