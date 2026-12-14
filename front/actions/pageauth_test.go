package actions

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// 화면 진입 토큰 확인(WEB-BUG-026) 테스트. 토큰은 시험용 문자열이며 실제 토큰이 아니다.

const (
	pageMenu     = "/webconsole/operations/manage/workloads/infraworkloads" // 메뉴 화면
	pageNotMenu  = "/webconsole/operations/manage/workloads/infratemplates" // 메뉴에 없는 화면
	pageView     = "/webconsole/_view/mcworkflows"                          // generic iframe
	pageNoTmpl   = "/webconsole/no/such/page"                               // 템플릿 없음(404)
	pageMarkMenu = "infraworkloads"

	// 시험용 JWT 형식 문자열 (실제 토큰이 아니다)
	goodRefresh = "good.refresh.token"
	newAccess   = "new.access.token"
	newRefresh  = "new.refresh.token"
)

// pageLab 가짜 API 서버: /api/verifytoken, /api/auth/refresh, 메뉴 조회. 호출 순서를 기록한다.
type pageLab struct {
	mu           sync.Mutex
	calls        []string
	verifyReply  func(w http.ResponseWriter, r *http.Request)
	refreshReply func(w http.ResponseWriter, r *http.Request)
	menuStatus   int
	menuStatusFn func(token string) int // 있으면 토큰별 메뉴 응답 코드
	menuTokens   []string               // 메뉴 조회에 쓰인 토큰
	refreshBody  []string               // 갱신 요청 본문
	srv          *httptest.Server
}

func newPageLab(t *testing.T) *pageLab {
	t.Helper()
	lab := &pageLab{menuStatus: http.StatusOK}
	lab.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lab.mu.Lock()
		lab.calls = append(lab.calls, r.URL.Path)
		reply, refreshReply, menuStatus := lab.verifyReply, lab.refreshReply, lab.menuStatus
		lab.mu.Unlock()
		switch r.URL.Path {
		case "/api/verifytoken":
			if reply != nil {
				reply(w, r)
				return
			}
			if tok := r.Header.Get("Authorization"); tok == "user-token" || tok == newAccess {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		case "/api/auth/refresh":
			body, _ := io.ReadAll(r.Body)
			lab.mu.Lock()
			lab.refreshBody = append(lab.refreshBody, r.Header.Get("Content-Type")+" "+string(body))
			lab.mu.Unlock()
			if refreshReply != nil {
				refreshReply(w, r)
				return
			}
			if string(body) == `{"request":{"refresh_token":"`+goodRefresh+`"}}` {
				json.NewEncoder(w).Encode(map[string]interface{}{
					"responseData": map[string]string{"access_token": newAccess, "refresh_token": newRefresh},
				})
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		case "/api/mc-iam-manager/Getmenuresources", "/api/mc-iam-manager/GetAllAvailableMenus":
			lab.mu.Lock()
			lab.menuTokens = append(lab.menuTokens, r.Header.Get("Authorization"))
			if lab.menuStatusFn != nil {
				menuStatus = lab.menuStatusFn(r.Header.Get("Authorization"))
			}
			lab.mu.Unlock()
			if menuStatus != http.StatusOK {
				w.WriteHeader(menuStatus)
				return
			}
			json.NewEncoder(w).Encode(map[string]interface{}{"responseData": testCatalog})
		default:
			w.WriteHeader(http.StatusTeapot) // ApiCaller 프록시로 전달된 요청
		}
	}))
	t.Cleanup(lab.srv.Close)
	pointApiToServer(t, lab.srv.URL)
	pointProxyToServer(t, lab.srv.URL)
	resetMenuGuardCache()
	t.Cleanup(resetMenuGuardCache)
	resetPageRefreshState()
	t.Cleanup(resetPageRefreshState)
	return lab
}

func resetPageRefreshState() {
	pageRefreshState.mu.Lock()
	pageRefreshState.inflight = map[string]*refreshCall{}
	pageRefreshState.done = map[string]refreshCacheEntry{}
	pageRefreshState.mu.Unlock()
}

// pointProxyToServer ApiCaller 프록시와 로그인·갱신 전달(SessionInitializer)이 시험 서버로 가게 한다.
func pointProxyToServer(t *testing.T, serverURL string) {
	t.Helper()
	parsed, err := url.Parse(serverURL)
	if err != nil {
		t.Fatal(err)
	}
	origProxy, origBase := proxy, ApiBaseHost
	proxy, ApiBaseHost = httputil.NewSingleHostReverseProxy(parsed), parsed
	t.Cleanup(func() { proxy, ApiBaseHost = origProxy, origBase })
}

func (l *pageLab) count(path string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, c := range l.calls {
		if c == path {
			n++
		}
	}
	return n
}

func (l *pageLab) menuCalls() int {
	return l.count("/api/mc-iam-manager/Getmenuresources") + l.count("/api/mc-iam-manager/GetAllAvailableMenus")
}

func (l *pageLab) reset() {
	l.mu.Lock()
	l.calls = nil
	l.mu.Unlock()
}

func status(code int) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) }
}

func getPage(method, path, cookie string) *httptest.ResponseRecorder {
	return getPageWithRefresh(method, path, cookie, "")
}

// getPageWithRefresh Authorization·RefreshToken 쿠키를 실어 화면을 요청한다 (빈 값이면 싣지 않음)
func getPageWithRefresh(method, path, cookie, refreshCookie string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: "Authorization", Value: cookie})
	}
	if refreshCookie != "" {
		req.AddCookie(&http.Cookie{Name: "RefreshToken", Value: refreshCookie})
	}
	rec := httptest.NewRecorder()
	App().ServeHTTP(rec, req)
	return rec
}

