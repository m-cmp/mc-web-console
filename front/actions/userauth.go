package actions

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode"

	"front/middleware"

	"github.com/labstack/echo/v4"
)

// tokenVerifyClient 토큰 검증 전용 클라이언트. 리다이렉트 응답은 따라가지 않고 검증 실패로 처리한다.
var tokenVerifyClient = &http.Client{
	Timeout: 10 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// verifyUserToken POST /api/verifytoken 으로 토큰 검증을 요청하고 응답 코드만 돌려준다.
// 통과 여부는 정하지 않는다 (원격 명령·업로드와 화면 진입이 서로 다른 정책을 쓴다).
func verifyUserToken(ctx context.Context, token string) (int, error) {
	verifyURL := API_SCHEME + "://" + API_ADDR + ":" + API_PORT + "/api/verifytoken"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, verifyURL, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", token)
	resp, err := tokenVerifyClient.Do(req)
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	return resp.StatusCode, nil
}

// requireVerifiedUser API 서버를 거치지 않고 프레임워크를 직접 호출하는 라우트용 미들웨어.
// IsTokenExistMiddleware는 쿠키 존재만 확인하므로, 핸들러가 본문을 읽거나 대상 주소를 조회하기 전에
// API 서버(POST /api/verifytoken, ProxyAuthMiddleware)로 사용자 토큰을 요청마다 검증한다.
// 결과는 캐시하지 않으며 204 이외의 응답이면 핸들러를 실행하지 않는다.
func requireVerifiedUser(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		// 프레임워크로 전달되는 토큰(applyFrameworkAuth)과 같은 context 값만 검증한다
		token, _ := c.Get("Authorization").(string)
		if strings.TrimSpace(token) == "" {
			return middleware.RespondJSONError(c, http.StatusUnauthorized, "Missing authorization token")
		}
		if strings.ContainsFunc(token, unicode.IsControl) { // 헤더에 실을 수 없는 값
			return middleware.RespondJSONError(c, http.StatusUnauthorized, "Invalid token")
		}

		code, err := verifyUserToken(c.Request().Context(), token)
		if err != nil {
			log.Printf("[requireVerifiedUser] token verification failed: %v", err)
			return middleware.RespondJSONError(c, http.StatusServiceUnavailable, "Authentication service unavailable")
		}

		switch code {
		case http.StatusNoContent:
			return next(c)
		case http.StatusUnauthorized:
			return middleware.RespondJSONError(c, http.StatusUnauthorized, "Invalid token")
		default:
			log.Printf("[requireVerifiedUser] unexpected token verification status: %d", code)
			return middleware.RespondJSONError(c, http.StatusServiceUnavailable, "Authentication service unavailable")
		}
	}
}

// 화면 진입 토큰 확인 (WEB-BUG-026)

// defaultPageVerifyTimeout 화면 진입 확인 제한 시간. API의 공개키 조회 제한(3초)보다 길어야
// 공개키 조회가 늦어질 때 front가 먼저 시간 초과로 화면을 열지 않는다.
const defaultPageVerifyTimeout = 5 * time.Second

var pageVerifyTimeout = defaultPageVerifyTimeout

// maxPageTokenBytes 이보다 긴 토큰은 API를 부르지 않고 거부한다 (요청 크기로 API 오류를 유도하지 못하게)
const maxPageTokenBytes = 8 * 1024

type pageOutcome int

const (
	pageOpen      pageOutcome = iota // 화면을 연다 (menuguard 포함)
	pageRefreshed                    // 토큰을 갱신했다: 새 토큰(c의 Authorization)으로 화면을 연다
	pageLogin                        // 로그인 화면으로 보낸다 (쿠키 삭제가 필요하면 이미 응답에 실려 있다)
	pageCanceled                     // 원래 요청이 취소됨: 화면을 만들지 않는다
)

// logPageAuth 새 로그에는 reason, status, path(%q)만 남긴다. 토큰·query·응답 본문·오류 원문은 남기지 않는다.
func logPageAuth(reason string, status int, path string) {
	log.Printf("[PageAuth] reason=%s status=%d path=%q", reason, status, path)
}

// checkPageToken 화면 진입 처리표에 따라 사용자 토큰을 확인하고, 거부되면 front 서버가 갱신한다.
// 확인 결과는 저장하지 않는다.
func checkPageToken(c echo.Context) pageOutcome {
	path := c.Request().URL.Path
	token, _ := c.Get("Authorization").(string)
	if strings.TrimSpace(token) == "" || strings.ContainsFunc(token, unicode.IsControl) || len(token) > maxPageTokenBytes {
		logPageAuth("invalid_token", 0, path)
		return refreshPageToken(c, path)
	}

	ctx, cancel := context.WithTimeout(c.Request().Context(), pageVerifyTimeout)
	defer cancel()
	code, err := verifyUserToken(ctx, token)
	if c.Request().Context().Err() != nil {
		logPageAuth("client_canceled", code, path)
		return pageCanceled
	}
	switch {
	case err != nil:
		logPageAuth("api_unavailable", 0, path)
		return pageOpen
	case code == http.StatusNoContent:
		return pageOpen
	case code == http.StatusUnauthorized:
		logPageAuth("invalid_token", code, path)
		return refreshPageToken(c, path)
	case code == http.StatusBadRequest || code == http.StatusRequestEntityTooLarge ||
		code == http.StatusRequestURITooLong || code == http.StatusRequestHeaderFieldsTooLarge:
		logPageAuth("rejected_request", code, path)
		return refreshPageToken(c, path)
	case code >= 500:
		logPageAuth("api_error", code, path)
		return pageOpen
	default: // 3xx(따라가지 않음), 404·405, 204가 아닌 2xx, 그 밖의 4xx: 버전·설정 불일치
		logPageAuth("misconfig", code, path)
		return pageOpen
	}
}

// requireVerifiedPage /webconsole 화면 라우트 미들웨어. 화면 GET마다 토큰을 확인한다.
// 거부되면 front 서버가 RefreshToken 쿠키로 갱신해 쿠키를 다시 설정하고 같은 요청에서 화면을 연다.
// 갱신할 수 없으면 로그인 화면으로 보내고, API 장애·설정 불일치면 화면을 연다
// (데이터 API는 따로 토큰을 확인하고, 원격 명령·업로드는 requireVerifiedUser가 막는다).
func requireVerifiedPage(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		switch checkPageToken(c) {
		case pageLogin:
			return redirectPageLogin(c)
		case pageCanceled:
			return nil
		}
		return next(c)
	}
}

// redirectPageLogin 갱신할 수 없는 화면 요청을 로그인 화면으로 보낸다.
func redirectPageLogin(c echo.Context) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	return c.Redirect(http.StatusSeeOther, "/auth/login")
}
