package jwt

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	gojwt "github.com/golang-jwt/jwt/v5"
)

// 시험용 키와 토큰은 실행마다 새로 만든다.
func newTestKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func jwk(kid string, pub *rsa.PublicKey) map[string]string {
	return map[string]string{
		"kid": kid, "kty": "RSA", "alg": "RS256", "use": "sig",
		"n": base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
		"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes()),
	}
}

// certsServer 응답 방식을 바꿀 수 있는 가짜 /api/auth/certs. 받은 요청 수를 센다.
type certsServer struct {
	*httptest.Server
	calls atomic.Int32
	mu    sync.Mutex
	mode  string // ok, status500, badjson, nokeys, slow
	keys  map[string]*rsa.PublicKey
	delay time.Duration
}

func newCertsServer(t *testing.T) *certsServer {
	t.Helper()
	cs := &certsServer{mode: "ok", keys: map[string]*rsa.PublicKey{}}
	cs.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cs.calls.Add(1)
		cs.mu.Lock()
		mode, delay := cs.mode, cs.delay
		var keys []map[string]string
		for kid, pub := range cs.keys {
			keys = append(keys, jwk(kid, pub))
		}
		cs.mu.Unlock()
		switch mode {
		case "status500":
			http.Error(w, "down", http.StatusInternalServerError)
		case "badjson":
			w.Write([]byte("{not json"))
		case "nokeys":
			json.NewEncoder(w).Encode(map[string]interface{}{"keys": []map[string]string{{"kid": "x", "kty": "EC"}}})
		case "slow":
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
			}
			json.NewEncoder(w).Encode(map[string]interface{}{"keys": keys})
		default:
			json.NewEncoder(w).Encode(map[string]interface{}{"keys": keys})
		}
	}))
	t.Cleanup(cs.Close)
	return cs
}

func (cs *certsServer) set(mode string, keys map[string]*rsa.PublicKey) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	cs.mode = mode
	if keys != nil {
		cs.keys = keys
	}
}

func (cs *certsServer) url() string { return cs.URL + "/api/auth/certs" }

// refusedURL 닫힌 포트 주소 (연결 거부)
func refusedURL(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	return "http://" + addr + "/api/auth/certs"
}

