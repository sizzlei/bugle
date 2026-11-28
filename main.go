// Package main 은 Harbinger HTTP 서버의 진입점입니다.
//
// 동작 흐름:
//   1) 플래그(-config-file, -port) + 환경변수(HARBINGER_ENV, HARBINGER_CONFIG_PASSPHRASE) 파싱
//   2) 암호화된 로컬 설정 파일(./data/config.enc.json) 로드
//      - 없거나 Setup 미완료면 Setup 모드: 1회용 토큰을 stderr 에 출력하고 /setup 위저드만 노출,
//        완료되면 프로세스 종료(재실행 시 정상 부팅)
//   3) 서비스 계정으로 MySQL 풀 생성 → 마스터 키 초기화(패스프레이즈 보호) → 평문 민감 값 암호화
//   4) Fiber 앱 + html 템플릿 엔진 + MySQL 세션 스토어 + CSRF 미들웨어 조립
//   5) 각 패키지의 Store/Service/Handler 생성 후 패키지별 RegisterRoutes 위임
//   6) 백그라운드 cron 스케줄러 시작 → 매분 발송 대상 공지 처리
//   7) SIGINT/SIGTERM 수신 시 우아한 종료 (스케줄러 → HTTP 서버 순)
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal" // (우아한 종료)
	"strings"
	"syscall" // (우아한 종료)
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/csrf"
	"github.com/gofiber/fiber/v2/middleware/session"
	"github.com/gofiber/template/html/v2"
	_ "github.com/go-sql-driver/mysql" // 드라이버 임포트
	log "github.com/sirupsen/logrus"   // Logrus 사용

	// Harbinger의 내부 패키지 임포트
	"harbinger/internal/auth"
	"harbinger/internal/bootstrap"
	"harbinger/internal/channel"
	"harbinger/internal/config"
	"harbinger/internal/dashboard"
	"harbinger/internal/database"
	"harbinger/internal/middleware" // (미들웨어 임포트)
	"harbinger/internal/notice"
	"harbinger/internal/scheduler" // (스케줄러 임포트)
	"harbinger/internal/sessionstore" // (fiber_sessions 읽기·쓰기 — DDL 없음)
	"harbinger/internal/setup"
	"harbinger/internal/slackbot"
	"harbinger/internal/template"
)