func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	log.SetOutput(&buf)
	e := App()
	orig := e.Logger.Output()
	e.Logger.SetOutput(io.Discard) // Echo 접근 로그(기존)는 새 로그와 구분한다
	t.Cleanup(func() { log.SetOutput(os.Stderr); e.Logger.SetOutput(orig) })
	return &buf
}

// assertLoginRedirect 갱신할 수 없으면 303 /auth/login (화면 없음)
func assertLoginRedirect(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/auth/login" {
		t.Fatalf("status = %d location = %q, want 303 /auth/login", rec.Code, rec.Header().Get("Location"))
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", cc)
	}
	if strings.Contains(rec.Body.String(), pageMarkMenu) {
		t.Fatal("login redirect must not contain the page")
	}
}

func assertPageOpened(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want the page (200)", rec.Code)
	}
}

func responseCookies(rec *httptest.ResponseRecorder) map[string]*http.Cookie {
	out := map[string]*http.Cookie{}
	for _, c := range (&http.Response{Header: rec.Header()}).Cookies() {
		out[c.Name] = c
	}
	return out
}

// assertTokenCookie authcookie.js updateCookieAccessToken 과 같은 속성 (Path=/, 24시간, HttpOnly 아님)
func assertTokenCookie(t *testing.T, rec *httptest.ResponseRecorder, name, value string) {
	t.Helper()
	c := responseCookies(rec)[name]
	if c == nil {
		t.Fatalf("no Set-Cookie for %s: %v", name, rec.Header().Values("Set-Cookie"))
	}
	if c.Value != value || c.Path != "/" || c.HttpOnly || c.MaxAge != 0 {
		t.Fatalf("%s cookie = %+v", name, c)
	}
	if d := time.Until(c.Expires); d < 23*time.Hour || d > 25*time.Hour {
		t.Fatalf("%s cookie expires in %v, want 24h", name, d)
	}
}

func assertTokenCookiesDeleted(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	cookies := responseCookies(rec)
	for _, name := range []string{"Authorization", "RefreshToken"} {
		c := cookies[name]
		if c == nil || c.Value != "" || c.Path != "/" || c.MaxAge >= 0 {
			t.Fatalf("%s cookie not deleted: %v", name, rec.Header().Values("Set-Cookie"))
		}
	}
}

func assertNoTokenCookies(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if v := rec.Header().Values("Set-Cookie"); len(v) != 0 {
		for _, line := range v {
			if strings.HasPrefix(line, "Authorization=") || strings.HasPrefix(line, "RefreshToken=") {
				t.Fatalf("unexpected token Set-Cookie: %v", v)
			}
		}
	}
}

// 처리표: 응답별 화면 처리와 로그 reason
func TestPageTokenCheckResponses(t *testing.T) {
	orig := pageVerifyTimeout
	pageVerifyTimeout = 300 * time.Millisecond
	t.Cleanup(func() { pageVerifyTimeout = orig })

	redirected := 0
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected++
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(target.Close)
	redirect := func(code int) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, code) }
	}

	cases := []struct {
		name    string
		reply   func(http.ResponseWriter, *http.Request)
		refresh bool // 갱신 대상: RefreshToken 쿠키가 없으므로 로그인으로 간다
		reason  string
	}{
		{"204", nil, false, ""},
		{"401", status(401), true, "invalid_token"},
		{"400", status(400), true, "rejected_request"},
		{"413", status(413), true, "rejected_request"},
		{"414", status(414), true, "rejected_request"},
		{"431", status(431), true, "rejected_request"},
		{"500", status(500), false, "api_error"},
		{"503", status(503), false, "api_error"},
		{"502", status(502), false, "api_error"},
		{"302", redirect(302), false, "misconfig"},
		{"307", redirect(307), false, "misconfig"},
		{"404", status(404), false, "misconfig"},
		{"405", status(405), false, "misconfig"},
		{"200", status(200), false, "misconfig"},
		{"403", status(403), false, "misconfig"},
		{"409", status(409), false, "misconfig"},
		{"timeout", func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }, false, "api_unavailable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			logs := captureLogs(t)
			lab := newPageLab(t)
			lab.verifyReply = tc.reply
			rec := getPage(http.MethodGet, pageMenu, "user-token")
			if tc.refresh {
				assertLoginRedirect(t, rec)
				if lab.menuCalls() != 0 {
					t.Fatalf("menu calls = %d, want 0", lab.menuCalls())
				}
			} else {
				assertPageOpened(t, rec)
				if lab.menuCalls() == 0 {
					t.Fatal("menuguard must run when the page opens")
				}
			}
			if lab.count("/api/verifytoken") != 1 {
				t.Fatalf("verify calls = %d", lab.count("/api/verifytoken"))
			}
			if tc.reason != "" && !strings.Contains(logs.String(), "reason="+tc.reason) {
				t.Fatalf("log %q does not contain reason=%s", logs.String(), tc.reason)
			}
			if tc.reason == "" && strings.Contains(logs.String(), "[PageAuth]") {
				t.Fatalf("unexpected page auth log: %q", logs.String())
			}
		})
	}
	if redirected != 0 {
		t.Fatalf("redirect followed %d times", redirected)
	}

	t.Run("connection refused", func(t *testing.T) {
		logs := captureLogs(t)
		lab := newPageLab(t)
		srv := httptest.NewServer(http.NotFoundHandler())
		srv.Close()
		pointApiToServer(t, srv.URL)
		rec := getPage(http.MethodGet, pageMenu, "user-token")
		assertPageOpened(t, rec)
		if !strings.Contains(logs.String(), "reason=api_unavailable") {
			t.Fatalf("log = %q", logs.String())
		}
		_ = lab
	})
}

