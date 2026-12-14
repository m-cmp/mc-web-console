package actions

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	cmdRoute    = "/api/mc-infra-manager/PostCmdInfra"
	uploadRoute = "/api/mc-infra-manager/PostFileToInfra"

	cmdBody = `{"pathParams":{"nsId":"ns1","infraId":"infra1"},"queryParams":{"nodeId":"n1"},` +
		`"Request":{"command":["cmd-secret"],"userName":"cb-user"}}`
)

func uploadBody() string {
	return `{"pathParams":{"nsId":"ns1","infraId":"infra1"},"queryParams":{"nodeId":"n1"},` +
		`"request":{"path":"/tmp","file":{"name":"a.txt","data":"data:text/plain;base64,` +
		base64.StdEncoding.EncodeToString([]byte("file-secret")) + `"}}}`
}

var protectedRoutes = []struct{ path, body string }{
	{cmdRoute, cmdBody},
	{uploadRoute, uploadBody()},
}

// authLab 토큰 검증 API·getapihosts(가짜 API 서버)와 가짜 mc-infra-manager.
type authLab struct {
	mu          sync.Mutex
	valid       map[string]bool
	verified    []string // 검증 요청으로 받은 Authorization
	hostCalls   int
	infra       []infraCall
	verifyReply func(w http.ResponseWriter, r *http.Request) // nil이면 valid로 판정
	api, mgr    *httptest.Server
}

type infraCall struct {
	uri, auth, user, pass, contentType, body, path, file, fileName string
}

func newAuthLab(t *testing.T, infraAuthType string) *authLab {
	t.Helper()
	lab := &authLab{valid: map[string]bool{"valid-token": true}}

	lab.mgr = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := infraCall{uri: r.URL.RequestURI(), auth: r.Header.Get("Authorization"), contentType: r.Header.Get("Content-Type")}
		call.user, call.pass, _ = r.BasicAuth()
		if strings.HasPrefix(call.contentType, "multipart/form-data") {
			call.path = r.FormValue("path")
			if f, h, err := r.FormFile("file"); err == nil {
				b, _ := io.ReadAll(f)
				call.file, call.fileName = string(b), h.Filename
			}
		} else {
			b, _ := io.ReadAll(r.Body)
			call.body = string(b)
		}
		lab.mu.Lock()
		lab.infra = append(lab.infra, call)
		lab.mu.Unlock()
		w.Write([]byte(`{"results":[{"nodeId":"n1"}]}`))
	}))
	t.Cleanup(lab.mgr.Close)

	lab.api = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorization := r.Header.Get("Authorization")
		lab.mu.Lock()
		ok, reply := lab.valid[authorization], lab.verifyReply
		if r.URL.Path == "/api/verifytoken" {
			lab.verified = append(lab.verified, r.Method+" "+authorization)
		} else {
			lab.hostCalls++
		}
		lab.mu.Unlock()

		if r.URL.Path == "/api/verifytoken" && reply != nil {
			reply(w, r)
			return
		}
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/api/verifytoken" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		json.NewEncoder(w).Encode(map[string]interface{}{
			"responseData": map[string]FrameworkHost{"mc-infra-manager": {BaseURL: lab.mgr.URL + "/tumblebug", AuthType: infraAuthType}},
		})
	}))
	t.Cleanup(lab.api.Close)

	pointApiToServer(t, lab.api.URL)
	t.Setenv("MC_WEB_CONSOLE_INFRA_MANAGER_URL", "")
	t.Setenv("MC_WEB_CONSOLE_INFRA_MANAGER_USER", "infra-user")
	t.Setenv("MC_WEB_CONSOLE_INFRA_MANAGER_PASS", "infra-pass")
	resetApiHostsCache()
	t.Cleanup(resetApiHostsCache)
	return lab
}

func (l *authLab) infraCalls() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.infra)
}

func (l *authLab) warmCache() {
	apiHostsCache.mu.Lock()
	apiHostsCache.hosts = map[string]FrameworkHost{"mc-infra-manager": {BaseURL: l.mgr.URL + "/tumblebug", AuthType: "basic"}}
	apiHostsCache.storedAt = time.Now()
	apiHostsCache.mu.Unlock()
}

// countingBody 핸들러가 본문을 읽었는지 확인한다.
type countingBody struct {
	io.Reader
	reads int
}

func (b *countingBody) Read(p []byte) (int, error) { b.reads++; return b.Reader.Read(p) }

func doRoute(path, body, cookie, header string) (*httptest.ResponseRecorder, *countingBody) {
	cb := &countingBody{Reader: strings.NewReader(body)}
	req := httptest.NewRequest(http.MethodPost, path, cb)
	req.Header.Set("Content-Type", "application/json")
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: "Authorization", Value: cookie})
	}
	if header != "" {
		req.Header.Set("Authorization", header)
	}
	rec := httptest.NewRecorder()
	App().ServeHTTP(rec, req)
	return rec, cb
}

