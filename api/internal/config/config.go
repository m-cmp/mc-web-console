package config

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/spf13/viper"
)

// Config 전체 애플리케이션 설정
type Config struct {
	Server        ServerConfig
	Database      DatabaseConfig
	MCIAM         MCIAMConfig
	ApiSpec       *ApiSpec
	RegistryCache RegistryCacheInterface
	// RegistryTokenSource 레지스트리(ListMcmpApisServices) 조회용 서비스 계정 토큰. nil 이면 요청 사용자 토큰으로 조회(하위 호환).
	RegistryTokenSource ServiceTokenSource
	SetupYaml           SetupYamlConfig
	IframeTargetIsHost  bool // IFRAME_TARGET_IS_HOST 환경변수
	Menus               []Menu
}

// SetupYamlConfig FR-CLOUD-ADMIN-006-08용 raw yaml 도달성 확인 설정
type SetupYamlConfig struct {
	// MC_WEB_CONSOLE_MENUYAML mc-web-console 메뉴 정의 yaml의 raw URL
	McWebconsoleMenuYaml string
	// MC_ADMIN_CLI_APIYAML mc-admin-cli api 카탈로그 yaml의 raw URL
	McAdmincliApiYaml string
}

// RegistryCacheInterface proxy.go가 의존하는 캐시 인터페이스 (순환 import 방지).
// BaseURL + ActionSpec(path/method) 모두 캐시 우선, 없으면 api.yaml fallback.
type RegistryCacheInterface interface {
	// GetBaseURL 캐시의 Services에서 BaseURL 반환. "" 이면 api.yaml BaseURL 사용.
	GetBaseURL(subsystem, operationId string) string
	// GetActionSpec 캐시의 ServiceActions에서 ActionSpec 반환. nil 이면 api.yaml ActionSpec 사용.
	GetActionSpec(subsystem, operationId string) *ActionSpec
	// GetAllServices 캐시의 전체 서비스 목록 반환. 캐시 없음이면 nil 반환.
	GetAllServices() map[string]Service
	// Refresh 캐시가 비었거나 만료됐으면 fetch로 다시 조회한다(동시 요청은 한 번으로 묶고, 실패하면 재시도 간격을 둔다).
	Refresh(ctx context.Context, fetch func(ctx context.Context) (interface{}, error)) error
	Store(responseData interface{})
	Invalidate()
}

// ServiceTokenSource IAM 서비스 계정 access token 공급자 (WEB-BUG-154).
type ServiceTokenSource interface {
	// Token 유효한 토큰을 반환한다. 없거나 만료가 가까우면 로그인해 새로 받는다.
	Token(ctx context.Context) (string, error)
	// Invalidate token 이 지금 캐시된 토큰이면 버린다(401 수신 시). 다음 Token 은 다시 로그인한다.
	Invalidate(token string)
}

// ServerConfig 서버 설정
type ServerConfig struct {
	Port    string
	Address string
	Env     string
}

// DatabaseConfig 데이터베이스 설정
type DatabaseConfig struct {
	Host     string
	Port     string
	User     string
	Password string
	DBName   string
	SSLMode  string
}

// MCIAMConfig MC-IAM 설정
type MCIAMConfig struct {
	Use            bool
	TicketUse      bool
	UseRegistryURL bool
	// ServiceID/ServicePassword 레지스트리 조회용 IAM 서비스 계정(platformAdmin).
	// MC_WEB_CONSOLE_IAM_SERVICE_ID / MC_WEB_CONSOLE_IAM_SERVICE_PASSWORD. 둘 다 있어야 쓴다.
	ServiceID       string
	ServicePassword string
}

// Load 설정 로드
func Load() (*Config, error) {
	// 환경 변수 우선
	viper.AutomaticEnv()

	cfg := &Config{
		Server: ServerConfig{
			Port:    getEnv("MC_WEB_CONSOLE_API_PORT", "3001"),
			Address: getEnv("MC_WEB_CONSOLE_API_ADDR", ""),
			Env:     getEnv("MC_WEB_CONSOLE_GO_ENV", "development"),
		},
		Database: DatabaseConfig{
			Host:     getEnv("MC_WEB_CONSOLE_POSTGRES_HOST", "localhost"),
			Port:     getEnv("MC_WEB_CONSOLE_POSTGRES_PORT", "5432"),
			User:     getEnv("MC_WEB_CONSOLE_POSTGRES_USER", "postgres"),
			Password: getEnv("MC_WEB_CONSOLE_POSTGRES_PASSWORD", ""),
			DBName:   getEnv("MC_WEB_CONSOLE_POSTGRES_DB", "mc_web_console"),
			SSLMode:  getEnv("MC_WEB_CONSOLE_POSTGRES_SSLMODE", "disable"),
		},
		MCIAM: MCIAMConfig{
			Use:             getEnv("MC_WEB_CONSOLE_USE_IAM", "false") == "true",
			TicketUse:       getEnv("MC_WEB_CONSOLE_USE_TICKET_VALID", "false") == "true",
			UseRegistryURL:  getEnv("MC_WEB_CONSOLE_USE_REGISTRY_URL", "true") == "true",
			ServiceID:       getEnv("MC_WEB_CONSOLE_IAM_SERVICE_ID", ""),
			ServicePassword: getEnv("MC_WEB_CONSOLE_IAM_SERVICE_PASSWORD", ""),
		},
		SetupYaml: SetupYamlConfig{
			McWebconsoleMenuYaml: getEnv("MC_WEB_CONSOLE_MENUYAML", ""),
			McAdmincliApiYaml:    getEnv("MC_ADMIN_CLI_APIYAML", ""),
		},
		IframeTargetIsHost: getEnv("MC_WEB_CONSOLE_IFRAME_TARGET_IS_HOST", "false") == "true",
	}

	// API 스펙 로드
	apiSpec, err := LoadApiSpec("../conf/api.yaml")
	if err != nil {
		return nil, fmt.Errorf("failed to load API spec: %w", err)
	}
	cfg.ApiSpec = apiSpec

	// self 모드(USE_IAM=false)에서 GetAllAvailableMenus를 mc-iam-manager로 프록시하지 않고
	// 로컬 정본 메뉴 yaml로 응답하기 위한 로드. USE_IAM=true 배포에서는 이 파일이 없어도
	// 서버 기동을 막지 않는다.
	if !cfg.MCIAM.Use {
		menuSpec, err := LoadMenuSpec("../conf/webconsole_menu_resources.yaml")
		if err != nil {
			log.Printf("failed to load local menu spec (../conf/webconsole_menu_resources.yaml): %v", err)
		} else {
			cfg.Menus = menuSpec.Menus
		}
	}

	return cfg, nil
}

// getEnv 환경 변수 또는 기본값 반환
func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

// GetServerAddress 서버 주소 반환
func (c *Config) GetServerAddress() string {
	if c.Server.Address != "" {
		return c.Server.Address + ":" + c.Server.Port
	}
	return ":" + c.Server.Port
}

// GetDatabaseDSN 데이터베이스 DSN 반환
func (c *Config) GetDatabaseDSN() string {
	return fmt.Sprintf(
		"host=%s port=%s user=%s password=%s dbname=%s sslmode=%s",
		c.Database.Host,
		c.Database.Port,
		c.Database.User,
		c.Database.Password,
		c.Database.DBName,
		c.Database.SSLMode,
	)
}