// 조작 방지: API를 부르지 않고 갱신 화면
func TestPageTokenCheckRejectsMalformedToken(t *testing.T) {
	logs := captureLogs(t)
	lab := newPageLab(t)
	for name, cookie := range map[string]string{
		"newline":      "bad%0Atoken",
		"nul":          "bad%00token",
		"tab":          "bad%09token",
		"over 8KB":     strings.Repeat("a", maxPageTokenBytes+1),
		"blank (url)":  "%20",
		"blank (tabs)": "%09%09",
	} {
		t.Run(name, func(t *testing.T) {
			lab.reset()
			rec := getPage(http.MethodGet, pageMenu, cookie)
			assertLoginRedirect(t, rec)
			if n := len(lab.calls); n != 0 {
				t.Fatalf("API calls = %d, want 0", n)
			}
		})
	}
	if !strings.Contains(logs.String(), "reason=invalid_token") {
		t.Fatalf("log = %q", logs.String())
	}
	lab.reset()
	getPage(http.MethodGet, pageMenu, strings.Repeat("a", maxPageTokenBytes))
	if lab.count("/api/verifytoken") != 1 {
		t.Fatal("token of exactly 8KB must be verified by the API")
	}
}

// half-close: 송신만 닫으면 서버가 request context 를 취소한다. 취소된 요청에는 화면을 보내지 않는다.
func TestPageTokenCheckHalfCloseSendsNoPage(t *testing.T) {
	logs := captureLogs(t)
	lab := newPageLab(t)
	lab.verifyReply = func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
			w.WriteHeader(http.StatusNoContent)
		}
	}
	front := httptest.NewServer(App())
	t.Cleanup(front.Close)

	conn, err := net.Dial("tcp", strings.TrimPrefix(front.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.Write([]byte("GET " + pageMenu + " HTTP/1.1\r\nHost: x\r\nCookie: Authorization=user-token\r\n\r\n"))
	conn.(*net.TCPConn).CloseWrite()
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	body, _ := io.ReadAll(bufio.NewReader(conn))
	if bytes.Contains(body, []byte(pageMarkMenu)) || bytes.Contains(body, []byte("<html")) {
		t.Fatalf("canceled request received a page (%d bytes)", len(body))
	}
	if lab.menuCalls() != 0 {
		t.Fatalf("menu calls = %d", lab.menuCalls())
	}
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(logs.String(), "reason=client_canceled") && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(logs.String(), "reason=client_canceled") {
		t.Fatalf("log = %q", logs.String())
	}
}

// 적용 범위: 상세·_view·메뉴에 없는 화면·템플릿 없는 경로는 확인, 정적 파일·/auth/*·/ 는 확인하지 않음
func TestPageTokenCheckScope(t *testing.T) {
	lab := newPageLab(t)
	for _, p := range []string{pageMenu, pageNotMenu, pageView, pageNoTmpl, pageMenu + "?x=1"} {
		lab.reset()
		rec := getPage(http.MethodGet, p, "invalid-token")
		assertLoginRedirect(t, rec)
		if lab.count("/api/verifytoken") != 1 || lab.menuCalls() != 0 {
			t.Fatalf("%s: verify = %d, menu = %d", p, lab.count("/api/verifytoken"), lab.menuCalls())
		}
	}
	// 정상 토큰: 템플릿 없는 경로는 기존처럼 404
	if rec := getPage(http.MethodGet, pageNoTmpl, "user-token"); rec.Code != http.StatusNotFound {
		t.Fatalf("no template: status = %d, want 404", rec.Code)
	}
	if rec := getPage(http.MethodGet, pageView, "user-token"); rec.Code != http.StatusOK {
		t.Fatalf("_view: status = %d", rec.Code)
	}
	if rec := getPage(http.MethodGet, pageNotMenu, "user-token"); rec.Code != http.StatusOK {
		t.Fatalf("not-menu page: status = %d", rec.Code)
	}

	lab.reset()
	if rec := getPage(http.MethodHead, pageMenu, "invalid-token"); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("HEAD: status = %d, want 405", rec.Code)
	}
	for _, p := range []string{"/auth/login", "/auth/logout", "/auth/unauthorized", "/auth/pending", "/assets/none.js", "/js/none.js", "/favicon.ico"} {
		getPage(http.MethodGet, p, "invalid-token")
	}
	if rec := getPage(http.MethodGet, "/", "invalid-token"); rec.Code != http.StatusSeeOther {
		t.Fatalf("/: status = %d, want 303", rec.Code)
	}
	if n := lab.count("/api/verifytoken"); n != 0 {
		t.Fatalf("verify calls for HEAD/static/auth/root = %d, want 0", n)
	}

	// 토큰마다 다시 확인한다(결과를 저장하지 않음)
	lab.reset()
	for i := 0; i < 3; i++ {
		assertPageOpened(t, getPage(http.MethodGet, pageMenu, "user-token"))
	}
	if lab.count("/api/verifytoken") != 3 {
		t.Fatalf("verify calls = %d, want 3", lab.count("/api/verifytoken"))
	}
}

