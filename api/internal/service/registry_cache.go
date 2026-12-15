package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"mc_web_console_api/internal/config"
)

// RegistryCache mc-iam-manager 서비스 레지스트리 캐시.
//
// 캐시 적재: Refresh(IAM 모드 요청 경로) 또는 proxy.go가 ListMcmpApisServices 응답 통과 시 저장 (TTL 60s)
// 캐시 무효화: proxy.go가 UpdateFrameworkService 성공 시 무효화
//
// 플로우:
//  1. Bootstrap (캐시 비어있음): 첫 요청이 레지스트리를 조회하고, 동시에 들어온 요청은 그 결과를 기다린다
//  2. ListMcmpApisServices 응답 수신: BaseURL + ServiceActions 캐시에 저장
//  3. 이후 모든 프록시: 캐시 BaseURL + 캐시 ActionSpec 우선, 없으면 api.yaml fallback
//  4. TTL 만료: 한 요청만 뒤에서 다시 조회하고, 그동안 요청은 마지막 정상 결과로 처리한다
//  5. 조회 실패(IAM 장애·비200·빈 목록·시간 초과): 실패를 기억하고 재시도 간격(5s→10s→…→60s) 동안 다시 조회하지 않는다.
//     마지막 정상 결과가 있으면 계속 쓰고, 없으면 api.yaml로 처리한다
//  6. mc-iam-manager URL 변경 후: cache invalidate → 다음 요청에서 바로 재조회
//
// 예외: ListMcmpApisServices, UpdateFrameworkService 는 항상 mc-iam-manager 고정 주소 사용
// (api.yaml의 mc-iam-manager BaseURL = mc-iam-manager 고정/bootstrap 주소)
type RegistryCache struct {
	mu       sync.Mutex
	services map[string]config.Service               // serviceName → Service(BaseURL, Auth)
	actions  map[string]map[string]config.ActionSpec // serviceName → operationId → ActionSpec
	storedAt time.Time
	ttl      time.Duration

	// serveStale Refresh가 한 번이라도 불렸으면(IAM 모드) TTL이 지나도 다음 정상 결과가 올 때까지 마지막 결과를 쓴다.
	// Refresh를 쓰지 않는 경로(self 모드)는 기존처럼 TTL이 지나면 api.yaml로 돌아간다.
	serveStale   bool
	expiryLogged bool

	refreshing   chan struct{} // 조회 중이면 non-nil, 끝나면 close
	failures     int           // 연속 실패 횟수
	lastErr      error
	nextRetryAt  time.Time
	retryBase    time.Duration
	retryMax     time.Duration
	fetchTimeout time.Duration
}

// RegistryFetchFunc 레지스트리(ListMcmpApisServices) 원본 응답을 가져오는 함수
type RegistryFetchFunc = func(ctx context.Context) (interface{}, error)

const (
	defaultRegistryRetryBase    = 5 * time.Second
	defaultRegistryRetryMax     = 60 * time.Second
	defaultRegistryFetchTimeout = 10 * time.Second
)

// ErrRegistryEmpty 레지스트리 응답에 서비스가 하나도 없음 (실패로 취급)
var ErrRegistryEmpty = errors.New("registry returned no services")

// NewRegistryCache RegistryCache 생성 (ttl: 캐시 유효 시간)
func NewRegistryCache(ttl time.Duration) *RegistryCache {
	return &RegistryCache{
		ttl:          ttl,
		retryBase:    defaultRegistryRetryBase,
		retryMax:     defaultRegistryRetryMax,
		fetchTimeout: defaultRegistryFetchTimeout,
	}
}

// WithRetryPolicy 실패 재시도 간격(base부터 두 배씩, 최대 max)과 조회 전체 제한 시간을 바꾼다. 테스트용.
func (rc *RegistryCache) WithRetryPolicy(base, max, fetchTimeout time.Duration) *RegistryCache {
	rc.mu.Lock()
	rc.retryBase, rc.retryMax, rc.fetchTimeout = base, max, fetchTimeout
	rc.mu.Unlock()
	return rc
}

// Store ListMcmpApisServices 응답(McmpApiDefinitions)에서 Services + ServiceActions 저장.
// 서비스가 없는 응답은 저장하지 않는다.
func (rc *RegistryCache) Store(responseData interface{}) {
	services, actions := extractDefinitions(responseData)
	if len(services) == 0 {
		return
	}
	rc.mu.Lock()
	rc.storeLocked(services, actions)
	rc.mu.Unlock()
	log.Printf("[RegistryCache] stored %d services (actions: %d)", len(services), len(actions))
}

func (rc *RegistryCache) storeLocked(services map[string]config.Service, actions map[string]map[string]config.ActionSpec) {
	rc.services = services
	rc.actions = actions
	rc.storedAt = time.Now()
	rc.expiryLogged = false
	rc.failures = 0
	rc.lastErr = nil
	rc.nextRetryAt = time.Time{}
}

