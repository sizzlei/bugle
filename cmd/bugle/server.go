// Command bugle 는 Bugle HTTP 서버의 진입점입니다.
//
// 템플릿(./web/views) · 정적 자원(./web/public) · 설정 파일(./data)을 작업 디렉터리 기준으로 읽으므로
// 레포 루트에서 실행합니다: go run ./cmd/bugle -port 4000
//
// 받는 값(공통 지침 「설정값을 받는 위치」):
//   - 환경변수: BUGLE_CONFIG_PASSPHRASE 하나(설정 파일 · 마스터 키 보호). 첫 설치 때는 설치 위저드 폼으로 받습니다.
//   - 실행 플래그: -port, -config-file
//   - 그 밖의 운영 설정: 설치 위저드 초기값 → 관리자 [설정] 화면(system_settings)
//
// 동작 흐름:
//  1. 암호화된 로컬 설정 파일(./data/config.enc.json) 로드
//     - 없거나 Setup 미완료면 Setup 모드: 1회용 토큰을 stderr 에 출력하고 /setup 위저드만 노출,
//     관리자 OTP 등록까지 끝나면 Setup 앱을 내리고 같은 프로세스에서 정상 모드로 이어감(재시작 없음)
//  2. 서비스 계정으로 MySQL 풀 생성 → 스키마 버전 확인 → 마스터 키 초기화 → 평문 민감 값 암호화
//  3. 운영 설정(system_settings) 로드 · 적용
//  4. Fiber 앱 + 보안 헤더(CSP nonce) + 레이트리밋 + 세션 + CSRF 조립, 패키지별 라우트 등록
//  5. 백그라운드 cron 스케줄러 시작 → 매분 발송 대상 공지 처리
//  6. SIGINT/SIGTERM 수신 시 우아한 종료 (스케줄러 → HTTP 서버 순)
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

	_ "github.com/go-sql-driver/mysql" // 드라이버 임포트
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/extractors"
	"github.com/gofiber/fiber/v3/middleware/csrf"
	"github.com/gofiber/fiber/v3/middleware/limiter"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/gofiber/fiber/v3/middleware/static"
	"github.com/gofiber/template/html/v3"
	"github.com/jmoiron/sqlx"
	log "github.com/sirupsen/logrus" // Logrus 사용

	// Bugle의 내부 패키지 임포트
	"bugle/internal/admin"
	"bugle/internal/audit"
	"bugle/internal/auth"
	"bugle/internal/bootstrap"
	"bugle/internal/channel"
	"bugle/internal/config"
	"bugle/internal/dashboard"
	"bugle/internal/database"
	"bugle/internal/middleware" // (미들웨어 임포트)
	"bugle/internal/notice"
	"bugle/internal/runtimeenv"
	"bugle/internal/scheduler"    // (스케줄러 임포트)
	"bugle/internal/sessionstore" // (fiber_sessions 읽기·쓰기 — DDL 없음)
	"bugle/internal/settings"
	"bugle/internal/setup"
	"bugle/internal/slackbot"
	"bugle/internal/template"
)

// bodyLimit 은 요청 본문 상한입니다(공지 본문 · 템플릿 포함 충분한 크기).
const bodyLimit = 1 << 20

func main() {
	var configFilePath, buglePort string
	flag.StringVar(&configFilePath, "config-file", "", "암호화된 설정 파일 경로 (기본: ./data/config.enc.json)")
	flag.StringVar(&buglePort, "port", "4000", "Service Port")
	flag.Parse()
	configPath := config.ResolvePath(configFilePath)

	// 패스프레이즈는 메모리로 옮기고 Go 프로세스 환경에서 지웁니다(이후 띄우는 자식 프로세스로 넘어가지 않게).
	if p := os.Getenv(config.PassphraseEnv); p != "" {
		config.SetPassphrase(p)
		_ = os.Unsetenv(config.PassphraseEnv)
	}

	// 1) 암호화된 로컬 설정 파일 로드 — 없거나 Setup 미완료면 Setup 모드(설치 위저드)로 기동
	loaded, err := bootstrap.LoadConfiguration(configPath)
	if err != nil {
		if !errors.Is(err, bootstrap.ErrSetupRequired) {
			log.Fatalf("부팅 설정 로드 실패: %v", err)
		}
		result := runSetupMode(configPath, buglePort)
		if result == nil {
			return // 설치 중 종료 신호
		}
		config.SetPassphrase(result.Passphrase)
		loaded = result.Config
		log.Info("[Setup] 설치가 끝났습니다. 재시작 없이 정상 모드로 이어갑니다.")
	}

	runServer(loaded, configPath, buglePort)
}