// menuguard: 확인 → 메뉴 순서. 메뉴 401 이면 재확인 1번.
func TestPageTokenCheckMenuGuard(t *testing.T) {
	t.Run("verify before menus, cache does not skip verification", func(t *testing.T) {
		lab := newPageLab(t)
		getPage(http.MethodGet, pageMenu, "user-token")
		getPage(http.MethodGet, pageMenu, "user-token") // 메뉴 캐시 사용
		want := []string{"/api/verifytoken", "/api/mc-iam-manager/Getmenuresources", "/api/mc-iam-manager/GetAllAvailableMenus", "/api/verifytoken"}
		if strings.Join(lab.calls, ",") != strings.Join(want, ",") {
			t.Fatalf("calls = %v, want %v", lab.calls, want)
		}
	})
	t.Run("invalid token: no menu calls even with cached menus", func(t *testing.T) {
		lab := newPageLab(t)
		getPage(http.MethodGet, pageMenu, "user-token")
		lab.reset()
		assertLoginRedirect(t, getPage(http.MethodGet, pageMenu, "invalid-token"))
		if lab.menuCalls() != 0 {
			t.Fatal("menus were requested")
		}
	})
	recheck := []struct {
		name    string
		second  func(http.ResponseWriter, *http.Request)
		refresh bool
	}{
		{"menu 401, recheck 401, no refresh cookie -> login", status(401), true},
		{"menu 401, recheck 204 -> open once", status(204), false},
		{"menu 401, recheck 500 -> open", status(500), false},
		{"menu 401, recheck 400, no refresh cookie -> login", status(400), true},
	}
	for _, tc := range recheck {
		t.Run(tc.name, func(t *testing.T) {
			lab := newPageLab(t)
			lab.menuStatus = http.StatusUnauthorized
			n := 0
			lab.verifyReply = func(w http.ResponseWriter, r *http.Request) {
				n++
				if n == 1 {
					w.WriteHeader(http.StatusNoContent)
					return
				}
				tc.second(w, r)
			}
			rec := getPage(http.MethodGet, pageMenu, "user-token")
			if tc.refresh {
				assertLoginRedirect(t, rec)
			} else {
				assertPageOpened(t, rec)
			}
			if lab.count("/api/verifytoken") != 2 || lab.menuCalls() != 1 {
				t.Fatalf("verify = %d, menu = %d, want 2 and 1", lab.count("/api/verifytoken"), lab.menuCalls())
			}
		})
	}
	t.Run("menu 500 -> open without recheck", func(t *testing.T) {
		lab := newPageLab(t)
		lab.menuStatus = http.StatusInternalServerError
		assertPageOpened(t, getPage(http.MethodGet, pageMenu, "user-token"))
		if lab.count("/api/verifytoken") != 1 {
			t.Fatalf("verify = %d", lab.count("/api/verifytoken"))
		}
	})
	t.Run("menu 403 -> open without recheck", func(t *testing.T) {
		lab := newPageLab(t)
		lab.menuStatus = http.StatusForbidden
		assertPageOpened(t, getPage(http.MethodGet, pageMenu, "user-token"))
		if lab.count("/api/verifytoken") != 1 {
			t.Fatalf("verify = %d", lab.count("/api/verifytoken"))
		}
	})
}

// 쿠키 없는 /api 는 JSON 401
func TestApiWithoutCookieReturnsJSON401(t *testing.T) {
	lab := newPageLab(t)
	const want = `{"responseData":null,"status":{"code":401,"message":"Missing authorization token"}}`
	doAPI := func(method, path, cookie, header string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader("{}"))
		if cookie != "-" {
			req.Header.Set("Cookie", "Authorization="+cookie)
		}
		if header != "" {
			req.Header.Set("Authorization", header)
		}
		rec := httptest.NewRecorder()
		App().ServeHTTP(rec, req)
		return rec
	}
	for name, tc := range map[string]struct{ method, path, cookie, header string }{
		"no cookie":             {"POST", "/api/mc-iam-manager/GetAllAvailableMenus", "-", ""},
		"empty":                 {"POST", "/api/mc-iam-manager/GetAllAvailableMenus", "", ""},
		"undefined":             {"POST", "/api/mc-iam-manager/GetAllAvailableMenus", "undefined", ""},
		"header only":           {"POST", "/api/mc-iam-manager/GetAllAvailableMenus", "-", "Bearer user-token"},
		"exact /api":            {"GET", "/api", "-", ""},
		"OPTIONS":               {"OPTIONS", "/api/mc-iam-manager/GetAllAvailableMenus", "-", ""},
		"124 cmd route":         {"POST", cmdRoute, "-", ""},
		"124 upload route":      {"POST", uploadRoute, "-", ""},
		"verifytoken":           {"POST", "/api/verifytoken", "-", ""},
		"getapihosts":           {"POST", "/api/getapihosts", "-", ""},
		"auth validate (api)":   {"POST", "/api/auth/validate", "-", ""},
		"query in path":         {"POST", "/api/mc-iam-manager/GetAllAvailableMenus?x=1", "-", ""},
		"async-requests (GET)":  {"GET", "/api/async-requests", "-", ""},
		"login-like but longer": {"POST", "/api/auth/logout", "-", ""},
	} {
		t.Run(name, func(t *testing.T) {
			lab.reset()
			rec := doAPI(tc.method, tc.path, tc.cookie, tc.header)
			if rec.Code != http.StatusUnauthorized || strings.TrimSpace(rec.Body.String()) != want {
				t.Fatalf("status = %d body = %q", rec.Code, rec.Body.String())
			}
			if !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") {
				t.Fatalf("content type = %q", rec.Header().Get("Content-Type"))
			}
			if len(lab.calls) != 0 {
				t.Fatalf("API calls = %v", lab.calls)
			}
		})
	}
	// skip 경로(로그인·갱신·가입과 그 하위)는 그대로 API 로 간다
	for _, p := range []string{"/api/auth/login", "/api/auth/refresh", "/api/auth/signup", "/api/auth/loginx"} {
		lab.reset()
		doAPI("POST", p, "-", "")
		if len(lab.calls) != 1 {
			t.Fatalf("%s: API calls = %v, want 1", p, lab.calls)
		}
	}
	// 공백 쿠키는 전역 미들웨어를 통과하고 API 가 판단한다
	lab.reset()
	if rec := doAPI("POST", "/api/mc-iam-manager/GetAllInfra", "%20", ""); rec.Code != http.StatusTeapot || len(lab.calls) != 1 {
		t.Fatalf("blank cookie: status = %d, calls = %v", rec.Code, lab.calls)
	}
	// 화면·/apix 는 기존 303
	for _, p := range []string{pageMenu, "/apix", "/apix/y", "/webconsole"} {
		if rec := doAPI("GET", p, "-", ""); rec.Code != http.StatusSeeOther {
			t.Fatalf("%s: status = %d, want 303", p, rec.Code)
		}
	}
	if rec := doAPI("GET", "/", "-", ""); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/auth/login" {
		t.Fatalf("/: status = %d location = %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := doAPI("GET", pageMenu, "", ""); rec.Code != http.StatusSeeOther {
		t.Fatalf("page with empty cookie: status = %d", rec.Code)
	}
}