// assertAuthError API 서버의 오류 응답(CustomErrorHandler)과 같은 형식인지 확인한다.
func assertAuthError(t *testing.T, rec *httptest.ResponseRecorder, code int) {
	t.Helper()
	if rec.Code != code {
		t.Fatalf("status = %d, want %d (%s)", rec.Code, code, rec.Body.String())
	}
	var parsed struct {
		ResponseData interface{} `json:"responseData"`
		Status       struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &parsed); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if parsed.ResponseData != nil || parsed.Status.Code != code || parsed.Status.Message == "" {
		t.Fatalf("unexpected error body: %s", rec.Body.String())
	}
}

func TestProtectedRoutesTokenMatrix(t *testing.T) {
	modes := map[string]func(t *testing.T, lab *authLab){
		"env url": func(t *testing.T, lab *authLab) {
			t.Setenv("MC_WEB_CONSOLE_INFRA_MANAGER_URL", lab.mgr.URL+"/tumblebug")
		},
		"warm cache": func(t *testing.T, lab *authLab) { lab.warmCache() },
		"cold cache": func(t *testing.T, lab *authLab) {},
	}
	tokens := []struct {
		name, cookie string
		want         int
	}{
		{"none", "", http.StatusUnauthorized}, // 전역 IsTokenExistMiddleware가 먼저 JSON 401로 응답한다
		{"invalid", "invalid-token", http.StatusUnauthorized},
		{"expired", "expired-token", http.StatusUnauthorized},
		{"valid", "valid-token", http.StatusOK},
	}
	for mode, setup := range modes {
		for _, route := range protectedRoutes {
			for _, tok := range tokens {
				t.Run(mode+route.path+"/"+tok.name, func(t *testing.T) {
					lab := newAuthLab(t, "basic")
					setup(t, lab)
					rec, body := doRoute(route.path, route.body, tok.cookie, "")
					if tok.want == http.StatusOK {
						if rec.Code != http.StatusOK || lab.infraCalls() != 1 {
							t.Fatalf("status = %d, infra calls = %d", rec.Code, lab.infraCalls())
						}
						return
					}
					if tok.want == http.StatusUnauthorized {
						assertAuthError(t, rec, http.StatusUnauthorized)
					} else if rec.Code != tok.want {
						t.Fatalf("status = %d, want %d", rec.Code, tok.want)
					}
					if n := lab.infraCalls(); n != 0 {
						t.Fatalf("mc-infra-manager received %d calls", n)
					}
					if body.reads != 0 || lab.hostCalls != 0 {
						t.Fatalf("work before verification: body reads = %d, getapihosts calls = %d", body.reads, lab.hostCalls)
					}
				})
			}
		}
	}
}

func TestProtectedRoutesRejectMalformedCookieToken(t *testing.T) {
	for _, cookie := range []string{"bad%0Atoken", "bad%00token"} {
		lab := newAuthLab(t, "basic")
		t.Setenv("MC_WEB_CONSOLE_INFRA_MANAGER_URL", lab.mgr.URL)
		rec, _ := doRoute(cmdRoute, cmdBody, cookie, "")
		assertAuthError(t, rec, http.StatusUnauthorized)
		if lab.infraCalls() != 0 {
			t.Fatal("mc-infra-manager was called")
		}
	}
}

func TestProtectedRoutesFailClosed(t *testing.T) {
	origTimeout := tokenVerifyClient.Timeout
	tokenVerifyClient.Timeout = 200 * time.Millisecond
	t.Cleanup(func() { tokenVerifyClient.Timeout = origTimeout })

	redirected := 0
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected++
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(target.Close)

	status := func(code int) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) }
	}
	replies := map[string]func(http.ResponseWriter, *http.Request){
		"500": status(500), "404 (older API)": status(404), "200": status(200), "403": status(403),
		"302": func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, http.StatusFound) },
		"307": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
		},
		"timeout": func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() },
	}
	for name, reply := range replies {
		for _, route := range protectedRoutes {
			t.Run(name+route.path, func(t *testing.T) {
				lab := newAuthLab(t, "basic")
				t.Setenv("MC_WEB_CONSOLE_INFRA_MANAGER_URL", lab.mgr.URL)
				lab.verifyReply = reply
				rec, body := doRoute(route.path, route.body, "valid-token", "")
				assertAuthError(t, rec, http.StatusServiceUnavailable)
				if lab.infraCalls() != 0 || body.reads != 0 {
					t.Fatalf("infra calls = %d, body reads = %d", lab.infraCalls(), body.reads)
				}
			})
		}
	}
	if redirected != 0 {
		t.Fatalf("redirect was followed %d times", redirected)
	}

	for _, route := range protectedRoutes {
		t.Run("connection refused"+route.path, func(t *testing.T) {
			lab := newAuthLab(t, "basic")
			lab.warmCache()
			lab.api.Close()
			rec, _ := doRoute(route.path, route.body, "valid-token", "")
			assertAuthError(t, rec, http.StatusServiceUnavailable)
			if lab.infraCalls() != 0 {
				t.Fatal("mc-infra-manager was called")
			}
		})
	}
}

