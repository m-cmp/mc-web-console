package actions

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/labstack/echo/v4"
)

// 화면 진입 토큰 갱신 (WEB-BUG-026)
// 화면 GET에서 토큰이 거부되면 front 서버가 RefreshToken 쿠키로 토큰을 갱신하고 쿠키를 다시 설정한 뒤
// 원래 화면을 새 토큰으로 연다. 같은 refresh token의 동시 갱신은 한 번으로 묶고 성공 결과는 잠시 재사용한다.

// defaultPageRefreshTimeout 갱신 API 제한 시간
const defaultPageRefreshTimeout = 5 * time.Second

var pageRefreshTimeout = defaultPageRefreshTimeout

// defaultRefreshReuseTTL 같은 refresh token의 성공 결과를 재사용하는 시간 (동시 탭·연속 요청)
const defaultRefreshReuseTTL = 30 * time.Second

var refreshReuseTTL = defaultRefreshReuseTTL

// maxRefreshResponseBytes 갱신 응답 본문 상한
const maxRefreshResponseBytes = 1 << 20

// tokenCookieMaxAge 브라우저(authcookie.js updateCookieAccessToken)와 같은 24시간
const tokenCookieMaxAge = 24 * time.Hour

// ctxKeyPageRefresh 이번 요청의 갱신 시도 결과(pageOutcome). 요청당 갱신은 한 번만 한다.
const ctxKeyPageRefresh = "pageTokenRefresh"

// tokenRefreshClient 갱신 전용 클라이언트. 리다이렉트는 따라가지 않는다. 제한 시간은 context로 준다.
var tokenRefreshClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

type refreshKind int

const (
	refreshOK          refreshKind = iota
	refreshRejected                // 갱신 거부(4xx): 쿠키 삭제 후 로그인
	refreshUnavailable             // 연결 실패·시간 초과·5xx·형식 오류: 화면을 연다
)

type refreshResult struct {
	kind         refreshKind
	status       int
	accessToken  string
	refreshToken string // 응답에 없으면 ""
}

type refreshCall struct {
	done   chan struct{}
	result refreshResult
}

type refreshCacheEntry struct {
	result    refreshResult
	expiresAt time.Time
}

// pageRefreshState 진행 중 갱신(키별 1개)과 성공 결과. 키는 sha256(refresh token) hex.
var pageRefreshState = struct {
	mu       sync.Mutex
	inflight map[string]*refreshCall
	done     map[string]refreshCacheEntry
}{inflight: map[string]*refreshCall{}, done: map[string]refreshCacheEntry{}}

// isJWTFormat 점으로 나뉜 비어 있지 않은 3부분 (authcookie.js isValidJWT와 같은 규칙)
func isJWTFormat(token string) bool {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return false
	}
	for _, p := range parts {
		if p == "" {
			return false
		}
	}
	return true
}

// refreshTokenFromCookie RefreshToken 쿠키 값 (IsTokenExistMiddleware와 같은 방식으로 URL 디코딩)
func refreshTokenFromCookie(c echo.Context) string {
	cookie, err := c.Request().Cookie("RefreshToken")
	if err != nil || cookie.Value == "" || cookie.Value == "undefined" {
		return ""
	}
	value, _ := url.QueryUnescape(cookie.Value)
	if value == "" {
		value = cookie.Value
	}
	return value
}