// /auth/logout 은 두 토큰 쿠키를 지운다
func TestLogoutDeletesTokenCookies(t *testing.T) {
	newPageLab(t)
	for _, cookie := range []string{"", "user-token"} {
		rec := getPage(http.MethodGet, "/auth/logout", cookie)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d", rec.Code)
		}
		deleted := map[string]bool{}
		for _, c := range (&http.Response{Header: rec.Header()}).Cookies() {
			if (c.Name == "Authorization" || c.Name == "RefreshToken") && c.Path == "/" && c.Value == "" && c.MaxAge < 0 {
				deleted[c.Name] = true
			}
		}
		if !deleted["Authorization"] || !deleted["RefreshToken"] {
			t.Fatalf("Set-Cookie = %v", rec.Header().Values("Set-Cookie"))
		}
	}
	// pending 화면의 Logout 링크도 같은 경로를 쓴다
	rec := getPage(http.MethodGet, "/auth/pending", "user-token")
	if !strings.Contains(rec.Body.String(), `href="/auth/logout"`) {
		t.Fatal("pending page Logout link does not use /auth/logout")
	}
}

// 새 로그: reason·status·%q path 만. 토큰·query 값 없음, 줄바꿈 경로도 한 줄.
func TestPageTokenCheckLogs(t *testing.T) {
	logs := captureLogs(t)
	lab := newPageLab(t)
	lab.verifyReply = status(500)
	getPage(http.MethodGet, pageMenu+"?secretq=query-value-123", "token-value-abc")
	lab.verifyReply = status(401)
	getPage(http.MethodGet, "/webconsole/a%0Ab?x=query-value-123", "token-value-abc")
	getPage(http.MethodGet, pageMenu, "bad%0Atoken-value-abc")
	out := logs.String()
	for _, s := range []string{"token-value-abc", "query-value-123", "secretq"} {
		if strings.Contains(out, s) {
			t.Fatalf("log contains %q: %q", s, out)
		}
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.Contains(line, "[PageAuth]") && !strings.Contains(line, "reason=") {
			t.Fatalf("broken log line: %q", line)
		}
	}
	if !strings.Contains(out, `path="/webconsole/a\nb"`) {
		t.Fatalf("newline path not quoted on one line: %q", out)
	}
}

func TestPageVerifyTimeoutValue(t *testing.T) {
	if defaultPageVerifyTimeout != 5*time.Second {
		t.Fatalf("defaultPageVerifyTimeout = %v, want 5s", defaultPageVerifyTimeout)
	}
	if tokenVerifyClient.Timeout != 10*time.Second {
		t.Fatalf("124 verify timeout = %v, want 10s", tokenVerifyClient.Timeout)
	}
	if maxPageTokenBytes != 8*1024 {
		t.Fatalf("maxPageTokenBytes = %d", maxPageTokenBytes)
	}
}

