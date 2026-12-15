// mc-web-console BFF API server.
//
// @title           mc-web-console API
// @version         1.0.0
// @description     mc-web-console BFF API server (Echo). Auth, disk lookup, admin BFF, and multi-cloud proxy via /api/{subsystemName}/{operationId}.
// @host            localhost:3100
// @BasePath        /
// @schemes         http
//
// @securityDefinitions.apikey BearerAuth
// @in              header
// @name            Authorization
// @description     JWT Bearer token (Authorization header or AccessToken cookie)
package main

import (
	"fmt"
	"log"
	"mc_web_console_api/internal/config"
	"mc_web_console_api/internal/handler"
	"mc_web_console_api/internal/middleware"
	"mc_web_console_api/internal/model"
	"mc_web_console_api/internal/repository"
	"mc_web_console_api/internal/service"
	"mc_web_console_api/pkg/errors"
	"mc_web_console_api/pkg/jwt"
	"os"
	"time"

	"github.com/labstack/echo/v4"
)

func main() {
	// 설정 로드
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}

	// RegistryCache 초기화 (TTL 60초 Passive 캐시)
	cfg.RegistryCache = service.NewRegistryCache(60 * time.Second)
	// 레지스트리 조회 인증 방식 (서비스 계정 env가 있으면 서비스 계정, 없으면 요청 사용자 토큰). self 모드는 출력 없음
	if msg := service.SetupRegistryTokenSource(cfg); msg != "" {
		log.Println(msg)
	}

	// JWT 시크릿 키 설정 (환경 변수에서 로드, 없으면 기본값)
	jwtSecret := os.Getenv("MC_WEB_CONSOLE_JWT_SECRET")
	if jwtSecret == "" {
		jwtSecret = "your-secret-key-change-in-production"
		log.Println("⚠️  MC_WEB_CONSOLE_JWT_SECRET not set, using insecure default key")
	}
	jwt.SetSecretKey(jwtSecret)

	// 데이터베이스 초기화 (MC_WEB_CONSOLE_POSTGRES_HOST 환경변수가 설정된 경우에만 활성화)
	dbEnabled := false
	if os.Getenv("MC_WEB_CONSOLE_POSTGRES_HOST") != "" {
		if err := repository.InitDatabase(cfg); err != nil {
			log.Fatalf("Failed to initialize database: %v", err)
		}
		defer repository.CloseDatabase()

		// 자동 마이그레이션
		if err := repository.AutoMigrate(); err != nil {
			log.Fatalf("Failed to migrate database: %v", err)
		}
		dbEnabled = true
	} else {
		log.Println("⚠️  MC_WEB_CONSOLE_POSTGRES_HOST not configured, running without database (session management disabled)")
	}

	// Echo 인스턴스 생성
	e := echo.New()

	// 커스텀 에러 핸들러 설정
	e.HTTPErrorHandler = errors.CustomErrorHandler

	// 미들웨어 설정
	e.Use(middleware.CustomLoggerConfig())
	e.Use(middleware.CustomRecoveryConfig())
	e.Use(middleware.CustomCORSConfig())
	e.Use(middleware.RequestIDMiddleware)
	e.Use(middleware.PanicHandler)

	// Config를 핸들러에서 사용할 수 있도록 context에 주입
	e.Use(func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			c.Set("config", cfg)
			return next(c)
		}
	})

	// Health check 엔드포인트
	// @Summary     Health check
	// @Description Server readiness probe
	// @Tags        system
	// @Produce     json
	// @Success     200 {object} map[string]interface{}
	// @Router      /readyz [get]
	e.GET("/readyz", func(c echo.Context) error {
		return c.JSON(200, map[string]interface{}{
			"status":      "OK",
			"framework":   "Echo v4",
			"mciam_use":   cfg.MCIAM.Use,
			"environment": cfg.Server.Env,
		})
	})

	// API 그룹
	api := e.Group("/api")

	// 인증 라우트 (미들웨어 제외)
	auth := api.Group("/auth")
	auth.POST("/login", handler.Login)
	auth.POST("/refresh", handler.Refresh)
	auth.POST("/signup", handler.Signup)

	// 보호된 인증 라우트 (인증 필요)
	authProtected := api.Group("/auth")
	authProtected.Use(middleware.AuthMiddleware)
	authProtected.POST("/validate", handler.Validate)
	authProtected.POST("/logout", handler.Logout)
	authProtected.GET("/userinfo", handler.UserInfo)

	// 이하 라우트는 front(ApiCaller)를 거치지 않고 API 포트로 직접 호출될 수 있으므로
	// 요청마다 토큰을 검증한다 (front의 IsTokenExistMiddleware는 쿠키 존재만 확인).
	protect := middleware.ProxyAuthMiddleware

	// 단일 세그먼트 내부 핸들러
	api.POST("/disklookup", handler.DiskLookup, protect)
	api.POST("/getapihosts", handler.GetApiHosts, protect)
	api.POST("/verifytoken", handler.VerifyToken, protect)

	// Async request history (WEB-TECH-017) — must register before subsystem wildcard
	asyncReq := api.Group("/async-requests", protect)
	asyncReq.GET("", handler.ListAsyncRequests)
	asyncReq.DELETE("", handler.ClearFinishedAsyncRequests)
	asyncReq.PATCH("/:requestId", handler.PatchAsyncRequest)
	asyncReq.DELETE("/:requestId", handler.DeleteAsyncRequest)

	if dbEnabled {
		service.StartAsyncRequestPoller(cfg)
	}

	// 관리자 전용 BFF 라우트 (와일드카드보다 먼저 등록되어야 정적 매칭됨)
	// FR-CLOUD-ADMIN-006-08: 외부 raw YAML 도달성 확인 (CORS 우회 + 토큰 노출 방지)
	adminBFF := api.Group("/admin", protect)
	adminBFF.GET("/setup-yaml-check", handler.GetSetupYamlCheck)

	// 서브시스템 프록시 라우트 (Buffalo SubsystemAnyController 호환)
	// POST /api/:subsystemName/:operationId → conf/api.yaml 기반으로 백엔드 서비스에 프록시
	api.Any("/:subsystemName/:operationId", handler.SubsystemAnyController, protect)

	// 테스트 엔드포인트들 (generate-token이 로컬 서명 토큰을 발급하므로 함께 보호)
	test := api.Group("", protect)
	// @Summary     Hello
	// @Tags        test
	// @Produce     json
	// @Success     200 {object} map[string]interface{}
	// @Router      /api/hello [get]
	test.GET("/hello", func(c echo.Context) error {
		requestID := middleware.GetRequestID(c)
		return c.JSON(200, map[string]interface{}{
			"message":    "Hello from Echo API!",
			"version":    "Phase 2 - Authentication System (DB disabled)",
			"request_id": requestID,
		})
	})

	test.GET("/test/response", func(c echo.Context) error {
		resp := model.CommonResponseStatusOK(map[string]interface{}{
			"test":  "data",
			"items": []string{"item1", "item2"},
		})
		return c.JSON(resp.Status.Code, resp)
	})

	// JWT 토큰 생성 테스트
	test.POST("/test/generate-token", func(c echo.Context) error {
		token, err := jwt.GenerateToken("testuser", "Test User", "test@example.com", "user", 3600*1000000000)
		if err != nil {
			return errors.NewInternalServerError("Failed to generate token", err)
		}
		resp := model.CommonResponseStatusOK(map[string]interface{}{
			"token": token,
		})
		return c.JSON(resp.Status.Code, resp)
	})

	test.GET("/test/error", func(c echo.Context) error {
		return errors.NewBadRequest("This is a test error")
	})

	// 서버 시작
	address := cfg.GetServerAddress()
	fmt.Printf("\n")
	fmt.Printf("🚀 Echo server starting on %s\n", address)
	fmt.Printf("📝 Environment: %s\n", cfg.Server.Env)
	fmt.Printf("🔐 MCIAM Use: %v\n", cfg.MCIAM.Use)
	fmt.Printf("✅ API Spec loaded: %d services\n", len(cfg.ApiSpec.Services))
	fmt.Printf("🎯 Authentication System: DB=%v, MCIAM=%v\n", repository.GetDB() != nil, cfg.MCIAM.Use)
	fmt.Printf("🔐 JWT Secret: configured\n")
	fmt.Printf("\n")

	if err := e.Start(address); err != nil {
		log.Fatalf("Failed to start server: %v", err)
	}
}