// sharedRefresh 같은 refresh token의 갱신을 한 번으로 묶는다. 성공 결과는 refreshReuseTTL 동안 재사용한다.
// 갱신 자체는 원래 요청과 분리된 context로 실행해, 먼저 들어온 요청이 취소돼도 다른 요청이 결과를 받는다.
// 호출한 요청이 취소되면 ctx.Err()를 돌려준다.
func sharedRefresh(ctx context.Context, refreshToken string) (refreshResult, error) {
	key := tokenKey(refreshToken)
	now := time.Now()

	pageRefreshState.mu.Lock()
	for k, e := range pageRefreshState.done {
		if !now.Before(e.expiresAt) {
			delete(pageRefreshState.done, k)
		}
	}
	if e, ok := pageRefreshState.done[key]; ok {
		pageRefreshState.mu.Unlock()
		return e.result, nil
	}
	call, ok := pageRefreshState.inflight[key]
	if !ok {
		call = &refreshCall{done: make(chan struct{})}
		pageRefreshState.inflight[key] = call
		go func() {
			result := requestTokenRefresh(refreshToken)
			pageRefreshState.mu.Lock()
			call.result = result
			delete(pageRefreshState.inflight, key)
			if result.kind == refreshOK {
				pageRefreshState.done[key] = refreshCacheEntry{result: result, expiresAt: time.Now().Add(refreshReuseTTL)}
			}
			pageRefreshState.mu.Unlock()
			close(call.done)
		}()
	}
	pageRefreshState.mu.Unlock()

	select {
	case <-call.done:
		return call.result, nil
	case <-ctx.Done():
		return refreshResult{}, ctx.Err()
	}
}

// requestTokenRefresh POST /api/auth/refresh 를 브라우저와 같은 본문으로 부른다.
func requestTokenRefresh(refreshToken string) refreshResult {
	ctx, cancel := context.WithTimeout(context.Background(), pageRefreshTimeout)
	defer cancel()

	body, err := json.Marshal(map[string]interface{}{
		"request": map[string]string{"refresh_token": refreshToken},
	})
	if err != nil {
		return refreshResult{kind: refreshUnavailable}
	}
	refreshURL := API_SCHEME + "://" + API_ADDR + ":" + API_PORT + "/api/auth/refresh"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, refreshURL, bytes.NewReader(body))
	if err != nil {
		return refreshResult{kind: refreshUnavailable}
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := tokenRefreshClient.Do(req)
	if err != nil {
		return refreshResult{kind: refreshUnavailable}
	}
	defer resp.Body.Close()

	code := resp.StatusCode
	switch {
	case code == http.StatusRequestTimeout || code == http.StatusTooManyRequests:
		return refreshResult{kind: refreshUnavailable, status: code}
	case code >= 400 && code < 500:
		return refreshResult{kind: refreshRejected, status: code}
	case code < 200 || code >= 300: // 5xx, 3xx(따라가지 않음)
		return refreshResult{kind: refreshUnavailable, status: code}
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxRefreshResponseBytes))
	if err != nil {
		return refreshResult{kind: refreshUnavailable, status: code}
	}
	var data map[string]interface{}
	if json.Unmarshal(raw, &data) != nil {
		return refreshResult{kind: refreshUnavailable, status: code}
	}
	// SessionInitializer와 같이 최상위(MCIAM 직접 응답) 또는 responseData 래퍼 두 형식을 지원한다
	var access, refresh string
	if at, ok := data["access_token"].(string); ok {
		access = at
		refresh, _ = data["refresh_token"].(string)
	} else if rd, ok := data["responseData"].(map[string]interface{}); ok {
		access, _ = rd["access_token"].(string)
		refresh, _ = rd["refresh_token"].(string)
	}
	if !isJWTFormat(access) {
		return refreshResult{kind: refreshUnavailable, status: code}
	}
	if !isJWTFormat(refresh) {
		refresh = "" // 없거나 형식이 맞지 않으면 기존 RefreshToken 쿠키를 그대로 둔다
	}
	return refreshResult{kind: refreshOK, status: code, accessToken: access, refreshToken: refresh}
}

// setTokenCookies authcookie.js updateCookieAccessToken/updateCookieRefreshToken과 같은 속성
// (Path=/, 24시간 뒤 만료, HttpOnly 아님: 브라우저 JS가 읽어 갱신·sessionStorage 복사에 쓴다)
func setTokenCookies(c echo.Context, accessToken, refreshToken string) {
	expires := time.Now().Add(tokenCookieMaxAge)
	c.SetCookie(&http.Cookie{Name: "Authorization", Value: accessToken, Path: "/", Expires: expires})
	if refreshToken != "" {
		c.SetCookie(&http.Cookie{Name: "RefreshToken", Value: refreshToken, Path: "/", Expires: expires})
	}
}