// connect 는 서비스 계정으로 메타DB 풀을 만듭니다(세션 time_zone 은 현재 서비스 시간대).
func connect(loaded *config.Config) *sqlx.DB {
	dbo, err := database.CreateConnection(bootstrap.BuildDatabaseInput(loaded))
	if err != nil {
		log.Fatalf("Repository Connection failed. %v", err)
	}
	return dbo
}

func runServer(loaded *config.Config, configPath, buglePort string) {
	// 2) 메타DB 연결 (서비스 계정)
	dbo := connect(loaded)
	log.WithField("tls", loaded.Repository.TLS).Info("Successfully connected to the database.")

	// 서비스 계정은 DDL 을 실행하지 않으므로 스키마가 이 버전과 맞는지 먼저 확인합니다.
	if err := bootstrap.CheckSchema(dbo); err != nil {
		log.Fatal(err)
	}

	// 데이터 암호화 마스터 키 (system_settings.encryption_key, 패스프레이즈 보호)
	if err := bootstrap.InitCrypto(dbo, config.Passphrase()); err != nil {
		log.Fatalf("암호화 초기화 실패: %v", err)
	}
	// 평문으로 남은 bot_token · otp_code(이전 버전 데이터 · dev 샘플 SQL)를 암호화해 다시 저장
	if n, err := bootstrap.EncryptLegacyColumns(dbo); err != nil {
		log.Errorf("평문 민감 값 암호화 실패: %v", err)
	} else if n > 0 {
		log.Infof("평문으로 저장돼 있던 민감 값 %d건을 암호화했습니다.", n)
	}

	// 3) 운영 설정 (system_settings) — 시간대가 기본값과 다르면 세션 time_zone 을 맞추려 다시 연결합니다.
	settingsSvc := settings.NewService(settings.NewStore(dbo))
	offsetBefore := runtimeenv.MySQLOffset(time.Now())
	if err := settingsSvc.Load(); err != nil {
		log.Fatalf("운영 설정 로드 실패: %v", err)
	}
	if runtimeenv.MySQLOffset(time.Now()) != offsetBefore {
		_ = dbo.Close()
		dbo = connect(loaded)
		settingsSvc = settings.NewService(settings.NewStore(dbo))
		if err := settingsSvc.Load(); err != nil {
			log.Fatalf("운영 설정 로드 실패: %v", err)
		}
	}
	cookieSecure := settingsSvc.Bool(settings.KeyCookieSecure)
	proxies := settingsSvc.List(settings.KeyTrustedProxies)
	log.WithFields(log.Fields{
		"timezone":        runtimeenv.TimezoneName(),
		"cookie_secure":   cookieSecure,
		"trusted_proxies": proxies,
	}).Info("운영 설정을 적용했습니다.")

	// 4. 의존성 조립 (Dependency Injection)
	// 세션 저장소: 서비스 계정은 DML 만 가지므로 테이블을 만들지 않는 자체 구현을 씁니다.
	sessionStorage := sessionstore.New(dbo.DB, sessionstore.DefaultGCInterval)
	defer sessionStorage.Close()
	sessionStore := session.NewStore(session.Config{
		Storage:        sessionStorage,
		IdleTimeout:    runtimeenv.SessionIdle(), // 설정 「세션 유휴 만료」(기본 60분) — 로그인 · 연장 때 현재 값으로 다시 맞춤
		Extractor:      extractors.FromCookie("bugle_session"),
		CookieSecure:   cookieSecure, // 설정 cookie_secure (HTTPS 운영)
		CookieHTTPOnly: true,
		CookieSameSite: "Lax",
	})

	auditStore := audit.NewStore(dbo)

	// (Slackbot 스토어는 Auth 서비스보다 먼저 생성되어야 합니다)
	slackbotStore := slackbot.NewStore(dbo)

	// Auth
	authStore := auth.NewStore(dbo)
	authService := auth.NewService(authStore, slackbotStore)
	authService.SetAudit(auditStore)
	// 초기 관리자(설치 위저드에서 등록) — 미사용 계정 잠금에서 제외
	superAdminID, err := bootstrap.EnsureSuperAdmin(dbo)
	if err != nil {
		log.WithError(err).Warn("초기 관리자 확인 실패 — 미사용 잠금에서 제외할 계정이 없습니다")
	}
	authService.SetSuperAdminID(superAdminID)
	authHandler := auth.NewAuthHandler(authService, sessionStore, auditStore)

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
	slackbotHandler := slackbot.NewSlackbotHandler(slackbotService, sessionStore).WithAudit(auditStore)

	// Notice
	noticeStore := notice.NewStore(dbo)
	noticeService := notice.NewService(noticeStore, channelStore, templateStore, slackbotStore)
	noticeHandler := notice.NewNoticeHandler(noticeService, sessionStore)

	// Dashboard
	dashboardService := dashboard.NewService(noticeStore, templateStore, channelStore)
	dashboardHandler := dashboard.NewDashboardHandler(dashboardService)

	// Admin (설정 · 감사 로그)
	adminHandler := admin.NewHandler(settingsSvc, auditStore, sessionStore, loaded, configPath)

	// Scheduler
	scheduler := scheduler.NewScheduler(noticeStore, noticeService)

	// 5. Fiber 앱 생성 및 템플릿 설정
	engine := html.New("./web/views", ".html")

	fiberCfg := fiber.Config{
		Views:             engine,
		PassLocalsToViews: true, // 템플릿이 {{.cspNonce}} 를 읽음
		BodyLimit:         bodyLimit,
		ErrorHandler:      middleware.ErrorHandler, // 상세는 로그에만, 응답은 일반 문구
	}
	if len(proxies) > 0 {
		// 신뢰 프록시에서 온 요청만 프록시 헤더의 IP 를 믿습니다(감사 로그 · 레이트리밋 기준 IP).
		fiberCfg.TrustProxy = true
		fiberCfg.TrustProxyConfig = fiber.TrustProxyConfig{Proxies: proxies}
		fiberCfg.ProxyHeader = settingsSvc.Get(settings.KeyProxyHeader)
	}
	app := fiber.New(fiberCfg)

	// 패닉 복구 — 패닉이 나도 프로세스가 죽지 않게(그 요청만 500). 모든 경로를 감싸도록 가장 먼저 등록.
	app.Use(middleware.Recover())

	// 보안 헤더 (CSP nonce · nosniff · frame 차단 · Referrer-Policy · HTTPS 면 HSTS)
	app.Use(middleware.SecurityHeaders(func() bool { return cookieSecure }))

	// 6. 정적 파일(CSS, JS) 라우팅
	app.Get("/public*", static.New("./web/public"))

	// 인증 엔드포인트 레이트리밋 (IP 기준, 메모리) — 계정 잠금과 별도로 대량 시도를 늦춥니다.
	app.Use(limiter.New(limiter.Config{
		Max:        60,
		Expiration: time.Minute,
		KeyGenerator: func(c fiber.Ctx) string {
			return c.IP()
		},
		Next: func(c fiber.Ctx) bool {
			return c.Method() != fiber.MethodPost || !strings.HasPrefix(c.Path(), "/auth/") ||
				c.Path() == "/auth/extend" || c.Path() == "/auth/logout"
		},
		LimitReached: func(c fiber.Ctx) error {
			log.WithField("ip", c.IP()).WithField("path", c.Path()).Warn("인증 요청 레이트리밋 초과")
			return c.Status(fiber.StatusTooManyRequests).SendString("요청이 너무 많습니다. 1분 뒤 다시 시도하세요.")
		},
	}))

	// CSRF 미들웨어
	// - 토큰은 쿠키(bugle_csrf, HttpOnly=false)로 발급되고
	//   _csrf form 필드로 검증됨 (layout.html 의 JS가 모든 form submit / htmx 요청에 토큰을 자동 첨부)
	// - /health 와 정적 자산은 CSRF 면제
	app.Use(csrf.New(csrf.Config{
		Extractor:      extractors.FromForm("_csrf"),
		CookieName:     "bugle_csrf",
		CookieSameSite: "Lax",
		CookieSecure:   cookieSecure,
		CookieHTTPOnly: false,          // JS가 읽어 form/htmx 요청에 자동 첨부
		IdleTimeout:    12 * time.Hour, // 토큰은 화면에서 csrf.TokenFromContext 로 읽음(v2 ContextKey "csrf_token" 대체)
		Next: func(c fiber.Ctx) bool {
			path := c.Path()
			return path == "/health" || strings.HasPrefix(path, "/public/")
		},
	}))

	// 7. 라우트 등록 (각 패키지의 RegisterRoutes 위임)
	app.Get("/", func(c fiber.Ctx) error { return c.Redirect().To("/auth/login") })
	app.Get("/health", func(c fiber.Ctx) error {
		return c.Status(fiber.StatusOK).SendString("bugle is OK.")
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
	admin.RegisterRoutes(adminGroup, adminHandler)

	// 8. 서버 시작 (우아한 종료 로직)
	// 계정 점검(미사용 계정 잠금 · 승인 대기 자동 만료) — 기동 시 한 번, 이후 매시 7분
	scheduler.AddJob("7 * * * *", "계정 점검", authService.RunAccountMaintenance)
	go authService.RunAccountMaintenance()
	scheduler.Start()

	go func() {
		log.Infof("Bugle 서버(HTTP)가 [::]:%s 포트에서 시작됩니다.", buglePort)
		if err := app.Listen(fmt.Sprintf(":%s", buglePort)); err != nil {
			log.Panicf("HTTP 서버 Listen 실패: %v", err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("[INFO] Bugle 서버 종료 신호 수신...")
	scheduler.Stop()
	if err := app.Shutdown(); err != nil {
		log.Errorf("HTTP 서버 Shutdown 실패: %v", err)
	}
	log.Println("[INFO] Bugle 서버가 정상적으로 종료되었습니다.")
}

// runSetupMode 는 설정 파일이 없거나 Setup 이 미완료일 때의 부팅 흐름입니다.
//
// 메타DB 접속 정보를 모르는 상태이므로 인증 · 세션 · 도메인 라우트는 등록하지 않고
// Setup 위저드(/setup)와 헬스체크(/health)만 노출합니다. 관리자 OTP 확인까지 끝나면
// Setup 앱을 내리고 설치 결과를 돌려줍니다(호출자가 같은 포트로 정상 모드 시작). 종료 신호면 nil.
func runSetupMode(configFilePath, servicePort string) *setup.Result {
	setupToken, err := setup.GenerateToken()
	if err != nil {
		log.Fatalf("Setup 토큰 생성 실패: %v", err)
	}

	app := fiber.New(fiber.Config{
		AppName:      "Bugle (Setup Mode)",
		IdleTimeout:  5 * time.Second,
		BodyLimit:    64 * 1024,
		ErrorHandler: middleware.ErrorHandler,
	})
	app.Use(middleware.Recover())
	app.Use(middleware.SecurityHeaders(nil))
	app.Use(limiter.New(limiter.Config{
		Max:        30,
		Expiration: time.Minute,
		Next:       func(c fiber.Ctx) bool { return !strings.HasPrefix(c.Path(), "/setup") },
	}))

	setupHandler := setup.NewHandler(configFilePath, setupToken, "./web/views")
	setupHandler.Register(app, "./web/public")

	go func() {
		log.Infof("[Setup] Bugle Setup 모드가 [::]:%s 포트에서 시작됩니다. (설정 파일: %s)", servicePort, configFilePath)
		if err := app.Listen(fmt.Sprintf(":%s", servicePort)); err != nil {
			log.Panicf("Setup HTTP Listen 실패: %v", err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(quit)

	var result *setup.Result
	select {
	case <-setupHandler.FinalizedChannel():
		result = setupHandler.Result()
	case <-quit:
		log.Info("[Setup] Setup 모드에서 종료 신호 수신.")
	}

	// 완료 응답이 브라우저에 도착할 시간을 잠시 둡니다.
	time.Sleep(500 * time.Millisecond)
	if err := app.ShutdownWithTimeout(3 * time.Second); err != nil {
		log.Errorf("[Setup] Shutdown 실패: %v", err)
	}
	return result
}