func main() {
	var configFilePath, harbingerPort string
	flag.StringVar(&configFilePath, "config-file", "", "암호화된 설정 파일 경로 (기본: HARBINGER_CONFIG_FILE 또는 ./data/config.enc.json)")
	flag.StringVar(&harbingerPort, "port", "4000", "Service Port")
	flag.Parse()

	// 1) 암호화된 로컬 설정 파일 로드 — 없거나 Setup 미완료면 Setup 모드(설치 위저드)로 기동
	loaded, err := bootstrap.LoadConfiguration(configFilePath)
	if err != nil {
		if errors.Is(err, bootstrap.ErrSetupRequired) {
			runSetupMode(config.ResolvePath(configFilePath), harbingerPort)
			return
		}
		log.Fatalf("부팅 설정 로드 실패: %v", err)
	}

	// 2) 메타DB 연결 (서비스 계정)
	dbo, err := database.CreateConnection(bootstrap.BuildDatabaseInput(loaded))
	if err != nil {
		log.Fatalf("Repository Connection failed. %v", err)
	}
	log.Info("Successfully connected to the database.")

	// 3) 데이터 암호화 마스터 키 (system_settings.encryption_key, 패스프레이즈 보호)
	if err := bootstrap.InitCrypto(dbo, os.Getenv(config.PassphraseEnv)); err != nil {
		log.Fatalf("암호화 초기화 실패: %v", err)
	}
	// 평문으로 남은 bot_token · otp_code(이관 전 데이터 · dev 샘플 SQL)를 암호화해 다시 저장
	if n, err := bootstrap.EncryptLegacyColumns(dbo); err != nil {
		log.Errorf("평문 민감 값 암호화 실패: %v", err)
	} else if n > 0 {
		log.Infof("평문으로 저장돼 있던 민감 값 %d건을 암호화했습니다.", n)
	}

	// 환경 판별 (HARBINGER_ENV=prod|production 일 때 보안 쿠키 활성화)
	env := strings.ToLower(os.Getenv("HARBINGER_ENV"))
	isProd := env == "prod" || env == "production"

	// 5. 의존성 조립 (Dependency Injection)
	// 세션 저장소: 서비스 계정은 DML 만 가지므로 테이블을 만들지 않는 자체 구현을 씁니다.
	sessionStorage := sessionstore.New(dbo.DB, sessionstore.DefaultGCInterval)
	defer sessionStorage.Close()
	sessionStore := session.New(session.Config{
		Storage: sessionStorage,
		Expiration:     30 * time.Minute,
		KeyLookup:      "cookie:harbinger_session", // (구 CookieName 대체 — deprecated 경고 해결)
		CookieSecure:   isProd,                     // 프로덕션에서만 HTTPS 강제
		CookieHTTPOnly: true,
		CookieSameSite: "Lax",
	})
	log.WithField("env", env).WithField("cookie_secure", isProd).
		Info("MySQL 세션 스토어가 설정되었습니다.")

	// --- HSS 조립 ---

	// (Slackbot 스토어는 Auth 서비스보다 먼저 생성되어야 합니다)
	slackbotStore := slackbot.NewStore(dbo)

	// Auth (수정)
	authStore := auth.NewStore(dbo)
	authService := auth.NewService(authStore, slackbotStore) // (slackbotStore 주입)
	authHandler := auth.NewAuthHandler(authService, sessionStore)

	// Template
	templateStore := template.NewStore(dbo)
	templateService := template.NewService(templateStore)
	templateHandler := template.NewTemplateHandler(templateService, sessionStore)

	// Channel
	channelStore := channel.NewStore(dbo)
	channelService := channel.NewService(channelStore)
	channelHandler := channel.NewChannelHandler(channelService, sessionStore)

	// Slackbot
	slackbotService := slackbot.NewService(slackbotStore)
	slackbotHandler := slackbot.NewSlackbotHandler(slackbotService, sessionStore)

	// Notice
	noticeStore := notice.NewStore(dbo)
	noticeService := notice.NewService(noticeStore, channelStore, templateStore, slackbotStore)
	noticeHandler := notice.NewNoticeHandler(noticeService, sessionStore)

	// Dashboard
	dashboardService := dashboard.NewService(noticeStore, templateStore, channelStore)
	dashboardHandler := dashboard.NewDashboardHandler(dashboardService)

	// Scheduler
	scheduler := scheduler.NewScheduler(noticeStore, noticeService)

	// 6. Fiber 앱 생성 및 템플릿 설정
	engine := html.New("./web/views", ".html")
	// engine.Reload(true) // 개발 중 캐시 끄기

	app := fiber.New(fiber.Config{
		Views:        engine,
		ErrorHandler: middleware.ErrorHandler, // 응답은 기본값과 같고 에러 로그를 남김
	})
	log.Info("HTML 템플릿 엔진(web/views)이 'Standard' 모드로 설정되었습니다.")

	// 패닉 복구 — 패닉이 나도 프로세스가 죽지 않게(그 요청만 500). 모든 경로를 감싸도록 가장 먼저 등록.
	app.Use(middleware.Recover())

	// 7. 정적 파일(CSS, JS) 라우팅
	app.Static("/public", "./web/public")

	// 7-1. CSRF 미들웨어
	// - 토큰은 쿠키(harbinger_csrf, HttpOnly=false)로 발급되고
	//   _csrf form 필드 또는 X-Csrf-Token 헤더로 검증됨
	// - layout.html 의 JS가 모든 form submit / htmx 요청에 토큰을 자동 첨부
	// - /health 와 정적 자산은 CSRF 면제
	app.Use(csrf.New(csrf.Config{
		KeyLookup:      "form:_csrf",
		CookieName:     "harbinger_csrf",
		CookieSameSite: "Lax",
		CookieSecure:   isProd,
		CookieHTTPOnly: false, // JS가 읽어 form/htmx 요청에 자동 첨부
		Expiration:     12 * time.Hour,
		ContextKey:     "csrf_token",
		Next: func(c *fiber.Ctx) bool {
			path := c.Path()
			return path == "/health" || strings.HasPrefix(path, "/public/")
		},
	}))

	// 8. 라우트 등록 (각 패키지의 RegisterRoutes 위임)
	log.Info("라우트를 설정합니다...")

	// 루트/헬스 (퍼블릭)
	app.Get("/", func(c *fiber.Ctx) error { return c.Redirect("/auth/login") })
	app.Get("/health", func(c *fiber.Ctx) error {
		return c.Status(fiber.StatusOK).SendString("harbinger is OK.")
	})

	// 인증 불필요 (/auth/*)
	auth.RegisterPublicRoutes(app, authHandler)

	// 인증 필요 (모든 로그인 사용자)
	// authStore.IsUserActive 주입 → 비활성화된 계정의 기존 세션을 주기적으로 파기
	appGroup := app.Group("/", middleware.AuthMiddleware(sessionStore, authStore.IsUserActive))
	auth.RegisterProtectedRoutes(appGroup, authHandler)
	dashboard.RegisterRoutes(appGroup, dashboardHandler)
	channel.RegisterRoutes(appGroup, channelHandler)
	template.RegisterRoutes(appGroup, templateHandler)
	notice.RegisterRoutes(appGroup, noticeHandler)
	slackbot.RegisterRoutes(appGroup, slackbotHandler)

	// 관리자 전용 (/admin/*)
	adminGroup := app.Group("/admin",
		middleware.AuthMiddleware(sessionStore, authStore.IsUserActive),
		middleware.AdminOnlyMiddleware(sessionStore),
	)
	auth.RegisterAdminRoutes(adminGroup, authHandler)

	// 9. 서버 시작 (우아한 종료 로직)

	// (스케줄러 시작)
	scheduler.Start()

	// (Fiber 앱 시작)
	go func() {
		serverPort := harbingerPort
		if serverPort == "" {
			serverPort = "4000"
		}
		log.Infof("Harbinger 서버(HTTP)가 [::]:%s 포트에서 시작됩니다.", serverPort)
		if err := app.Listen(fmt.Sprintf(":%s", serverPort)); err != nil {
			log.Panicf("HTTP 서버 Listen 실패: %v", err)
		}
	}()

	// (종료 신호 대기)
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	<-quit

	log.Println("[INFO] Harbinger 서버 종료 신호 수신...")

	scheduler.Stop()

	if err := app.Shutdown(); err != nil {
		log.Errorf("HTTP 서버 Shutdown 실패: %v", err)
	}

	log.Println("[INFO] Harbinger 서버가 정상적으로 종료되었습니다.")
}

