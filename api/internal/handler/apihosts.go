package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	// "regexp"
	"strings"
	"time"

	"mc_web_console_api/internal/config"
	"mc_web_console_api/internal/model"
	registry "mc_web_console_api/internal/service"

	"github.com/labstack/echo/v4"
)

// ServiceNoAuth credential(username/password)을 제외한 서비스 호스트 정보 (Buffalo ServiceNoAuth 호환).
// AuthType은 호출 측이 프레임워크별 인증 방식(basic/bearer)을 선택하는 데 필요해 노출한다.
type ServiceNoAuth struct {
	BaseURL  string `json:"BaseURL"`
	AuthType string `json:"AuthType,omitempty"`
}

// GetApiHosts POST /api/getapihosts
// @Summary     Get API hosts
// @Description Return backend service BaseURL map from api.yaml and registry cache
// @Tags        bff
// @Security    BearerAuth
// @Produce     json
// @Success     200 {object} model.CommonResponse
// @Failure     503 {object} model.CommonResponse "Token verification unavailable (mc-iam-manager signing keys could not be fetched)"
// @Router      /api/getapihosts [post]
func GetApiHosts(c echo.Context) error {
	cfg, _ := c.Get("config").(*config.Config)
	if cfg == nil {
		return c.JSON(http.StatusOK, map[string]interface{}{"error": "config not available"})
	}

	apiHosts := make(map[string]ServiceNoAuth)

	// api.yaml을 기본값으로 사용 (레지스트리 미등록 서비스도 포함)
	for k, v := range cfg.ApiSpec.Services {
		apiHosts[k] = ServiceNoAuth{BaseURL: v.BaseURL, AuthType: v.Auth.Type}
	}

	if cfg.MCIAM.Use && cfg.RegistryCache != nil {
		// 캐시가 비었거나 만료면 ListMcmpApisServices 조회 (실패는 캐시가 기록·재시도 간격 관리)
		_ = ensureRegistryCache(cfg, c)
		cached := cfg.RegistryCache.GetAllServices()
		// 레지스트리 값으로 override (BaseURL이 있는 경우만)
		for k, v := range cached {
			if v.BaseURL != "" {
				authType := v.Auth.Type
				if authType == "" {
					authType = apiHosts[k].AuthType
				}
				apiHosts[k] = ServiceNoAuth{BaseURL: v.BaseURL, AuthType: authType}
			}
		}
	}

	commonResponse := model.CommonResponseStatusOK(apiHosts)

	// IFRAME_TARGET_IS_HOST=true 시 :port/path 형식으로 변환하는 로직.
	// HTTPS(HSTS) 환경에서 브라우저 protocol이 강제되어 http 서비스 접근 불가 문제로 비활성화.
	// DB에 외부 접근 가능한 full URL을 그대로 저장하고 전달하는 방식으로 변경.
	// if cfg.IframeTargetIsHost {
	// 	re := regexp.MustCompile(`:(\d+.*)`)
	// 	for fw, host := range apiHosts {
	// 		if portURLStr := re.FindString(host.BaseURL); portURLStr != "" {
	// 			host.BaseURL = portURLStr
	// 			apiHosts[fw] = host
	// 		}
	// 	}
	// 	commonResponse = model.CommonResponseStatusOK(apiHosts)
	// }

	return c.JSON(commonResponse.Status.Code, commonResponse)
}

// registryCallTimeout 레지스트리 조회·토큰 갱신 HTTP 호출 한 번의 제한 시간.
// 조회 전체(401 → 토큰 갱신 → 재시도)는 RegistryCache의 fetch 제한 시간(10초) 안에서 끝난다.
const registryCallTimeout = 5 * time.Second

var registryHTTPClient = &http.Client{Timeout: registryCallTimeout}

// usesRegistryCache 이 요청이 레지스트리 캐시(BaseURL/ActionSpec)를 쓰는지.
// 레지스트리 관리 API(ListMcmpApisServices·UpdateFrameworkService)는 항상 api.yaml 고정 주소를 쓰므로 미리 조회할 필요가 없다.
func usesRegistryCache(subsystem, operationId string) bool {
	return !registry.IsRegistryManagementAPI(subsystem, operationId)
}

// ensureRegistryCache IAM 모드에서 레지스트리 캐시가 비었거나 만료됐으면 ListMcmpApisServices로 갱신한다.
// 서비스 계정(cfg.RegistryTokenSource)이 있으면 그 토큰으로, 없으면 요청 사용자 토큰으로 조회한다(하위 호환).
// 요청당 한 번만 부른다. 조회 횟수 제어(동시 요청 묶음·실패 재시도 간격·제한 시간)는 RegistryCache.Refresh가 맡는다.
func ensureRegistryCache(cfg *config.Config, c echo.Context) error {
	if cfg == nil || !cfg.MCIAM.Use || cfg.RegistryCache == nil {
		return nil
	}
	service, actionSpec, err := cfg.ApiSpec.GetAction("mc-iam-manager", "ListMcmpApisServices")
	if err != nil {
		return fmt.Errorf("ListMcmpApisServices not found in api.yaml: %w", err)
	}

	targetURL := service.BaseURL + actionSpec.ResourcePath
	method := strings.ToUpper(actionSpec.Method)

	// WEB-BUG-154: 서비스 계정이 설정돼 있으면 사용자 토큰·RefreshToken 쿠키를 쓰지 않는다
	if ts := cfg.RegistryTokenSource; ts != nil {
		return cfg.RegistryCache.Refresh(c.Request().Context(), func(ctx context.Context) (interface{}, error) {
			body, err := doListMcmpApisServicesWithServiceAccount(ctx, targetURL, method, ts)
			if err != nil {
				return nil, err
			}
			return parseRegistryResponse(body)
		})
	}

	// 조회는 요청이 끝난 뒤(백그라운드 갱신) 실행될 수 있으므로 요청 값은 지금 복사해 둔다
	authHeader := buildAuthHeader(c, service)
	refreshToken := ""
	if cookie, cerr := c.Cookie("RefreshToken"); cerr == nil {
		refreshToken = cookie.Value
	}
	var refreshURL string
	if rs, ra, rerr := cfg.ApiSpec.GetAction("mc-iam-manager", "loginrefresh"); rerr == nil {
		refreshURL = rs.BaseURL + ra.ResourcePath
	}

	return cfg.RegistryCache.Refresh(c.Request().Context(), func(ctx context.Context) (interface{}, error) {
		body, err := doListMcmpApisServices(ctx, targetURL, method, authHeader, refreshURL, refreshToken)
		if err != nil {
			return nil, err
		}
		return parseRegistryResponse(body)
	})
}

