package service

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func okRegistry() interface{} {
	return map[string]interface{}{
		"Services": map[string]interface{}{
			"mc-infra-manager": map[string]interface{}{"BaseURL": "http://registry-infra:1323"},
		},
		"ServiceActions": map[string]interface{}{
			"mc-infra-manager": map[string]interface{}{
				"Ping": map[string]interface{}{"Method": "get", "ResourcePath": "/ping"},
			},
		},
	}
}

func emptyRegistry() interface{} {
	return map[string]interface{}{"Services": map[string]interface{}{}}
}

var errDown = errors.New("registry down")

// countingFetch 호출 수를 세고 mode에 따라 결과를 돌려준다.
type countingFetch struct {
	calls atomic.Int64
	mode  atomic.Value // "ok" | "fail" | "empty" | "hang"
	gate  chan struct{} // nil이 아니면 닫힐 때까지 기다린다
}

func newCountingFetch(mode string) *countingFetch {
	f := &countingFetch{}
	f.mode.Store(mode)
	return f
}

func (f *countingFetch) fetch(ctx context.Context) (interface{}, error) {
	f.calls.Add(1)
	if f.gate != nil {
		<-f.gate
	}
	switch f.mode.Load().(string) {
	case "fail":
		return nil, errDown
	case "empty":
		return emptyRegistry(), nil
	case "hang":
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return okRegistry(), nil
}

func parallel(n int, fn func()) {
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func() { defer wg.Done(); fn() }()
	}
	wg.Wait()
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in time")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestRefresh_ColdConcurrentRequestsShareOneFetch(t *testing.T) {
	rc := NewRegistryCache(time.Minute)
	f := newCountingFetch("ok")
	f.gate = make(chan struct{})
	go func() { time.Sleep(50 * time.Millisecond); close(f.gate) }()

	var errs atomic.Int64
	parallel(50, func() {
		if err := rc.Refresh(context.Background(), f.fetch); err != nil {
			errs.Add(1)
		}
	})
	if got := f.calls.Load(); got != 1 {
		t.Fatalf("fetch calls = %d, want 1", got)
	}
	if errs.Load() != 0 {
		t.Fatalf("%d waiters got an error", errs.Load())
	}
	if rc.GetBaseURL("mc-infra-manager", "Ping") != "http://registry-infra:1323" {
		t.Fatal("registry result not stored")
	}
}

func TestRefresh_FreshCacheDoesNotFetch(t *testing.T) {
	rc := NewRegistryCache(time.Minute)
	f := newCountingFetch("ok")
	for i := 0; i < 100; i++ {
		_ = rc.Refresh(context.Background(), f.fetch)
	}
	if got := f.calls.Load(); got != 1 {
		t.Fatalf("fetch calls = %d, want 1", got)
	}
}

func TestRefresh_FailureIsCachedWithBackoff(t *testing.T) {
	rc := NewRegistryCache(time.Minute).WithRetryPolicy(100*time.Millisecond, 400*time.Millisecond, time.Second)
	f := newCountingFetch("fail")

	for i := 0; i < 100; i++ {
		if err := rc.Refresh(context.Background(), f.fetch); !errors.Is(err, errDown) {
			t.Fatalf("Refresh err = %v, want errDown", err)
		}
	}
	parallel(50, func() { _ = rc.Refresh(context.Background(), f.fetch) })
	if got := f.calls.Load(); got != 1 {
		t.Fatalf("fetch calls during first backoff = %d, want 1", got)
	}
	if rc.GetAllServices() != nil {
		t.Fatal("no services expected after failure")
	}

	// 첫 간격(100ms)이 지나면 한 번 더 조회, 다음 간격은 200ms
	time.Sleep(120 * time.Millisecond)
	parallel(20, func() { _ = rc.Refresh(context.Background(), f.fetch) })
	if got := f.calls.Load(); got != 2 {
		t.Fatalf("fetch calls after first backoff = %d, want 2", got)
	}
	time.Sleep(120 * time.Millisecond)
	_ = rc.Refresh(context.Background(), f.fetch)
	if got := f.calls.Load(); got != 2 {
		t.Fatalf("second backoff should be doubled; fetch calls = %d, want 2", got)
	}
}

func TestRefresh_EmptyListIsFailure(t *testing.T) {
	rc := NewRegistryCache(time.Minute).WithRetryPolicy(time.Second, time.Second, time.Second)
	f := newCountingFetch("empty")
	for i := 0; i < 50; i++ {
		if err := rc.Refresh(context.Background(), f.fetch); !errors.Is(err, ErrRegistryEmpty) {
			t.Fatalf("Refresh err = %v, want ErrRegistryEmpty", err)
		}
	}
	if got := f.calls.Load(); got != 1 {
		t.Fatalf("fetch calls = %d, want 1", got)
	}
}

func TestRefresh_HangingRegistryIsBoundedByTimeout(t *testing.T) {
	rc := NewRegistryCache(time.Minute).WithRetryPolicy(time.Second, time.Second, 150*time.Millisecond)
	f := newCountingFetch("hang")

	start := time.Now()
	parallel(20, func() { _ = rc.Refresh(context.Background(), f.fetch) })
	if el := time.Since(start); el > time.Second {
		t.Fatalf("Refresh blocked %v, want about the fetch timeout", el)
	}
	if got := f.calls.Load(); got != 1 {
		t.Fatalf("fetch calls = %d, want 1", got)
	}
	// 시간 초과도 실패로 기록 → 간격 동안 재조회 없음
	_ = rc.Refresh(context.Background(), f.fetch)
	if got := f.calls.Load(); got != 1 {
		t.Fatalf("fetch calls after timeout = %d, want 1", got)
	}
}