func sign(t *testing.T, key *rsa.PrivateKey, kid string, claims gojwt.MapClaims) string {
	t.Helper()
	tok := gojwt.NewWithClaims(gojwt.SigningMethodRS256, claims)
	if kid != "" {
		tok.Header["kid"] = kid
	}
	s, err := tok.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func claimsFor(exp time.Duration) gojwt.MapClaims {
	return gojwt.MapClaims{"preferred_username": "alice", "exp": time.Now().Add(exp).Unix()}
}

// 저장된 공개키 유무 × 조회 결과 × kid 에 따른 분류 (설계 7항 표)
func TestKeySet_Classification(t *testing.T) {
	key := newTestKey(t)
	valid := func(kid string) string { return sign(t, key, kid, claimsFor(time.Hour)) }

	t.Run("no stored keys, fetch ok, known kid", func(t *testing.T) {
		cs := newCertsServer(t)
		cs.set("ok", map[string]*rsa.PublicKey{"k1": &key.PublicKey})
		ks := NewKeySet(cs.url())
		if _, err := ks.ParseIAMToken(valid("k1")); err != nil {
			t.Fatalf("err = %v", err)
		}
		if cs.calls.Load() != 1 {
			t.Fatalf("fetches = %d, want 1", cs.calls.Load())
		}
	})

	t.Run("no stored keys, fetch ok, unknown kid -> 401", func(t *testing.T) {
		cs := newCertsServer(t)
		cs.set("ok", map[string]*rsa.PublicKey{"k1": &key.PublicKey})
		ks := NewKeySet(cs.url())
		_, err := ks.ParseIAMToken(valid("forged-kid"))
		if err == nil || errors.Is(err, ErrKeysUnavailable) {
			t.Fatalf("err = %v, want rejection that is not ErrKeysUnavailable", err)
		}
	})

	for _, mode := range []string{"refused", "status500", "badjson", "nokeys", "timeout"} {
		t.Run("no stored keys, fetch "+mode+" -> unavailable", func(t *testing.T) {
			cs := newCertsServer(t)
			url := cs.url()
			switch mode {
			case "refused":
				url = refusedURL(t)
			case "timeout":
				cs.mu.Lock()
				cs.mode, cs.delay = "slow", 2*time.Second
				cs.keys = map[string]*rsa.PublicKey{"k1": &key.PublicKey}
				cs.mu.Unlock()
			default:
				cs.set(mode, nil)
			}
			ks := NewKeySet(url)
			ks.client.Timeout = 200 * time.Millisecond
			_, err := ks.ParseIAMToken(valid("k1"))
			if !errors.Is(err, ErrKeysUnavailable) {
				t.Fatalf("err = %v, want ErrKeysUnavailable", err)
			}
		})
	}

	t.Run("no stored keys, failure within 30s -> unavailable without refetch, recovers after", func(t *testing.T) {
		cs := newCertsServer(t)
		cs.set("status500", map[string]*rsa.PublicKey{"k1": &key.PublicKey})
		ks := NewKeySet(cs.url())
		if _, err := ks.ParseIAMToken(valid("k1")); !errors.Is(err, ErrKeysUnavailable) {
			t.Fatalf("first: err = %v", err)
		}
		cs.set("ok", nil) // IAM 복구
		if _, err := ks.ParseIAMToken(valid("k1")); !errors.Is(err, ErrKeysUnavailable) {
			t.Fatalf("within 30s: err = %v, want ErrKeysUnavailable", err)
		}
		if cs.calls.Load() != 1 {
			t.Fatalf("fetches within 30s = %d, want 1", cs.calls.Load())
		}
		ks.fetchedAt = time.Now().Add(-minRefetchInterval - time.Second)
		if _, err := ks.ParseIAMToken(valid("k1")); err != nil {
			t.Fatalf("after 30s: err = %v", err)
		}
		if cs.calls.Load() != 2 {
			t.Fatalf("fetches = %d, want 2", cs.calls.Load())
		}
	})

	t.Run("stored keys, known kid works while IAM is down", func(t *testing.T) {
		cs := newCertsServer(t)
		cs.set("ok", map[string]*rsa.PublicKey{"k1": &key.PublicKey})
		ks := NewKeySet(cs.url())
		if _, err := ks.ParseIAMToken(valid("k1")); err != nil {
			t.Fatal(err)
		}
		cs.set("status500", nil)
		ks.fetchedAt = time.Now().Add(-time.Hour)
		if _, err := ks.ParseIAMToken(valid("k1")); err != nil {
			t.Fatalf("err = %v", err)
		}
		if cs.calls.Load() != 1 {
			t.Fatalf("fetches = %d, want 1", cs.calls.Load())
		}
	})

	t.Run("stored keys, unknown kid, fetch fails -> 401 and keys kept", func(t *testing.T) {
		cs := newCertsServer(t)
		cs.set("ok", map[string]*rsa.PublicKey{"k1": &key.PublicKey})
		ks := NewKeySet(cs.url())
		if _, err := ks.ParseIAMToken(valid("k1")); err != nil {
			t.Fatal(err)
		}
		ks.fetchedAt = time.Now().Add(-time.Hour)
		for _, mode := range []string{"status500", "badjson", "nokeys"} {
			cs.set(mode, nil)
			ks.fetchedAt = time.Now().Add(-time.Hour)
			_, err := ks.ParseIAMToken(valid("forged-kid"))
			if err == nil || errors.Is(err, ErrKeysUnavailable) {
				t.Fatalf("%s: err = %v, want 401 (not unavailable)", mode, err)
			}
			// 실패 후 30초 이내도 401
			if _, err := ks.ParseIAMToken(valid("forged-kid")); err == nil || errors.Is(err, ErrKeysUnavailable) {
				t.Fatalf("%s within 30s: err = %v", mode, err)
			}
			if _, err := ks.ParseIAMToken(valid("k1")); err != nil {
				t.Fatalf("%s: stored key lost: %v", mode, err)
			}
		}
		// 연결 거부
		ks.certsURL = refusedURL(t)
		ks.fetchedAt = time.Now().Add(-time.Hour)
		if _, err := ks.ParseIAMToken(valid("forged-kid")); err == nil || errors.Is(err, ErrKeysUnavailable) {
			t.Fatalf("refused: err = %v", err)
		}
	})

	t.Run("stored keys, unknown kid, fetch ok without kid -> 401, no refetch within 30s", func(t *testing.T) {
		cs := newCertsServer(t)
		cs.set("ok", map[string]*rsa.PublicKey{"k1": &key.PublicKey})
		ks := NewKeySet(cs.url())
		if _, err := ks.ParseIAMToken(valid("k1")); err != nil {
			t.Fatal(err)
		}
		ks.fetchedAt = time.Now().Add(-time.Hour)
		for i := 0; i < 3; i++ {
			if _, err := ks.ParseIAMToken(valid("forged-kid")); err == nil || errors.Is(err, ErrKeysUnavailable) {
				t.Fatalf("#%d: err = %v", i, err)
			}
		}
		if cs.calls.Load() != 2 {
			t.Fatalf("fetches = %d, want 2", cs.calls.Load())
		}
	})

	t.Run("key rotation: new kid fetched immediately", func(t *testing.T) {
		newKey := newTestKey(t)
		cs := newCertsServer(t)
		cs.set("ok", map[string]*rsa.PublicKey{"k1": &key.PublicKey})
		ks := NewKeySet(cs.url())
		if _, err := ks.ParseIAMToken(valid("k1")); err != nil {
			t.Fatal(err)
		}
		ks.fetchedAt = time.Now().Add(-time.Hour)
		cs.set("ok", map[string]*rsa.PublicKey{"k2": &newKey.PublicKey})
		if _, err := ks.ParseIAMToken(sign(t, newKey, "k2", claimsFor(time.Hour))); err != nil {
			t.Fatalf("rotated key: %v", err)
		}
	})
}

// 공개키가 없어도 형식·alg·kid·시간 오류는 401 이어야 한다 (설계 7항 "503으로 바꾸지 않는 것").
func TestKeySet_NotUnavailable(t *testing.T) {
	key, otherKey := newTestKey(t), newTestKey(t)
	noExp := claimsFor(time.Hour)
	delete(noExp, "exp")
	notYet := claimsFor(time.Hour)
	notYet["nbf"] = time.Now().Add(10 * time.Minute).Unix()

	hs256 := gojwt.NewWithClaims(gojwt.SigningMethodHS256, claimsFor(time.Hour))
	hs256.Header["kid"] = "k1"
	hsToken, _ := hs256.SignedString([]byte("test-secret"))
	none := gojwt.NewWithClaims(gojwt.SigningMethodNone, claimsFor(time.Hour))
	none.Header["kid"] = "k1"
	noneToken, _ := none.SignedString(gojwt.UnsafeAllowNoneSignatureType)
	good := sign(t, key, "k1", claimsFor(time.Hour))
	parts := strings.Split(good, ".")

	rejected := map[string]string{
		"empty":         "",
		"malformed":     "abc.def.ghi",
		"bad base64":    parts[0] + "." + parts[1] + ".%%%",
		"HS256":         hsToken,
		"alg none":      noneToken,
		"no kid":        sign(t, key, "", claimsFor(time.Hour)),
		"expired":       sign(t, key, "k1", claimsFor(-time.Minute)),
		"expired other": sign(t, otherKey, "k1", claimsFor(-time.Minute)),
		"no exp":        sign(t, key, "k1", noExp),
		"nbf in future": sign(t, key, "k1", notYet),
	}

	cs := newCertsServer(t)
	cs.set("status500", nil)
	for name, tok := range rejected {
		t.Run("keys unavailable/"+name, func(t *testing.T) {
			ks := NewKeySet(cs.url())
			_, err := ks.ParseIAMToken(tok)
			if err == nil || errors.Is(err, ErrKeysUnavailable) {
				t.Fatalf("err = %v, want 401 (not unavailable)", err)
			}
		})
	}

	// 키가 없으면 서명 불일치는 확인할 수 없으므로 시간이 맞는 위조 토큰은 503이다(장애 때 여는 범위)
	t.Run("keys unavailable/signed by other key with valid time is unavailable", func(t *testing.T) {
		ks := NewKeySet(cs.url())
		if _, err := ks.ParseIAMToken(sign(t, otherKey, "k1", claimsFor(time.Hour))); !errors.Is(err, ErrKeysUnavailable) {
			t.Fatalf("err = %v, want ErrKeysUnavailable", err)
		}
	})

	// 저장된 키가 있으면 서명 불일치·만료 등은 모두 401
	ok := newCertsServer(t)
	ok.set("ok", map[string]*rsa.PublicKey{"k1": &key.PublicKey})
	ks := NewKeySet(ok.url())
	if _, err := ks.ParseIAMToken(good); err != nil {
		t.Fatal(err)
	}
	rejected["other key"] = sign(t, otherKey, "k1", claimsFor(time.Hour))
	rejected["tampered payload"] = parts[0] + "." + strings.Split(sign(t, otherKey, "k1", gojwt.MapClaims{"preferred_username": "bob", "exp": time.Now().Add(time.Hour).Unix()}), ".")[1] + "." + parts[2]
	for name, tok := range rejected {
		t.Run("stored keys/"+name, func(t *testing.T) {
			_, err := ks.ParseIAMToken(tok)
			if err == nil || errors.Is(err, ErrKeysUnavailable) {
				t.Fatalf("err = %v, want 401 (not unavailable)", err)
			}
		})
	}
}

// 알 수 없는 kid 오류 문구에 토큰에서 온 kid 값을 넣지 않는다(로그에 남으므로).
func TestKeySet_UnknownKidErrorOmitsKid(t *testing.T) {
	key := newTestKey(t)
	cs := newCertsServer(t)
	cs.set("ok", map[string]*rsa.PublicKey{"k1": &key.PublicKey})
	ks := NewKeySet(cs.url())
	const marker = "kid-marker-0123456789"
	_, err := ks.ParseIAMToken(sign(t, key, marker, claimsFor(time.Hour)))
	if err == nil {
		t.Fatal("want error")
	}
	if strings.Contains(err.Error(), marker) {
		t.Fatalf("error contains token kid: %v", err)
	}
	// 30초 이내 재요청 경로도 같다
	if _, err := ks.ParseIAMToken(sign(t, key, marker, claimsFor(time.Hour))); err == nil || strings.Contains(err.Error(), marker) {
		t.Fatalf("within 30s: %v", err)
	}
}

// 공개키 조회 제한 시간은 front 화면 확인(5초)보다 짧은 3초다.
func TestKeySet_FetchTimeout(t *testing.T) {
	if certsFetchTimeout != 3*time.Second {
		t.Fatalf("certsFetchTimeout = %v, want 3s", certsFetchTimeout)
	}
	if got := NewKeySet("http://127.0.0.1:9/api/auth/certs").client.Timeout; got != certsFetchTimeout {
		t.Fatalf("client timeout = %v", got)
	}
}

// 동시 요청: 첫 조회 중인 동안 다른 요청은 기다리고, 결과는 kid 별 분류와 같다. 조회는 1번이다.
func TestKeySet_Concurrent(t *testing.T) {
	key := newTestKey(t)
	cs := newCertsServer(t)
	cs.mu.Lock()
	cs.mode, cs.delay = "slow", 100*time.Millisecond
	cs.keys = map[string]*rsa.PublicKey{"k1": &key.PublicKey}
	cs.mu.Unlock()
	ks := NewKeySet(cs.url())
	valid := sign(t, key, "k1", claimsFor(time.Hour))
	forged := sign(t, key, "forged-kid", claimsFor(time.Hour))

	var wg sync.WaitGroup
	var okCount, rejected atomic.Int32
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			tok := valid
			if i%2 == 1 {
				tok = forged
			}
			_, err := ks.ParseIAMToken(tok)
			switch {
			case err == nil && tok == valid:
				okCount.Add(1)
			case err != nil && tok == forged && !errors.Is(err, ErrKeysUnavailable):
				rejected.Add(1)
			}
		}(i)
	}
	wg.Wait()
	if okCount.Load() != 25 || rejected.Load() != 25 {
		t.Fatalf("ok = %d, rejected = %d, want 25/25", okCount.Load(), rejected.Load())
	}
	if cs.calls.Load() != 1 {
		t.Fatalf("fetches = %d, want 1", cs.calls.Load())
	}
}