// 화면 진입 토큰 갱신: front 서버가 RefreshToken 쿠키로 갱신하고 같은 요청에서 화면을 연다
func TestPageTokenRefresh(t *testing.T) {
	t.Run("success: cookies reset, handler and menus use the new token", func(t *testing.T) {
		logs := captureLogs(t)
		lab := newPageLab(t)
		rec := getPageWithRefresh(http.MethodGet, pageMenu, "expired-token", goodRefresh)
		assertPageOpened(t, rec)
		if !strings.Contains(rec.Body.String(), pageMarkMenu) {
			t.Fatal("original page was not rendered")
		}
		assertTokenCookie(t, rec, "Authorization", newAccess)
		assertTokenCookie(t, rec, "RefreshToken", newRefresh)
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Fatalf("Cache-Control = %q", cc)
		}
		want := "/api/verifytoken,/api/auth/refresh,/api/verifytoken,/api/mc-iam-manager/Getmenuresources,/api/mc-iam-manager/GetAllAvailableMenus"
		if got := strings.Join(lab.calls, ","); got != want {
			t.Fatalf("calls = %s", got)
		}
		for _, tok := range lab.menuTokens {
			if tok != newAccess {
				t.Fatalf("menu lookup used %q, want the new token", tok)
			}
		}
		if len(lab.refreshBody) != 1 || lab.refreshBody[0] != `application/json {"request":{"refresh_token":"`+goodRefresh+`"}}` {
			t.Fatalf("refresh request = %q", lab.refreshBody)
		}
		out := logs.String()
		if !strings.Contains(out, "reason=refreshed") {
			t.Fatalf("log = %q", out)
		}
		for _, s := range []string{goodRefresh, newAccess, newRefresh, "expired-token"} {
			if strings.Contains(out, s) {
				t.Fatalf("log contains a token: %q", out)
			}
		}
	})

	t.Run("top-level response format and URL-encoded cookie", func(t *testing.T) {
		lab := newPageLab(t)
		lab.refreshReply = func(w http.ResponseWriter, r *http.Request) {
			json.NewEncoder(w).Encode(map[string]string{"access_token": newAccess, "refresh_token": newRefresh})
		}
		rec := getPageWithRefresh(http.MethodGet, pageMenu, "expired-token", "good%2Erefresh%2Etoken")
		assertPageOpened(t, rec)
		assertTokenCookie(t, rec, "Authorization", newAccess)
		assertTokenCookie(t, rec, "RefreshToken", newRefresh)
		if !strings.Contains(lab.refreshBody[0], `"refresh_token":"`+goodRefresh+`"`) {
			t.Fatalf("cookie was not URL-decoded: %q", lab.refreshBody)
		}
	})

	t.Run("refresh_token not returned: RefreshToken cookie kept", func(t *testing.T) {
		lab := newPageLab(t)
		lab.refreshReply = func(w http.ResponseWriter, r *http.Request) {
			json.NewEncoder(w).Encode(map[string]interface{}{"responseData": map[string]interface{}{"access_token": newAccess, "expires_in": 3600}})
		}
		rec := getPageWithRefresh(http.MethodGet, pageMenu, "expired-token", goodRefresh)
		assertPageOpened(t, rec)
		assertTokenCookie(t, rec, "Authorization", newAccess)
		if responseCookies(rec)["RefreshToken"] != nil {
			t.Fatalf("RefreshToken must be kept: %v", rec.Header().Values("Set-Cookie"))
		}
	})

	t.Run("no or malformed RefreshToken cookie -> login without refresh", func(t *testing.T) {
		lab := newPageLab(t)
		for _, rc := range []string{"", "not-a-jwt", "a.b", "a..c", "undefined", "a.b.c%0A"} {
			lab.reset()
			rec := getPageWithRefresh(http.MethodGet, pageMenu, "expired-token", rc)
			assertLoginRedirect(t, rec)
			assertNoTokenCookies(t, rec)
			if lab.count("/api/auth/refresh") != 0 || lab.menuCalls() != 0 {
				t.Fatalf("%q: calls = %v", rc, lab.calls)
			}
		}
	})

	t.Run("malformed access token is refreshed without verify", func(t *testing.T) {
		lab := newPageLab(t)
		rec := getPageWithRefresh(http.MethodGet, pageMenu, "bad%0Atoken", goodRefresh)
		assertPageOpened(t, rec)
		assertTokenCookie(t, rec, "Authorization", newAccess)
		if got := strings.Join(lab.calls[:2], ","); got != "/api/auth/refresh,/api/verifytoken" {
			t.Fatalf("calls = %v", lab.calls)
		}
	})

	for _, code := range []int{400, 401, 403, 404} {
		t.Run("refresh rejected "+http.StatusText(code)+" -> cookies deleted, login", func(t *testing.T) {
			logs := captureLogs(t)
			lab := newPageLab(t)
			lab.refreshReply = status(code)
			rec := getPageWithRefresh(http.MethodGet, pageMenu, "expired-token", goodRefresh)
			assertLoginRedirect(t, rec)
			assertTokenCookiesDeleted(t, rec)
			if lab.count("/api/verifytoken") != 1 || lab.menuCalls() != 0 {
				t.Fatalf("calls = %v", lab.calls)
			}
			if !strings.Contains(logs.String(), "reason=refresh_failed") {
				t.Fatalf("log = %q", logs.String())
			}
		})
	}

	t.Run("new token also 401 -> cookies deleted, login", func(t *testing.T) {
		lab := newPageLab(t)
		lab.refreshReply = func(w http.ResponseWriter, r *http.Request) {
			json.NewEncoder(w).Encode(map[string]string{"access_token": "other.access.token"})
		}
		rec := getPageWithRefresh(http.MethodGet, pageMenu, "expired-token", goodRefresh)
		assertLoginRedirect(t, rec)
		assertTokenCookiesDeleted(t, rec)
		if lab.count("/api/verifytoken") != 2 || lab.count("/api/auth/refresh") != 1 {
			t.Fatalf("calls = %v", lab.calls)
		}
	})

	unavailable := []struct {
		name  string
		reply func(http.ResponseWriter, *http.Request)
	}{
		{"500", status(500)},
		{"503", status(503)},
		{"429", status(429)},
		{"302", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/elsewhere", 302) }},
		{"200 without token", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"responseData":{}}`)) }},
		{"200 non-JWT token", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"access_token":"plain"}`)) }},
		{"200 not JSON", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`<html>`)) }},
		{"timeout", func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }},
	}
	for _, tc := range unavailable {
		t.Run("refresh unavailable "+tc.name+" -> page opens", func(t *testing.T) {
			orig := pageRefreshTimeout
			pageRefreshTimeout = 300 * time.Millisecond
			t.Cleanup(func() { pageRefreshTimeout = orig })
			logs := captureLogs(t)
			lab := newPageLab(t)
			lab.refreshReply = tc.reply
			rec := getPageWithRefresh(http.MethodGet, pageMenu, "expired-token", goodRefresh)
			assertPageOpened(t, rec)
			assertNoTokenCookies(t, rec)
			if !strings.Contains(logs.String(), "reason=refresh_unavailable") {
				t.Fatalf("log = %q", logs.String())
			}
			if lab.count("/api/auth/refresh") != 1 || lab.count("/elsewhere") != 0 {
				t.Fatalf("calls = %v", lab.calls)
			}
		})
	}

	t.Run("refresh API connection refused -> page opens", func(t *testing.T) {
		newPageLab(t)
		srv := httptest.NewServer(http.NotFoundHandler())
		srv.Close()
		pointApiToServer(t, srv.URL)
		rec := getPageWithRefresh(http.MethodGet, pageMenu, "bad%0Atoken", goodRefresh)
		assertPageOpened(t, rec)
		assertNoTokenCookies(t, rec)
	})

	t.Run("new token verify unavailable -> page opens with the new tokens", func(t *testing.T) {
		logs := captureLogs(t)
		lab := newPageLab(t)
		lab.verifyReply = func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") == newAccess {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		}
		rec := getPageWithRefresh(http.MethodGet, pageMenu, "expired-token", goodRefresh)
		assertPageOpened(t, rec)
		// 갱신은 성공했으므로(이전 refresh token이 폐기됐을 수 있다) 새 토큰을 저장한다
		assertTokenCookie(t, rec, "Authorization", newAccess)
		assertTokenCookie(t, rec, "RefreshToken", newRefresh)
		if !strings.Contains(logs.String(), "reason=refresh_unavailable") {
			t.Fatalf("log = %q", logs.String())
		}
	})
}