// deleteTokenCookies 두 토큰 쿠키 삭제 (로그아웃과 같은 방식)
func deleteTokenCookies(c echo.Context) {
	for _, name := range []string{"Authorization", "RefreshToken"} {
		c.SetCookie(&http.Cookie{Name: name, Value: "", Path: "/", MaxAge: -1, Expires: time.Unix(0, 0)})
	}
}

// refreshPageToken 거부된 화면 토큰을 갱신한다. 요청당 한 번만 시도한다.
//   - RefreshToken 쿠키 없음·형식 오류 → 로그인
//   - 갱신 거부·새 토큰도 401 → 쿠키 삭제 후 로그인
//   - 갱신 API·새 토큰 확인 장애 → 화면을 연다
//   - 성공 → 쿠키를 다시 설정하고 c의 Authorization을 새 토큰으로 바꾼다
func refreshPageToken(c echo.Context, path string) pageOutcome {
	if prev, attempted := c.Get(ctxKeyPageRefresh).(pageOutcome); attempted {
		if prev == pageRefreshed {
			// 이번 요청에서 갱신한 토큰이 다시 거부됨
			logPageAuth("refresh_failed", 0, path)
			deleteTokenCookies(c)
			return pageLogin
		}
		return pageOpen // 앞서 갱신 API 장애로 화면을 열기로 했다: 다시 시도하지 않는다
	}
	outcome := refreshPageTokenOnce(c, path)
	c.Set(ctxKeyPageRefresh, outcome)
	return outcome
}

func refreshPageTokenOnce(c echo.Context, path string) pageOutcome {
	rt := refreshTokenFromCookie(c)
	if len(rt) > maxPageTokenBytes || !isJWTFormat(rt) || strings.ContainsFunc(rt, unicode.IsControl) {
		logPageAuth("refresh_failed", 0, path)
		return pageLogin
	}

	reqCtx := c.Request().Context()
	result, err := sharedRefresh(reqCtx, rt)
	if err != nil || reqCtx.Err() != nil {
		logPageAuth("client_canceled", 0, path)
		return pageCanceled
	}
	switch result.kind {
	case refreshRejected:
		logPageAuth("refresh_failed", result.status, path)
		deleteTokenCookies(c)
		return pageLogin
	case refreshUnavailable:
		logPageAuth("refresh_unavailable", result.status, path)
		return pageOpen
	}

	ctx, cancel := context.WithTimeout(reqCtx, pageVerifyTimeout)
	defer cancel()
	code, verr := verifyUserToken(ctx, result.accessToken)
	if reqCtx.Err() != nil {
		logPageAuth("client_canceled", code, path)
		return pageCanceled
	}
	switch {
	case verr == nil && code == http.StatusNoContent:
		setTokenCookies(c, result.accessToken, result.refreshToken)
		c.Set("Authorization", result.accessToken)
		c.Response().Header().Set("Cache-Control", "no-store")
		logPageAuth("refreshed", code, path)
		return pageRefreshed
	case verr == nil && code == http.StatusUnauthorized:
		logPageAuth("refresh_failed", code, path)
		deleteTokenCookies(c)
		return pageLogin
	default:
		// 갱신은 성공했다. 이전 refresh token이 폐기됐을 수 있으므로 새 토큰은 저장하고 화면을 연다
		// (menuguard를 다시 돌리지 않는다. 이후 데이터 API 401은 http.js가 처리한다)
		setTokenCookies(c, result.accessToken, result.refreshToken)
		c.Set("Authorization", result.accessToken)
		c.Response().Header().Set("Cache-Control", "no-store")
		logPageAuth("refresh_unavailable", code, path)
		return pageOpen
	}
}
