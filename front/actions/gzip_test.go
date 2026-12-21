package actions

import (
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
)

func gunzip(t *testing.T, b []byte) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("gunzip: %v", err)
	}
	return out
}

// Pages are compressed when the browser accepts gzip.
func TestGzipCompressesPages(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/auth/login", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	App().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ce := rec.Header().Get("Content-Encoding"); ce != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", ce)
	}
	if body := gunzip(t, rec.Body.Bytes()); !strings.Contains(string(body), "loginbtn") {
		t.Fatal("decompressed body is not the login page")
	}
}

// No compression without Accept-Encoding: gzip.
func TestGzipNotUsedWithoutAcceptEncoding(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/auth/login", nil)
	rec := httptest.NewRecorder()
	App().ServeHTTP(rec, req)

	if ce := rec.Header().Get("Content-Encoding"); ce != "" {
		t.Fatalf("Content-Encoding = %q, want none", ce)
	}
}

// /api is a reverse proxy: an upstream response that is already gzip-encoded
// must reach the browser encoded once, not twice.
func TestGzipSkipsApiProxy(t *testing.T) {
	// Random data so that the gzip body stays above the 1KB MinLength.
	raw := make([]byte, 4096)
	rand.Read(raw)
	plain := base64.StdEncoding.EncodeToString(raw)
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	zw.Write([]byte(plain))
	zw.Close()
	if gz.Len() < 1024 {
		t.Fatalf("upstream gzip body = %d bytes, must exceed MinLength", gz.Len())
	}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		w.Write(gz.Bytes())
	}))
	defer upstream.Close()

	u, _ := url.Parse(upstream.URL)
	orig := proxy
	proxy = httputil.NewSingleHostReverseProxy(u)
	t.Cleanup(func() { proxy = orig })

	req := httptest.NewRequest(http.MethodGet, "/api/some/thing", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	req.AddCookie(&http.Cookie{Name: "Authorization", Value: "token"})
	rec := httptest.NewRecorder()
	App().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := string(gunzip(t, rec.Body.Bytes())); got != plain {
		t.Fatal("api response was not passed through with a single gzip encoding")
	}
}

func TestSkipGzip(t *testing.T) {
	cases := map[string]bool{
		"/api/some/thing":                 true,
		"/assets/abc.woff2":               true,
		"/assets/abc.woff":                true,
		"/assets/abc.png":                 true,
		"/assets/application.abc.css":     false,
		"/assets/application.abc.js":      false,
		"/assets/abc.ttf":                 false,
		"/auth/login":                     false,
		"/webconsole/operations/manage/x": false,
	}
	for p, want := range cases {
		c := App().NewContext(httptest.NewRequest(http.MethodGet, p, nil), httptest.NewRecorder())
		if got := skipGzip(c); got != want {
			t.Errorf("skipGzip(%q) = %v, want %v", p, got, want)
		}
	}
}