// runSetupMode 는 설정 파일이 없거나 Setup 이 미완료일 때의 부팅 흐름입니다.
//
// 메타DB 접속 정보를 모르는 상태이므로 인증 · 세션 · 도메인 라우트는 등록하지 않고
// Setup 위저드(/setup)와 헬스체크(/health)만 노출합니다. finalize 가 성공하면
// graceful shutdown 후 종료합니다 — 재시작은 외부 supervisor 또는 운영자가 합니다.
func runSetupMode(configFilePath, servicePort string) {
	setupToken, err := setup.GenerateToken()
	if err != nil {
		log.Fatalf("Setup 토큰 생성 실패: %v", err)
	}

	app := fiber.New(fiber.Config{
		AppName:      "Harbinger (Setup Mode)",
		IdleTimeout:  5 * time.Second,
		ErrorHandler: middleware.ErrorHandler,
	})
	app.Use(middleware.Recover())

	setupHandler := setup.NewHandler(configFilePath, setupToken, "./web/views")
	setupHandler.Register(app, "./web/public")

	go func() {
		log.Infof("[Setup] Harbinger Setup 모드가 [::]:%s 포트에서 시작됩니다. (설정 파일: %s)", servicePort, configFilePath)
		if err := app.Listen(fmt.Sprintf(":%s", servicePort)); err != nil {
			log.Panicf("Setup HTTP Listen 실패: %v", err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	select {
	case <-setupHandler.FinalizedChannel():
		log.Info("[Setup] Setup 이 완료되었습니다. 프로세스를 종료합니다 — HARBINGER_CONFIG_PASSPHRASE 를 설정한 채로 다시 실행하세요.")
	case <-quit:
		log.Info("[Setup] Setup 모드에서 종료 신호 수신.")
	}

	// 완료 응답이 브라우저에 도착할 시간을 잠시 둡니다.
	time.Sleep(500 * time.Millisecond)
	if err := app.ShutdownWithTimeout(3 * time.Second); err != nil {
		log.Errorf("[Setup] Shutdown 실패: %v", err)
	}
}