// menuguard: 메뉴 조회 401 → 확인 401 → 갱신 → 새 토큰으로 메뉴 확인
func TestPageTokenRefreshMenuGuard(t *testing.T) {
	t.Run("menu 401 then refresh, menus checked with the new token", func(t *testing.T) {
		lab := newPageLab(t)
		n := 0
		lab.verifyReply = func(w http.ResponseWriter, r *http.Request) {
			n++
			if n == 1 || r.Header.Get("Authorization") == newAccess {
				w.WriteHeader(http.StatusNoContent) // 첫 확인은 통과, 메뉴 조회 뒤 재확인은 401
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		}
		lab.menuStatusFn = func(token string) int {
			if token == newAccess {
				return http.StatusOK
			}
			return http.StatusUnauthorized
		}
		rec := getPageWithRefresh(http.MethodGet, pageMenu, "user-token", goodRefresh)
		assertPageOpened(t, rec)
		if !strings.Contains(rec.Body.String(), pageMarkMenu) {
			t.Fatal("page not rendered")
		}
		assertTokenCookie(t, rec, "Authorization", newAccess)
		if lab.count("/api/auth/refresh") != 1 {
			t.Fatalf("refresh = %d", lab.count("/api/auth/refresh"))
		}
		// 기존 토큰으로 1번(401), 새 토큰으로 전체 메뉴·사용자 메뉴
		if strings.Join(lab.menuTokens, ",") != "user-token,"+newAccess+","+newAccess {
			t.Fatalf("menu tokens after refresh = %v", lab.menuTokens)
		}
	})

	t.Run("menu 401 again with the refreshed token: no second refresh", func(t *testing.T) {
		lab := newPageLab(t)
		lab.menuStatus = http.StatusUnauthorized
		rec := getPageWithRefresh(http.MethodGet, pageMenu, "expired-token", goodRefresh)
		// 갱신한 토큰은 확인을 통과하므로 화면을 열고 menuguard를 반복하지 않는다
		assertPageOpened(t, rec)
		assertTokenCookie(t, rec, "Authorization", newAccess)
		if lab.count("/api/auth/refresh") != 1 || lab.menuCalls() != 1 || lab.count("/api/verifytoken") != 3 {
			t.Fatalf("calls = %v", lab.calls)
		}
	})

	t.Run("refreshed token rejected in menuguard -> cookies deleted, login, no second refresh", func(t *testing.T) {
		lab := newPageLab(t)
		lab.menuStatus = http.StatusUnauthorized
		n := 0
		lab.verifyReply = func(w http.ResponseWriter, r *http.Request) {
			n++
			if n == 2 { // 갱신 직후 확인만 통과
				w.WriteHeader(http.StatusNoContent)
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		}
		rec := getPageWithRefresh(http.MethodGet, pageMenu, "expired-token", goodRefresh)
		assertLoginRedirect(t, rec)
		assertTokenCookiesDeleted(t, rec)
		if lab.count("/api/auth/refresh") != 1 {
			t.Fatalf("refresh = %d", lab.count("/api/auth/refresh"))
		}
	})

	t.Run("refresh unavailable then menu 401: open without retry", func(t *testing.T) {
		lab := newPageLab(t)
		lab.refreshReply = status(503)
		lab.menuStatus = http.StatusUnauthorized
		assertPageOpened(t, getPageWithRefresh(http.MethodGet, pageMenu, "expired-token", goodRefresh))
		if lab.count("/api/auth/refresh") != 1 {
			t.Fatalf("refresh = %d", lab.count("/api/auth/refresh"))
		}
	})
}

// 동시 요청: 같은 refresh token의 갱신은 한 번으로 묶인다
func TestPageTokenRefreshConcurrent(t *testing.T) {
	lab := newPageLab(t)
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseAll)
	lab.refreshReply = func(w http.ResponseWriter, r *http.Request) {
		<-release
		json.NewEncoder(w).Encode(map[string]interface{}{
			"responseData": map[string]string{"access_token": newAccess, "refresh_token": newRefresh},
		})
	}
	const n = 10
	var wg sync.WaitGroup
	recs := make([]*httptest.ResponseRecorder, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			recs[i] = getPageWithRefresh(http.MethodGet, pageMenu, "expired-token", goodRefresh)
		}(i)
	}
	// 모든 요청이 첫 확인을 마치고 갱신을 기다릴 때까지 둔다
	deadline := time.Now().Add(3 * time.Second)
	for lab.count("/api/verifytoken") < n && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	releaseAll()
	wg.Wait()
	if c := lab.count("/api/auth/refresh"); c != 1 {
		t.Fatalf("refresh calls = %d, want 1", c)
	}
	for _, rec := range recs {
		assertPageOpened(t, rec)
		assertTokenCookie(t, rec, "Authorization", newAccess)
		assertTokenCookie(t, rec, "RefreshToken", newRefresh)
	}
}