// Refresh 캐시가 비었거나 TTL이 지났으면 fetch로 레지스트리를 다시 조회한다. 요청마다 불러도 된다.
//   - 캐시가 유효하면 조회하지 않는다
//   - 동시에 여러 요청이 와도 조회는 한 번만 한다(single-flight)
//   - 마지막 정상 결과가 있으면 조회를 뒤에서 하고 바로 반환한다(요청은 마지막 결과로 처리)
//   - 마지막 정상 결과가 없으면 조회가 끝날 때까지 기다린다(최대 fetchTimeout 또는 ctx 취소까지)
//   - 실패하면 재시도 간격이 지날 때까지 조회하지 않고 직전 오류를 반환한다
//
// fetch는 요청이 끝난 뒤 실행될 수 있으므로 echo.Context 같은 요청 객체를 직접 쓰면 안 된다.
func (rc *RegistryCache) Refresh(ctx context.Context, fetch RegistryFetchFunc) error {
	rc.mu.Lock()
	rc.serveStale = true
	hasData := rc.services != nil
	if hasData && time.Since(rc.storedAt) <= rc.ttl {
		rc.mu.Unlock()
		return nil
	}
	if wait := rc.refreshing; wait != nil {
		rc.mu.Unlock()
		if hasData {
			return nil
		}
		select {
		case <-wait:
		case <-ctx.Done():
			return ctx.Err()
		}
		rc.mu.Lock()
		defer rc.mu.Unlock()
		if rc.services == nil {
			return rc.lastErr
		}
		return nil
	}
	if time.Now().Before(rc.nextRetryAt) {
		err := rc.lastErr
		rc.mu.Unlock()
		return err
	}
	if hasData && !rc.expiryLogged {
		rc.expiryLogged = true
		log.Printf("[RegistryCache] TTL expired, refreshing (serving last result meanwhile)")
	}
	done := make(chan struct{})
	rc.refreshing = done
	timeout := rc.fetchTimeout
	rc.mu.Unlock()

	// 요청이 끊겨도 조회가 실패로 기록되지 않도록 취소는 끊고 제한 시간만 둔다
	fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	if hasData {
		go func() {
			defer cancel()
			_ = rc.runFetch(fetchCtx, fetch, done)
		}()
		return nil
	}
	defer cancel()
	return rc.runFetch(fetchCtx, fetch, done)
}

func (rc *RegistryCache) runFetch(ctx context.Context, fetch RegistryFetchFunc, done chan struct{}) (err error) {
	var services map[string]config.Service
	var actions map[string]map[string]config.ActionSpec

	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("registry fetch panic: %v", r)
		}
		rc.mu.Lock()
		if err == nil {
			rc.storeLocked(services, actions)
		} else {
			rc.recordFailureLocked(err)
		}
		rc.refreshing = nil
		close(done)
		rc.mu.Unlock()
		if err == nil {
			log.Printf("[RegistryCache] stored %d services (actions: %d)", len(services), len(actions))
		}
	}()

	data, err := fetch(ctx)
	if err != nil {
		return err
	}
	services, actions = extractDefinitions(data)
	if len(services) == 0 {
		return ErrRegistryEmpty
	}
	return nil
}

func (rc *RegistryCache) recordFailureLocked(err error) {
	rc.failures++
	backoff := rc.retryBase
	for i := 1; i < rc.failures && backoff < rc.retryMax; i++ {
		backoff *= 2
	}
	if backoff > rc.retryMax {
		backoff = rc.retryMax
	}
	rc.lastErr = err
	rc.nextRetryAt = time.Now().Add(backoff)
	using := "api.yaml"
	if rc.services != nil {
		using = "last result"
	}
	log.Printf("[RegistryCache] refresh failed (%d in a row), next retry in %v, using %s: %v", rc.failures, backoff, using, err)
}

// snapshot 쓸 수 있는 캐시 내용을 반환한다. 없거나(Refresh 미사용 시) 만료면 nil.
func (rc *RegistryCache) snapshot() (map[string]config.Service, map[string]map[string]config.ActionSpec) {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if rc.services == nil {
		return nil, nil
	}
	if time.Since(rc.storedAt) > rc.ttl && !rc.serveStale {
		if !rc.expiryLogged {
			rc.expiryLogged = true
			log.Printf("[RegistryCache] TTL expired, using api.yaml")
		}
		return nil, nil
	}
	return rc.services, rc.actions
}

// GetAllServices 캐시가 있으면 전체 서비스 목록 반환. 캐시 없음이면 nil 반환.
// IAM 모드(Refresh 사용)에서는 TTL이 지나도 새 결과가 올 때까지 마지막 결과를 반환한다.
func (rc *RegistryCache) GetAllServices() map[string]config.Service {
	services, _ := rc.snapshot()
	if services == nil {
		return nil
	}
	result := make(map[string]config.Service, len(services))
	for k, v := range services {
		result[k] = v
	}
	return result
}