func TestRefresh_CanceledRequestDoesNotAbortFetch(t *testing.T) {
	rc := NewRegistryCache(time.Minute)
	f := newCountingFetch("ok")
	f.gate = make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	close(f.gate)
	if err := rc.Refresh(ctx, f.fetch); err != nil {
		t.Fatalf("Refresh err = %v, want nil (fetch must not inherit request cancel)", err)
	}
}

func TestRefresh_StaleServedWhileRefreshingAndOnFailure(t *testing.T) {
	rc := NewRegistryCache(50*time.Millisecond).WithRetryPolicy(time.Second, time.Second, time.Second)
	f := newCountingFetch("ok")
	if err := rc.Refresh(context.Background(), f.fetch); err != nil {
		t.Fatal(err)
	}
	time.Sleep(70 * time.Millisecond) // TTL 만료

	f.mode.Store("fail")
	f.gate = make(chan struct{})
	start := time.Now()
	parallel(50, func() {
		if err := rc.Refresh(context.Background(), f.fetch); err != nil {
			t.Errorf("Refresh with stale data err = %v, want nil", err)
		}
		if rc.GetBaseURL("mc-infra-manager", "Ping") == "" {
			t.Error("stale BaseURL not served during refresh")
		}
	})
	if el := time.Since(start); el > 500*time.Millisecond {
		t.Fatalf("requests waited %v for background refresh", el)
	}
	close(f.gate)
	waitFor(t, func() bool {
		rc.mu.Lock()
		defer rc.mu.Unlock()
		return rc.refreshing == nil
	})
	if got := f.calls.Load(); got != 2 {
		t.Fatalf("fetch calls = %d, want 2 (initial + one background refresh)", got)
	}
	// 실패 후에도 마지막 정상 결과 유지, 간격 동안 재조회 없음
	for i := 0; i < 50; i++ {
		_ = rc.Refresh(context.Background(), f.fetch)
	}
	if got := f.calls.Load(); got != 2 {
		t.Fatalf("fetch calls during backoff = %d, want 2", got)
	}
	if rc.GetActionSpec("mc-infra-manager", "Ping") == nil || rc.GetAllServices() == nil {
		t.Fatal("last good result should still be served after a failed refresh")
	}
}

func TestRefresh_RecoversAfterRegistryComesBack(t *testing.T) {
	rc := NewRegistryCache(time.Minute).WithRetryPolicy(80*time.Millisecond, 80*time.Millisecond, time.Second)
	f := newCountingFetch("fail")
	_ = rc.Refresh(context.Background(), f.fetch)
	f.mode.Store("ok")
	_ = rc.Refresh(context.Background(), f.fetch) // 아직 간격 안
	if rc.GetAllServices() != nil {
		t.Fatal("should not refetch before retry interval")
	}
	time.Sleep(100 * time.Millisecond)
	if err := rc.Refresh(context.Background(), f.fetch); err != nil {
		t.Fatalf("Refresh after recovery err = %v", err)
	}
	if rc.GetAllServices() == nil {
		t.Fatal("services not stored after recovery")
	}
	if got := f.calls.Load(); got != 2 {
		t.Fatalf("fetch calls = %d, want 2", got)
	}
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if rc.failures != 0 || rc.lastErr != nil {
		t.Fatal("failure state not reset after success")
	}
}

func TestInvalidate_ClearsBackoffAndRefetches(t *testing.T) {
	rc := NewRegistryCache(time.Minute).WithRetryPolicy(time.Minute, time.Minute, time.Second)
	f := newCountingFetch("fail")
	_ = rc.Refresh(context.Background(), f.fetch)
	rc.Invalidate()
	f.mode.Store("ok")
	if err := rc.Refresh(context.Background(), f.fetch); err != nil {
		t.Fatalf("Refresh after Invalidate err = %v", err)
	}
	if got := f.calls.Load(); got != 2 {
		t.Fatalf("fetch calls = %d, want 2", got)
	}
}

func TestStore_ResetsBackoff(t *testing.T) {
	rc := NewRegistryCache(time.Minute).WithRetryPolicy(time.Minute, time.Minute, time.Second)
	f := newCountingFetch("fail")
	_ = rc.Refresh(context.Background(), f.fetch)
	rc.Store(okRegistry()) // proxy가 ListMcmpApisServices 응답을 통과시키며 저장
	if err := rc.Refresh(context.Background(), f.fetch); err != nil {
		t.Fatalf("Refresh after Store err = %v", err)
	}
	if rc.GetAllServices() == nil {
		t.Fatal("stored services missing")
	}
}

// Refresh를 쓰지 않는 경로(self 모드)는 기존처럼 TTL이 지나면 캐시를 쓰지 않는다.
func TestGetters_WithoutRefreshKeepTTLBehaviour(t *testing.T) {
	rc := NewRegistryCache(30 * time.Millisecond)
	rc.Store(okRegistry())
	if rc.GetBaseURL("mc-infra-manager", "Ping") == "" {
		t.Fatal("fresh cache should be served")
	}
	time.Sleep(50 * time.Millisecond)
	for i := 0; i < 10; i++ {
		if rc.GetBaseURL("mc-infra-manager", "Ping") != "" || rc.GetAllServices() != nil || rc.GetActionSpec("mc-infra-manager", "Ping") != nil {
			t.Fatal("expired cache must not be served without Refresh")
		}
	}
	rc.mu.Lock()
	logged := rc.expiryLogged
	rc.mu.Unlock()
	if !logged {
		t.Fatal("expiry should be logged (once)")
	}
}