// 성공 결과는 30초 재사용, 실패는 재사용하지 않음, 만료 항목은 정리
func TestPageTokenRefreshReuse(t *testing.T) {
	if defaultRefreshReuseTTL != 30*time.Second || defaultPageRefreshTimeout != 5*time.Second {
		t.Fatalf("reuse TTL = %v, refresh timeout = %v", defaultRefreshReuseTTL, defaultPageRefreshTimeout)
	}
	t.Run("success reused within TTL, refreshed again after", func(t *testing.T) {
		orig := refreshReuseTTL
		refreshReuseTTL = 200 * time.Millisecond
		t.Cleanup(func() { refreshReuseTTL = orig })
		lab := newPageLab(t)
		for i := 0; i < 3; i++ {
			rec := getPageWithRefresh(http.MethodGet, pageMenu, "expired-token", goodRefresh)
			assertTokenCookie(t, rec, "Authorization", newAccess)
		}
		if c := lab.count("/api/auth/refresh"); c != 1 {
			t.Fatalf("refresh calls = %d, want 1 (reused)", c)
		}
		time.Sleep(250 * time.Millisecond)
		getPageWithRefresh(http.MethodGet, pageMenu, "expired-token", goodRefresh)
		if c := lab.count("/api/auth/refresh"); c != 2 {
			t.Fatalf("refresh calls = %d, want 2 after TTL", c)
		}
	})
	t.Run("expired entries are removed", func(t *testing.T) {
		newPageLab(t)
		pageRefreshState.mu.Lock()
		for i := 0; i < 5; i++ {
			pageRefreshState.done[tokenKey(strings.Repeat("x", i+1))] = refreshCacheEntry{expiresAt: time.Now().Add(-time.Second)}
		}
		pageRefreshState.mu.Unlock()
		getPageWithRefresh(http.MethodGet, pageMenu, "expired-token", goodRefresh)
		pageRefreshState.mu.Lock()
		size := len(pageRefreshState.done)
		_, stored := pageRefreshState.done[tokenKey(goodRefresh)]
		pageRefreshState.mu.Unlock()
		if size != 1 || !stored {
			t.Fatalf("cache size = %d stored = %v, want only the new entry", size, stored)
		}
	})
	t.Run("failures are not reused", func(t *testing.T) {
		for _, reply := range []func(http.ResponseWriter, *http.Request){status(503), status(401)} {
			lab := newPageLab(t)
			lab.refreshReply = reply
			getPageWithRefresh(http.MethodGet, pageMenu, "expired-token", goodRefresh)
			getPageWithRefresh(http.MethodGet, pageMenu, "expired-token", goodRefresh)
			if c := lab.count("/api/auth/refresh"); c != 2 {
				t.Fatalf("refresh calls = %d, want 2", c)
			}
		}
	})
	t.Run("different refresh tokens are not shared", func(t *testing.T) {
		lab := newPageLab(t)
		lab.refreshReply = func(w http.ResponseWriter, r *http.Request) {
			json.NewEncoder(w).Encode(map[string]string{"access_token": newAccess})
		}
		getPageWithRefresh(http.MethodGet, pageMenu, "expired-token", goodRefresh)
		getPageWithRefresh(http.MethodGet, pageMenu, "expired-token", "other.refresh.token")
		if c := lab.count("/api/auth/refresh"); c != 2 {
			t.Fatalf("refresh calls = %d, want 2", c)
		}
	})
}

// 갱신을 기다리는 중 원래 요청이 취소되면 화면을 만들지 않는다. 묶인 갱신은 끝까지 진행해 결과를 저장한다.
func TestPageTokenRefreshCanceledRequest(t *testing.T) {
	logs := captureLogs(t)
	lab := newPageLab(t)
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseAll := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseAll) // 실패해도 가짜 API 서버가 닫히도록
	lab.refreshReply = func(w http.ResponseWriter, r *http.Request) {
		<-release
		json.NewEncoder(w).Encode(map[string]string{"access_token": newAccess, "refresh_token": newRefresh})
	}
	front := httptest.NewServer(App())
	t.Cleanup(front.Close)

	conn, err := net.Dial("tcp", strings.TrimPrefix(front.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.Write([]byte("GET " + pageMenu + " HTTP/1.1\r\nHost: x\r\nCookie: Authorization=expired-token; RefreshToken=" + goodRefresh + "\r\n\r\n"))
	deadline := time.Now().Add(3 * time.Second)
	for lab.count("/api/auth/refresh") == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	conn.(*net.TCPConn).CloseWrite()
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	body, _ := io.ReadAll(bufio.NewReader(conn))
	if bytes.Contains(body, []byte(pageMarkMenu)) || bytes.Contains(body, []byte("<html")) || bytes.Contains(body, []byte("Set-Cookie")) {
		t.Fatalf("canceled request received a page (%d bytes)", len(body))
	}
	if !strings.Contains(logs.String(), "reason=client_canceled") {
		t.Fatalf("log = %q", logs.String())
	}
	if lab.menuCalls() != 0 {
		t.Fatalf("menu calls = %d", lab.menuCalls())
	}
	// 갱신은 계속 진행되어 다음 요청이 결과를 재사용한다
	releaseAll()
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		pageRefreshState.mu.Lock()
		_, ok := pageRefreshState.done[tokenKey(goodRefresh)]
		pageRefreshState.mu.Unlock()
		if ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	rec := getPageWithRefresh(http.MethodGet, pageMenu, "expired-token", goodRefresh)
	assertTokenCookie(t, rec, "Authorization", newAccess)
	if c := lab.count("/api/auth/refresh"); c != 1 {
		t.Fatalf("refresh calls = %d, want 1", c)
	}
}