// Invalidate 캐시 무효화. UpdateFrameworkService 성공 시 호출. 다음 Refresh는 재시도 간격 없이 바로 조회한다.
func (rc *RegistryCache) Invalidate() {
	rc.mu.Lock()
	rc.services = nil
	rc.actions = nil
	rc.failures = 0
	rc.lastErr = nil
	rc.nextRetryAt = time.Time{}
	rc.mu.Unlock()
	log.Printf("[RegistryCache] invalidated")
}

// GetBaseURL 캐시가 있으면 subsystem의 BaseURL 반환.
// 캐시 없음/미등록이면 "" 반환 → proxy.go가 api.yaml BaseURL 사용.
//
// 예외: mc-iam-manager의 ListMcmpApisServices, UpdateFrameworkService는 "" 반환
// → mc-iam-manager 고정 주소(api.yaml)로 호출하여 캐시 부트스트랩/순환 방지
func (rc *RegistryCache) GetBaseURL(subsystem, operationId string) string {
	if IsRegistryManagementAPI(subsystem, operationId) {
		return ""
	}

	services, _ := rc.snapshot()
	if services == nil {
		return ""
	}

	subsystemLower := strings.ToLower(subsystem)
	for name, svc := range services {
		if strings.ToLower(name) == subsystemLower {
			return svc.BaseURL
		}
	}
	return ""
}

// GetActionSpec 캐시가 있으면 subsystem/operationId의 ActionSpec 반환.
// 캐시 없음/미등록이면 nil 반환 → proxy.go가 api.yaml ActionSpec 사용.
func (rc *RegistryCache) GetActionSpec(subsystem, operationId string) *config.ActionSpec {
	if IsRegistryManagementAPI(subsystem, operationId) {
		return nil
	}

	_, actions := rc.snapshot()
	if actions == nil {
		return nil
	}

	subsystemLower := strings.ToLower(subsystem)
	operationIdLower := strings.ToLower(operationId)
	for svcName, svcActions := range actions {
		if strings.ToLower(svcName) == subsystemLower {
			for opId, spec := range svcActions {
				if strings.ToLower(opId) == operationIdLower {
					s := spec
					return &s
				}
			}
			return nil // 서비스는 있지만 해당 operationId 없음
		}
	}
	return nil
}

// IsRegistryManagementAPI mc-iam-manager의 레지스트리 관리 API 여부 반환.
// 이 API들은 항상 mc-iam-manager 고정 주소로 호출해야 하고, 캐시를 쓰지 않으므로 호출 전에 레지스트리를 조회할 필요도 없다.
func IsRegistryManagementAPI(subsystem, operationId string) bool {
	if !strings.EqualFold(subsystem, "mc-iam-manager") {
		return false
	}
	opLower := strings.ToLower(operationId)
	return opLower == "listmcmpapisservices" || opLower == "updateframeworkservice"
}

// extractDefinitions responseData에서 Services 와 ServiceActions 추출.
func extractDefinitions(responseData interface{}) (map[string]config.Service, map[string]map[string]config.ActionSpec) {
	b, err := json.Marshal(responseData)
	if err != nil {
		log.Printf("[RegistryCache] marshal error: %v", err)
		return nil, nil
	}

	var raw struct {
		Services map[string]struct {
			Version string `json:"Version"`
			BaseURL string `json:"BaseURL"`
			Auth    struct {
				Type     string `json:"Type"`
				Username string `json:"Username"`
				Password string `json:"Password"`
			} `json:"Auth"`
		} `json:"Services"`
		ServiceActions map[string]map[string]struct {
			Method       string `json:"Method"`
			ResourcePath string `json:"ResourcePath"`
			Description  string `json:"Description"`
		} `json:"ServiceActions"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		log.Printf("[RegistryCache] unmarshal error: %v", err)
		return nil, nil
	}

	if len(raw.Services) == 0 {
		return nil, nil
	}

	services := make(map[string]config.Service, len(raw.Services))
	for name, svc := range raw.Services {
		services[name] = config.Service{
			Version: svc.Version,
			BaseURL: svc.BaseURL,
			Auth: config.AuthConfig{
				Type:     svc.Auth.Type,
				Username: svc.Auth.Username,
				Password: svc.Auth.Password,
			},
		}
	}

	actions := make(map[string]map[string]config.ActionSpec, len(raw.ServiceActions))
	for svcName, svcActions := range raw.ServiceActions {
		actions[svcName] = make(map[string]config.ActionSpec, len(svcActions))
		for opId, action := range svcActions {
			actions[svcName][opId] = config.ActionSpec{
				Method:       action.Method,
				ResourcePath: action.ResourcePath,
				Description:  action.Description,
			}
		}
	}

	return services, actions
}
