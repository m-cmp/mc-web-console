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
	refreshMark  = `id="session-refresh"`
	pageMarkMenu = "infraworkloads"
)

// pageLab 가짜 API 서버: /api/verifytoken 과 메뉴 조회 두 가지. 호출 순서를 기록한다.
type pageLab struct {
	mu          sync.Mutex
	calls       []string
	verifyReply func(w http.ResponseWriter, r *http.Request)
	menuStatus  int
	srv         *httptest.Server
}

func newPageLab(t *testing.T) *pageLab {
	t.Helper()
	lab := &pageLab{menuStatus: http.StatusOK}
	lab.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lab.mu.Lock()
		lab.calls = append(lab.calls, r.URL.Path)
		reply, menuStatus := lab.verifyReply, lab.menuStatus
		lab.mu.Unlock()
		switch r.URL.Path {
		case "/api/verifytoken":
			if reply != nil {
				reply(w, r)
				return
			}
			if r.Header.Get("Authorization") == "user-token" {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
		case "/api/mc-iam-manager/Getmenuresources", "/api/mc-iam-manager/GetAllAvailableMenus":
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
	return lab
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
	req := httptest.NewRequest(method, path, nil)
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: "Authorization", Value: cookie})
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

func assertRefreshPage(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), refreshMark) {
		t.Fatalf("status = %d, want 401 session refresh page", rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", cc)
	}
	if strings.Contains(rec.Body.String(), "page-header-btn-list") || strings.Contains(rec.Body.String(), "sidebar") {
		t.Fatal("refresh page must not contain the layout")
	}
}

func assertPageOpened(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), refreshMark) {
		t.Fatalf("status = %d, want the page (200) without refresh page", rec.Code)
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
		refresh bool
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
				assertRefreshPage(t, rec)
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
			assertRefreshPage(t, rec)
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
	if bytes.Contains(body, []byte(refreshMark)) || bytes.Contains(body, []byte(pageMarkMenu)) || bytes.Contains(body, []byte("<html")) {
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
		assertRefreshPage(t, rec)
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
		assertRefreshPage(t, getPage(http.MethodGet, pageMenu, "invalid-token"))
		if lab.menuCalls() != 0 {
			t.Fatal("menus were requested")
		}
	})
	recheck := []struct {
		name    string
		second  func(http.ResponseWriter, *http.Request)
		refresh bool
	}{
		{"menu 401, recheck 401 -> refresh", status(401), true},
		{"menu 401, recheck 204 -> open once", status(204), false},
		{"menu 401, recheck 500 -> open", status(500), false},
		{"menu 401, recheck 400 -> refresh", status(400), true},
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
				assertRefreshPage(t, rec)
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