func parseRegistryResponse(body []byte) (interface{}, error) {
	var responseData interface{}
	if err := json.Unmarshal(body, &responseData); err != nil {
		return nil, fmt.Errorf("ListMcmpApisServices response parse failed: %w", err)
	}
	return responseData, nil
}

// doListMcmpApisServicesWithServiceAccount 서비스 계정 토큰으로 ListMcmpApisServices 호출 (WEB-BUG-154).
// 401 이면 그 토큰을 버리고 한 번 다시 로그인해 재시도한다. 로그인 실패도 오류로 돌려 RegistryCache 재시도 간격을 따른다.
func doListMcmpApisServicesWithServiceAccount(ctx context.Context, targetURL, method string, ts config.ServiceTokenSource) ([]byte, error) {
	for attempt := 0; ; attempt++ {
		token, err := ts.Token(ctx)
		if err != nil {
			return nil, fmt.Errorf("ListMcmpApisServices: %w", err)
		}
		resp, err := callHTTP(ctx, method, targetURL, "Bearer "+token)
		if err != nil {
			return nil, fmt.Errorf("ListMcmpApisServices call failed: %w", err)
		}
		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 {
			resp.Body.Close()
			ts.Invalidate(token)
			log.Printf("[RegistryCache] service account token rejected (401), logging in again")
			continue
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("ListMcmpApisServices (service account) returned %d", resp.StatusCode)
		}
		return io.ReadAll(resp.Body)
	}
}

// doListMcmpApisServices ListMcmpApisServices HTTP 호출.
// 401 수신 시 RefreshToken 쿠키로 액세스 토큰 갱신 후 1회 재시도한다.
func doListMcmpApisServices(ctx context.Context, targetURL, method, authHeader, refreshURL, refreshToken string) ([]byte, error) {
	resp, err := callHTTP(ctx, method, targetURL, authHeader)
	if err != nil {
		return nil, fmt.Errorf("ListMcmpApisServices call failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		newToken, refreshErr := refreshUserAccessToken(ctx, refreshURL, refreshToken)
		if refreshErr != nil {
			return nil, fmt.Errorf("ListMcmpApisServices 401, token refresh failed: %w", refreshErr)
		}
		log.Printf("[RegistryCache] token refreshed, retrying ListMcmpApisServices")
		resp2, err2 := callHTTP(ctx, method, targetURL, "Bearer "+newToken)
		if err2 != nil {
			return nil, fmt.Errorf("ListMcmpApisServices retry failed: %w", err2)
		}
		defer resp2.Body.Close()
		if resp2.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("ListMcmpApisServices retry returned %d", resp2.StatusCode)
		}
		return io.ReadAll(resp2.Body)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ListMcmpApisServices returned %d", resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

// callHTTP method/url/authHeader로 단순 HTTP 요청을 실행한다. ctx 취소와 registryCallTimeout을 따른다.
func callHTTP(ctx context.Context, method, url, authHeader string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	return registryHTTPClient.Do(req)
}

// refreshUserAccessToken RefreshToken 쿠키 값으로 mc-iam-manager(loginrefresh)에서 새 access_token 발급.
// 새 토큰은 레지스트리 재시도에만 쓰고 브라우저에 돌려주지 않는다(WEB-BUG-152 ⑤, 동작 유지).
func refreshUserAccessToken(ctx context.Context, refreshURL, refreshToken string) (string, error) {
	if refreshToken == "" {
		return "", fmt.Errorf("RefreshToken cookie not found")
	}
	if refreshURL == "" {
		return "", fmt.Errorf("loginrefresh not found in api.yaml")
	}

	body, _ := json.Marshal(map[string]string{"refresh_token": refreshToken})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, refreshURL, bytes.NewBuffer(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := registryHTTPClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("loginrefresh call failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("loginrefresh returned %d", resp.StatusCode)
	}

	respBody, _ := io.ReadAll(resp.Body)
	var data map[string]interface{}
	if err := json.Unmarshal(respBody, &data); err != nil {
		return "", fmt.Errorf("loginrefresh response parse failed: %w", err)
	}

	accessToken, ok := data["access_token"].(string)
	if !ok || accessToken == "" {
		return "", fmt.Errorf("access_token not found in loginrefresh response")
	}
	return accessToken, nil
}