func TestProtectedRoutesVerifyEveryRequest(t *testing.T) {
	for _, route := range protectedRoutes {
		lab := newAuthLab(t, "basic")
		lab.warmCache()
		for i := 0; i < 2; i++ {
			if rec, _ := doRoute(route.path, route.body, "valid-token", ""); rec.Code != http.StatusOK {
				t.Fatalf("status = %d", rec.Code)
			}
		}
		lab.mu.Lock()
		lab.valid = map[string]bool{} // 로그아웃·만료
		lab.mu.Unlock()
		rec, _ := doRoute(route.path, route.body, "valid-token", "")
		assertAuthError(t, rec, http.StatusUnauthorized)
		if len(lab.verified) != 3 || lab.infraCalls() != 2 {
			t.Fatalf("verifications = %d, infra calls = %d", len(lab.verified), lab.infraCalls())
		}
	}
}

// 검증한 토큰과 bearer로 전달하는 토큰은 항상 쿠키에서 온 같은 값이어야 한다.
func TestProtectedRoutesHeaderCookieMismatch(t *testing.T) {
	for _, route := range protectedRoutes {
		t.Run("invalid cookie, valid header"+route.path, func(t *testing.T) {
			lab := newAuthLab(t, "bearer")
			rec, _ := doRoute(route.path, route.body, "invalid-token", "Bearer valid-token")
			assertAuthError(t, rec, http.StatusUnauthorized)
			if lab.infraCalls() != 0 {
				t.Fatal("mc-infra-manager was called")
			}
		})
		t.Run("valid cookie, other header"+route.path, func(t *testing.T) {
			lab := newAuthLab(t, "bearer")
			rec, _ := doRoute(route.path, route.body, "valid-token", "Bearer other-token")
			if rec.Code != http.StatusOK || lab.infraCalls() != 1 {
				t.Fatalf("status = %d, infra calls = %d", rec.Code, lab.infraCalls())
			}
			if len(lab.verified) != 1 || lab.verified[0] != "POST valid-token" || lab.infra[0].auth != "Bearer valid-token" {
				t.Fatalf("verified %q, forwarded %q", lab.verified[0], lab.infra[0].auth)
			}
		})
	}
}

func TestProtectedRoutesForwardUnchanged(t *testing.T) {
	lab := newAuthLab(t, "basic")
	for _, route := range protectedRoutes {
		rec, _ := doRoute(route.path, route.body, "valid-token", "")
		want := `{"responseData":{"results":[{"nodeId":"n1"}]},"status":{"code":200,"message":"OK"}}`
		if strings.TrimSpace(rec.Body.String()) != want {
			t.Fatalf("response = %s", rec.Body.String())
		}
	}
	cmd, file := lab.infra[0], lab.infra[1]
	if cmd.uri != "/tumblebug/ns/ns1/cmd/infra/infra1?nodeId=n1" || cmd.contentType != "application/json" ||
		cmd.body != `{"command":["cmd-secret"],"userName":"cb-user"}` {
		t.Fatalf("unexpected command request: %+v", cmd)
	}
	if file.uri != "/tumblebug/ns/ns1/transferFile/infra/infra1?nodeId=n1" ||
		file.path != "/tmp" || file.fileName != "a.txt" || file.file != "file-secret" {
		t.Fatalf("unexpected file request: %+v", file)
	}
	for _, call := range lab.infra {
		if call.user != "infra-user" || call.pass != "infra-pass" {
			t.Fatal("basic auth was not applied")
		}
	}
}

func TestProtectedRoutesDoNotLogSecrets(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	e := App()
	origOut := e.Logger.Output()
	e.Logger.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr); e.Logger.SetOutput(origOut) })

	for _, route := range protectedRoutes {
		lab := newAuthLab(t, "basic")
		doRoute(route.path, route.body, "valid-token", "Bearer header-token")
		doRoute(route.path, route.body, "invalid-token", "")
		doRoute(route.path, route.body, "bad%0Atoken", "")
		lab.api.Close()
		doRoute(route.path, route.body, "valid-token", "")
	}
	if buf.Len() == 0 {
		t.Fatal("no log output captured")
	}
	secrets := []string{"valid-token", "header-token", "invalid-token", "bad", "cmd-secret", "file-secret",
		base64.StdEncoding.EncodeToString([]byte("file-secret"))}
	for i, s := range secrets {
		if strings.Contains(buf.String(), s) {
			t.Errorf("log contains %s", fmt.Sprintf("secret #%d", i))
		}
	}
}
