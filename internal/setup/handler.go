package setup

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/static"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"bugle/internal/audit"
	"bugle/internal/bootstrap"
	"bugle/internal/config"
	"bugle/internal/secret"
	"bugle/internal/settings"
	"bugle/migrations"
)

// Handler 는 Setup 모드의 모든 HTTP 라우트를 담습니다.
type Handler struct {
	configFilePath string
	expectedToken  string
	viewsDir       string

	// finalized 는 설치(관리자 OTP 등록까지)가 끝난 시점을 호출자에게 알리는 채널입니다.
	// 호출자는 Setup 앱을 내리고 Result() 의 설정 · 패스프레이즈로 같은 프로세스에서 정상 모드를 시작합니다.
	finalized chan struct{}

	mu      sync.Mutex
	pending *pendingSetup // 1단계(finalize) 완료 · 관리자 OTP 확인 대기
	result  *Result
}

// Result 는 설치가 끝난 뒤 정상 모드로 이어가는 데 필요한 값입니다(재시작 없이 전환).
type Result struct {
	Config     *config.Config
	Passphrase string
}

// pendingSetup 은 DB 준비 · 관리자 등록을 마치고 관리자 OTP 확인을 기다리는 상태입니다.
// 설치 계정은 담지 않습니다(finalize 요청이 끝날 때 지움).
type pendingSetup struct {
	payload   setupPayload
	adminID   uint64
	otpSecret string
	expires   time.Time
	attempts  int
}

// pendingTTL 은 관리자 OTP 확인 대기 시간입니다. 넘으면 1단계부터 다시 합니다(멱등).
const pendingTTL = 15 * time.Minute

// maxOTPAttempts 는 설치 화면 OTP 코드 입력 허용 횟수입니다.
const maxOTPAttempts = 10

// NewHandler 는 Setup 핸들러를 생성합니다. viewsDir 은 setup.html 이 있는 디렉터리입니다(기본 ./web/views).
func NewHandler(configFilePath, expectedToken, viewsDir string) *Handler {
	return &Handler{
		configFilePath: configFilePath,
		expectedToken:  expectedToken,
		viewsDir:       viewsDir,
		finalized:      make(chan struct{}),
	}
}

// FinalizedChannel 은 Setup 이 완료되어 호출자가 graceful shutdown 해야 할 때 닫히는 채널을 반환합니다.
func (handler *Handler) FinalizedChannel() <-chan struct{} { return handler.finalized }

// Result 는 설치 결과(설정 · 패스프레이즈)를 돌려줍니다. 완료 전에는 nil 입니다.
func (handler *Handler) Result() *Result {
	handler.mu.Lock()
	defer handler.mu.Unlock()
	return handler.result
}

// Register 는 Fiber 앱에 Setup 라우트를 등록합니다.
//
// Setup 모드에서는 정상 라우트(인증/세션/도메인)를 등록하지 않고
// /setup, /setup/api/*, 정적 자산(/public), /health 만 노출합니다.
func (handler *Handler) Register(app *fiber.App, publicDir string) {
	app.Get("/health", handler.healthCheck)
	app.Get("/public*", static.New(publicDir))

	guarded := app.Group("/setup", handler.requireToken)
	guarded.Get("/", handler.renderSetupPage)
	guarded.Post("/api/test-db", handler.testDatabaseConnection)
	guarded.Post("/api/finalize", handler.finalizeSetup)
	guarded.Post("/api/otp", handler.confirmAdminOTP)

	// 그 외 모든 경로 → Setup 안내 (라우트 누수 방지)
	app.Use(func(ctx fiber.Ctx) error {
		return ctx.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"code":    "SETUP_INCOMPLETE",
			"message": "Bugle 이 Setup 모드입니다. 부팅 로그의 1회용 토큰으로 /setup?setup_token=<토큰> 에 접속해 초기 설정을 완료하세요.",
		})
	})
}

// healthCheck 는 Setup 모드에서도 응답합니다 — 컨테이너 헬스체크가 죽지 않도록.
func (handler *Handler) healthCheck(ctx fiber.Ctx) error {
	return ctx.JSON(fiber.Map{"status": "setup-pending", "message": "Bugle 이 Setup 모드입니다."})
}

// requireToken 은 Setup 토큰 일치를 강제하는 미들웨어입니다.
// 토큰은 ?setup_token=, X-Setup-Token 헤더, Authorization: Bearer 중 하나로 전달합니다.
func (handler *Handler) requireToken(ctx fiber.Ctx) error {
	provided := ctx.Query("setup_token")
	if provided == "" {
		provided = ctx.Get("X-Setup-Token")
	}
	if provided == "" {
		if authorization := ctx.Get("Authorization"); strings.HasPrefix(authorization, "Bearer ") {
			provided = strings.TrimPrefix(authorization, "Bearer ")
		}
	}
	if !CompareToken(handler.expectedToken, provided) {
		return jsonError(ctx, fiber.StatusUnauthorized, "Setup 토큰이 일치하지 않습니다. 부팅 로그(stderr)에 출력된 토큰을 확인하세요.")
	}
	return ctx.Next()
}

// renderSetupPage 는 web/views/setup.html 을 그대로 응답합니다(레이아웃 · 템플릿 처리 없음).
func (handler *Handler) renderSetupPage(ctx fiber.Ctx) error {
	body, err := os.ReadFile(filepath.Join(handler.viewsDir, "setup.html"))
	if err != nil {
		return jsonError(ctx, fiber.StatusInternalServerError, fmt.Sprintf("setup 화면 로드 실패: %v", err))
	}
	ctx.Set(fiber.HeaderContentType, "text/html; charset=utf-8")
	ctx.Set(fiber.HeaderCacheControl, "no-store")
	return ctx.Send(body)
}

func jsonError(ctx fiber.Ctx, status int, message string) error {
	return ctx.Status(status).JSON(fiber.Map{"ok": false, "message": message})
}

// setupPayload 는 Setup 폼이 제출하는 JSON 본문입니다.
//
// 계정은 두 종류입니다(공통 설치 표준).
//   - 서비스 계정(User/Password): 운영 중 쓰는 계정. DML 권한만 필요하며 config 파일에 암호화 저장됩니다.
//   - 설치 계정(InstallUser/InstallPassword): DB · 스키마를 만들고(DDL), 필요하면 서비스 계정을 만들어
//     권한을 주는 데만 씁니다. 이번 요청 처리에만 쓰고 config 파일 · DB · 로그 어디에도 남기지 않습니다.
//     스키마와 서비스 계정이 이미 있으면 비워도 됩니다(그때 DDL 이 필요하면 서비스 계정으로 시도).
//
// ConfigPassphrase 는 설정 파일 · 마스터 키 보호 패스프레이즈입니다.
// 환경변수 BUGLE_CONFIG_PASSPHRASE 가 있으면 비워도 되며 그 값을 씁니다. 응답으로 노출하지 않습니다.
//
// Timezone · CookieSecure · SlackVerify 는 설정 화면 항목의 초기값이고(system_settings 저장),
// DBTLS 는 메타DB 연결 TLS 모드로 설정 파일에 저장합니다.
type setupPayload struct {
	Endpoint string `json:"endpoint"`
	Port     int    `json:"port"`
	Database string `json:"database"`

	// 서비스 계정
	User     string `json:"user"`
	Password string `json:"password"`

	// 설치 계정 (선택, 저장하지 않음)
	InstallUser     string `json:"install_user"`
	InstallPassword string `json:"install_password"`
	// CreateServiceAccount 가 true 면 설치 계정으로 서비스 계정을 만들고(없을 때) DML 권한을 줍니다.
	CreateServiceAccount bool   `json:"create_service_account"`
	ServiceAccountHost   string `json:"service_account_host"` // 기본 '%'

	// 초기 관리자 (필수 — Bugle 은 관리자만 가입 승인 · 권한 변경을 할 수 있음)
	BootstrapAdminName         string `json:"bootstrap_admin_name"`
	BootstrapAdminEmail        string `json:"bootstrap_admin_email"`
	BootstrapAdminOrganization string `json:"bootstrap_admin_organization"`

	ConfigPassphrase string `json:"config_passphrase"`

	// 설정 초기값
	Timezone     string `json:"timezone"`      // 서비스 시간대 (기본 Asia/Seoul)
	CookieSecure bool   `json:"cookie_secure"` // HTTPS 로 서비스(쿠키 Secure · HSTS)
	SlackVerify  *bool  `json:"slack_verify"`  // Slack 본인 확인 (기본 켬)
	DBTLS        string `json:"db_tls"`        // 메타DB TLS: "" | preferred | skip-verify | true
}

// slackVerify 는 Slack 본인 확인 초기값(미입력 = 켬)입니다.
func (payload *setupPayload) slackVerify() bool {
	return payload.SlackVerify == nil || *payload.SlackVerify
}

// 계정 · DB 이름을 SQL 문 안에 식별자로 넣기 전에 검사합니다(따옴표 탈출 방지).
var (
	identPattern = regexp.MustCompile(`^[A-Za-z0-9_$]{1,64}$`)
	userPattern  = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,32}$`)
	hostPattern  = regexp.MustCompile(`^[A-Za-z0-9_.%:\-]{1,255}$`)
	emailPattern = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
)

// minPassphraseLength 는 패스프레이즈 최소 길이입니다.
const minPassphraseLength = 8

func (payload *setupPayload) normalize() {
	payload.Endpoint = strings.TrimSpace(payload.Endpoint)
	payload.Database = strings.TrimSpace(payload.Database)
	payload.User = strings.TrimSpace(payload.User)
	payload.InstallUser = strings.TrimSpace(payload.InstallUser)
	payload.ServiceAccountHost = strings.TrimSpace(payload.ServiceAccountHost)
	if payload.ServiceAccountHost == "" {
		payload.ServiceAccountHost = "%"
	}
	payload.BootstrapAdminName = strings.TrimSpace(payload.BootstrapAdminName)
	payload.BootstrapAdminEmail = strings.TrimSpace(payload.BootstrapAdminEmail)
	payload.BootstrapAdminOrganization = strings.TrimSpace(payload.BootstrapAdminOrganization)
	payload.Timezone = strings.TrimSpace(payload.Timezone)
	if payload.Timezone == "" {
		payload.Timezone = "Asia/Seoul"
	}
	payload.DBTLS = strings.TrimSpace(payload.DBTLS)
}

// validateConnection 은 연결 테스트 · finalize 공통 입력(접속 정보 · 계정)을 검사합니다.
func (payload *setupPayload) validateConnection() error {
	payload.normalize()
	if payload.Endpoint == "" || payload.Database == "" {
		return errors.New("DB 접속 정보가 누락되었습니다 (host/database 필요)")
	}
	if payload.User == "" || payload.Password == "" {
		return errors.New("서비스 계정(user/password)이 필요합니다")
	}
	if payload.Port <= 0 || payload.Port > 65535 {
		return errors.New("Port 는 1~65535 범위의 정수여야 합니다")
	}
	if !identPattern.MatchString(payload.Database) {
		return errors.New("Database 이름은 영문 · 숫자 · _ · $ 만 쓸 수 있습니다")
	}
	if !config.ValidTLSMode(payload.DBTLS) {
		return errors.New("메타DB TLS 값은 사용 안 함 · preferred · skip-verify · true 중 하나여야 합니다")
	}
	if payload.InstallUser != "" && payload.InstallPassword == "" {
		return errors.New("설치 계정 비밀번호가 필요합니다")
	}
	if payload.CreateServiceAccount {
		if payload.InstallUser == "" {
			return errors.New("서비스 계정을 만들려면 설치 계정이 필요합니다")
		}
		if !userPattern.MatchString(payload.User) {
			return errors.New("서비스 계정 이름은 영문 · 숫자 · _ · . · - 만 쓸 수 있습니다(32자 이하)")
		}
		if !hostPattern.MatchString(payload.ServiceAccountHost) {
			return errors.New("서비스 계정 접속 호스트 형식이 올바르지 않습니다 (예: %, 10.0.%)")
		}
	}
	return nil
}

// validateFinalize 는 finalize 전용 입력(관리자 · 패스프레이즈)까지 검사합니다.
func (payload *setupPayload) validateFinalize() error {
	if err := payload.validateConnection(); err != nil {
		return err
	}
	if !emailPattern.MatchString(payload.BootstrapAdminEmail) || len(payload.BootstrapAdminEmail) > 150 {
		return errors.New("초기 관리자 이메일이 필요합니다(150자 이하)")
	}
	if len(payload.BootstrapAdminName) > 100 || len(payload.BootstrapAdminOrganization) > 50 {
		return errors.New("관리자 이름은 100자, 조직은 50자 이하로 입력하세요")
	}
	if _, err := settings.Normalize("server_timezone", payload.Timezone); err != nil {
		return fmt.Errorf("서비스 시간대: %v", err)
	}
	passphrase := payload.passphrase()
	if passphrase == "" {
		return errors.New("설정 파일 보호 패스프레이즈가 필요합니다")
	}
	if len(passphrase) < minPassphraseLength {
		return fmt.Errorf("패스프레이즈는 %d자 이상이어야 합니다", minPassphraseLength)
	}
	return nil
}

// passphrase 는 폼 입력값, 없으면 환경 변수를 돌려줍니다.
func (payload *setupPayload) passphrase() string {
	if payload.ConfigPassphrase != "" {
		return payload.ConfigPassphrase
	}
	return config.Passphrase()
}

// clearInstallCredentials 는 설치 계정 정보를 메모리에서 지웁니다.
func (payload *setupPayload) clearInstallCredentials() {
	payload.InstallUser = ""
	payload.InstallPassword = ""
}

// testDatabaseConnection 은 설치 계정(있으면)과 서비스 계정으로 접속해 보고 DB 상태를 돌려줍니다.
// DB 를 바꾸지 않습니다.
func (handler *Handler) testDatabaseConnection(ctx fiber.Ctx) error {
	var payload setupPayload
	if err := ctx.Bind().Body(&payload); err != nil {
		return jsonError(ctx, fiber.StatusBadRequest, "요청 본문 파싱 실패")
	}
	defer payload.clearInstallCredentials()
	if err := payload.validateConnection(); err != nil {
		return jsonError(ctx, fiber.StatusBadRequest, err.Error())
	}

	// 1) 상태 조회용 연결: 설치 계정이 있으면 설치 계정, 없으면 서비스 계정.
	inspector, closeInspector, err := openInstallDatabase(payload, false)
	if err != nil && payload.InstallUser != "" && isUnknownDatabase(err) {
		return ctx.JSON(fiber.Map{
			"ok":         true,
			"db_state":   DatabaseStateMissing,
			"service_ok": false,
			"message":    fmt.Sprintf("Database '%s' 가 없습니다. 완료 시 설치 계정으로 DB 와 Bugle 스키마를 생성합니다.", payload.Database),
		})
	}
	if err != nil {
		who := "서비스 계정"
		if payload.InstallUser != "" {
			who = "설치 계정"
		}
		return jsonError(ctx, fiber.StatusBadRequest, fmt.Sprintf("%s 연결 실패: %v", who, err))
	}
	defer closeInspector()

	inspectCtx, cancelInspect := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelInspect()
	inspection, err := InspectDatabase(inspectCtx, inspector)
	if err != nil {
		return jsonError(ctx, fiber.StatusBadRequest, fmt.Sprintf("DB 상태 조회 실패: %v", err))
	}

	// 2) 서비스 계정 접속 확인 — 만들 예정이면 아직 없어도 됩니다.
	serviceOK := true
	serviceMessage := ""
	if payload.InstallUser != "" {
		if _, closeSvc, err := openServiceDatabase(payload); err != nil {
			serviceOK = false
			if payload.CreateServiceAccount {
				serviceMessage = "서비스 계정이 아직 없거나 접속되지 않습니다 — 완료 시 설치 계정으로 만듭니다."
			} else {
				serviceMessage = fmt.Sprintf("서비스 계정 연결 실패: %v", err)
			}
		} else {
			closeSvc()
		}
	}
	if !serviceOK && !payload.CreateServiceAccount {
		return jsonError(ctx, fiber.StatusBadRequest, serviceMessage)
	}

	message := ""
	switch inspection.State {
	case DatabaseStateEmpty:
		if payload.InstallUser != "" {
			message = "빈 DB 입니다. 완료 시 설치 계정으로 Bugle 스키마를 생성합니다."
		} else {
			message = "빈 DB 입니다. 완료 시 서비스 계정으로 스키마 생성을 시도합니다 — 서비스 계정에 DDL 권한이 없다면 설치 계정을 입력하세요."
		}
	case DatabaseStatePopulated:
		message = "Bugle 스키마가 이미 적용된 DB 입니다. 그대로 사용합니다."
		if !inspection.HasSettings {
			message += " system_settings 테이블이 없어 완료 시 만듭니다(DDL 권한 필요)."
		}
	case DatabaseStateForeign:
		return jsonError(ctx, fiber.StatusUnprocessableEntity,
			"Bugle 이 아닌 다른 시스템의 테이블이 존재합니다. 다른 DB 를 가리키거나 새 DB 를 만들어 주세요.")
	}
	if serviceMessage != "" {
		message += " " + serviceMessage
	}

	return ctx.JSON(fiber.Map{
		"ok":         true,
		"db_state":   inspection.State,
		"service_ok": serviceOK,
		"message":    message,
	})
}

// openServiceDatabase 는 서비스 계정으로 임시 연결을 만듭니다.
func openServiceDatabase(payload setupPayload) (*sqlx.DB, func(), error) {
	return openDatabase(payload.User, payload.Password, payload, false)
}

// openInstallDatabase 는 설치 계정(없으면 서비스 계정)으로 스키마 적용용 연결을 만듭니다.
// 스키마 파일을 한 번에 실행하도록 multiStatements, 계정 생성문 파라미터를 위해 interpolateParams 를 켭니다.
//
// createDB 가 true 이고 설치 계정이 있으면, Database 가 없을 때(Unknown database) 만들고 다시 접속합니다.
// 연결 테스트(test-db)는 DB 를 바꾸지 않도록 false 로 부릅니다.
func openInstallDatabase(payload setupPayload, createDB bool) (*sqlx.DB, func(), error) {
	user, password := payload.User, payload.Password
	if payload.InstallUser != "" {
		user, password = payload.InstallUser, payload.InstallPassword
	}
	database, closeDatabase, err := openDatabase(user, password, payload, true)
	if err == nil || !createDB || payload.InstallUser == "" || !isUnknownDatabase(err) {
		return database, closeDatabase, err
	}
	server, closeServer, err := openDatabase(user, password, setupPayload{Endpoint: payload.Endpoint, Port: payload.Port, DBTLS: payload.DBTLS}, true)
	if err != nil {
		return nil, nil, err
	}
	createCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// Database 이름은 validateConnection 에서 identPattern 으로 검사한 값만 들어옵니다.
	_, err = server.ExecContext(createCtx, fmt.Sprintf(
		"CREATE DATABASE IF NOT EXISTS `%s` DEFAULT CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci", payload.Database))
	closeServer()
	if err != nil {
		return nil, nil, fmt.Errorf("CREATE DATABASE: %w", err)
	}
	return openDatabase(user, password, payload, true)
}

// isUnknownDatabase 는 MySQL ER_BAD_DB_ERROR(1049, Unknown database) 인지 판별합니다.
func isUnknownDatabase(err error) bool {
	var mysqlErr *mysql.MySQLError
	return errors.As(err, &mysqlErr) && mysqlErr.Number == 1049
}

// openDatabase 는 드라이버 Config 로 DSN 을 만들어 접속합니다(비밀번호의 특수문자 안전).
func openDatabase(user, password string, payload setupPayload, install bool) (*sqlx.DB, func(), error) {
	cfg := mysql.NewConfig()
	cfg.User = user
	cfg.Passwd = password
	cfg.Net = "tcp"
	cfg.Addr = fmt.Sprintf("%s:%d", payload.Endpoint, payload.Port)
	cfg.DBName = payload.Database
	cfg.ParseTime = true
	cfg.Timeout = 3 * time.Second
	cfg.TLSConfig = payload.DBTLS // "" 이면 TLS 미사용
	if install {
		cfg.MultiStatements = true
		cfg.InterpolateParams = true
	}

	connectCtx, cancelConnect := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelConnect()

	database, err := sqlx.ConnectContext(connectCtx, "mysql", cfg.FormatDSN())
	if err != nil {
		return nil, nil, err
	}
	if install {
		// 설치 연결은 한 개만 씁니다(스키마 → 계정 생성 순서 보장, 연결 수 최소화).
		database.SetMaxOpenConns(1)
	}
	return database, func() { _ = database.Close() }, nil
}

// finalizeSetup 은 설치 1단계입니다 — DB 를 준비하고 초기 관리자를 등록한 뒤 관리자 OTP QR 을 돌려줍니다.
//
// 흐름:
//  1. 입력값 검증
//  2. 설치 계정(없으면 서비스 계정)으로 DB 상태 분류 — foreign 은 거부
//  3. empty 면 내장 스키마 생성(이전 Bugle DB 는 없는 테이블만 보충 — 컬럼이 다르면 5 에서 거부)
//  4. (선택) 서비스 계정 생성 + DML 권한 부여 — 여기까지만 설치 계정을 쓰고 지웁니다
//  5. 서비스 계정으로 접속 · 기존 마스터 키가 이번 패스프레이즈로 풀리는지 확인(다른 패스프레이즈 설치 금지)
//  6. 마스터 키 준비(없으면 생성 · 패스프레이즈로 감싸 저장)
//  7. 초기 관리자 등록 · 설정 초기값 저장
//  8. 관리자 TOTP 비밀키를 만들어 QR 을 돌려줌 → 2단계 confirmAdminOTP
//
// 같은 입력으로 다시 호출해도 됩니다(멱등) — 브라우저를 새로 고쳐 처음부터 해도 안전합니다.
func (handler *Handler) finalizeSetup(ctx fiber.Ctx) error {
	var payload setupPayload
	if err := ctx.Bind().Body(&payload); err != nil {
		return jsonError(ctx, fiber.StatusBadRequest, "요청 본문 파싱 실패")
	}
	// 설치 계정은 이 요청 안에서만 씁니다 — 어떤 경로로 끝나든 메모리에서 지웁니다.
	defer payload.clearInstallCredentials()
	if err := payload.validateFinalize(); err != nil {
		return jsonError(ctx, fiber.StatusBadRequest, err.Error())
	}

	// ── 2~4) 설치 계정 작업: 스키마 생성 · 서비스 계정 준비 ──
	schemaCreated, failure := installSchemaAndAccount(payload)
	payload.clearInstallCredentials()
	if failure != nil {
		return jsonError(ctx, failure.status, failure.message)
	}

	// ── 5) 서비스 계정 확인 · 마스터 키 패스프레이즈 확인 ──
	if failure := verifyServiceAccount(payload); failure != nil {
		return jsonError(ctx, failure.status, failure.message)
	}

	database, closeDatabase, err := openServiceDatabase(payload)
	if err != nil {
		return jsonError(ctx, fiber.StatusBadRequest, fmt.Sprintf("서비스 계정 DB 연결 실패: %v", err))
	}
	defer closeDatabase()

	if err := bootstrap.CheckSchema(database); err != nil {
		return jsonError(ctx, fiber.StatusUnprocessableEntity, err.Error())
	}

	// ── 6) 마스터 키 ──
	if err := bootstrap.InitCrypto(database, payload.passphrase()); err != nil {
		return jsonError(ctx, fiber.StatusInternalServerError, fmt.Sprintf("암호화 초기화 실패: %v", err))
	}

	// ── 7) 초기 관리자 · 설정 초기값 ──
	adminID, err := applyBootstrapAdmin(database, payload)
	if err != nil {
		return jsonError(ctx, fiber.StatusInternalServerError, fmt.Sprintf("초기 관리자 등록 실패: %v", err))
	}
	if err := saveInitialSettings(database, payload, adminID); err != nil {
		return jsonError(ctx, fiber.StatusInternalServerError, fmt.Sprintf("설정 초기값 저장 실패: %v", err))
	}

	// ── 8) 관리자 OTP ──
	key, err := totp.Generate(totp.GenerateOpts{Issuer: "Bugle", AccountName: payload.BootstrapAdminEmail})
	if err != nil {
		return jsonError(ctx, fiber.StatusInternalServerError, "OTP 비밀키 생성 실패")
	}
	qr, err := qrImage(key)
	if err != nil {
		return jsonError(ctx, fiber.StatusInternalServerError, "OTP QR 생성 실패")
	}

	handler.mu.Lock()
	handler.pending = &pendingSetup{
		payload:   payload,
		adminID:   adminID,
		otpSecret: key.Secret(),
		expires:   time.Now().Add(pendingTTL),
	}
	handler.mu.Unlock()

	message := "DB 준비와 초기 관리자 등록을 마쳤습니다. 설치 계정 정보는 저장하지 않았습니다. 인증 앱으로 QR 을 등록하고 6자리 코드를 입력하세요."
	if schemaCreated {
		message = "Bugle 스키마를 생성했습니다. " + message
	}
	return ctx.JSON(fiber.Map{
		"ok":             true,
		"step":           "otp",
		"schema_created": schemaCreated,
		"admin_email":    payload.BootstrapAdminEmail,
		"qr_image":       qr,
		"otp_secret":     key.Secret(), // 앱에 직접 입력용 — 이 요청에만 보여 줍니다
		"message":        message,
	})
}

// confirmAdminOTP 는 설치 2단계입니다 — 관리자 OTP 코드를 확인해 등록하고 설정 파일을 써서 설치를 끝냅니다.
// 끝나면 finalized 채널을 닫아 호출자가 재시작 없이 정상 모드로 넘어가게 합니다.
func (handler *Handler) confirmAdminOTP(ctx fiber.Ctx) error {
	var body struct {
		Code string `json:"code"`
	}
	if err := ctx.Bind().Body(&body); err != nil {
		return jsonError(ctx, fiber.StatusBadRequest, "요청 본문 파싱 실패")
	}

	handler.mu.Lock()
	defer handler.mu.Unlock()
	if handler.result != nil {
		return jsonError(ctx, fiber.StatusConflict, "이미 설치가 끝났습니다.")
	}
	pending := handler.pending
	if pending == nil || time.Now().After(pending.expires) {
		handler.pending = nil
		return jsonError(ctx, fiber.StatusConflict, "OTP 확인 대기 시간이 지났습니다. 이전 단계에서 [설치]를 다시 누르세요.")
	}
	if !validateTOTP(strings.TrimSpace(body.Code), pending.otpSecret) {
		pending.attempts++
		if pending.attempts >= maxOTPAttempts {
			handler.pending = nil
			return jsonError(ctx, fiber.StatusConflict, "OTP 코드를 여러 번 잘못 입력했습니다. 이전 단계에서 [설치]를 다시 누르세요.")
		}
		return jsonError(ctx, fiber.StatusBadRequest, "OTP 코드가 올바르지 않습니다. 인증 앱의 현재 코드를 입력하세요.")
	}

	payload := pending.payload
	database, closeDatabase, err := openServiceDatabase(payload)
	if err != nil {
		return jsonError(ctx, fiber.StatusBadRequest, fmt.Sprintf("서비스 계정 DB 연결 실패: %v", err))
	}
	defer closeDatabase()

	sealed, err := secret.Seal(pending.otpSecret)
	if err != nil {
		return jsonError(ctx, fiber.StatusInternalServerError, "OTP 비밀키 암호화 실패")
	}
	if _, err := database.Exec(`UPDATE users SET otp_code = ?, login_fail_count = 0, locked_yn = 0, lock_reason = NULL, updated_by = ?, updated_at = NOW() WHERE id = ?`,
		sealed, pending.adminID, pending.adminID); err != nil {
		return jsonError(ctx, fiber.StatusInternalServerError, fmt.Sprintf("관리자 OTP 저장 실패: %v", err))
	}

	configuration := &config.Config{
		SchemaVersion:    config.CurrentSchemaVersion,
		InstanceID:       uuid.NewString(),
		CreatedAtUnix:    time.Now().Unix(),
		SetupCompletedYN: true,
		Repository: config.RepositoryConfig{
			Endpoint: payload.Endpoint,
			Port:     payload.Port,
			User:     payload.User,
			Password: payload.Password,
			Database: payload.Database,
			TLS:      payload.DBTLS,
		},
		EncryptionProvider:  "local",
		BootstrapAdminEmail: payload.BootstrapAdminEmail,
	}
	if err := configuration.Validate(); err != nil {
		return jsonError(ctx, fiber.StatusBadRequest, err.Error())
	}
	if err := config.WriteToFileWith(handler.configFilePath, configuration, payload.passphrase()); err != nil {
		return jsonError(ctx, fiber.StatusInternalServerError, fmt.Sprintf("설정 파일 작성 실패: %v", err))
	}

	auditStore := audit.NewStore(database)
	auditStore.Record(audit.Event{
		Action: audit.ActionOTPEnroll, TargetType: "USER", TargetID: fmt.Sprint(pending.adminID), ActorID: pending.adminID,
		ActorEmail: payload.BootstrapAdminEmail, IP: ctx.IP(), Detail: "설치 위저드 — 초기 관리자",
	})
	auditStore.Record(audit.Event{
		Action: audit.ActionSetupComplete, TargetType: "SYSTEM", ActorID: pending.adminID,
		ActorEmail: payload.BootstrapAdminEmail, IP: ctx.IP(),
		Detail: fmt.Sprintf("db=%s@%s:%d tls=%s", payload.Database, payload.Endpoint, payload.Port, tlsLabel(payload.DBTLS)),
	})

	// 토큰 메모리 zeroize. 호출자는 finalized 채널이 닫히면 Setup 앱을 내리고 정상 모드로 이어갑니다.
	handler.result = &Result{Config: configuration, Passphrase: payload.passphrase()}
	handler.pending = nil
	handler.expectedToken = ""
	close(handler.finalized)

	return ctx.JSON(fiber.Map{
		"ok":          true,
		"admin_email": payload.BootstrapAdminEmail,
		"login_url":   "/auth/login",
		"message":     "설치가 끝났습니다. 잠시 후 서비스가 시작되면 로그인 화면으로 이동합니다 — 관리자 이메일과 방금 등록한 OTP 로 로그인하세요.",
	})
}

func tlsLabel(mode string) string {
	if mode == "" {
		return "off"
	}
	return mode
}

// validateTOTP 는 6자리 TOTP 코드를 ±30초 오차로 검증합니다(auth.Service.ValidateOTP 와 같은 기준).
func validateTOTP(code, secretKey string) bool {
	ok, err := totp.ValidateCustom(code, secretKey, time.Now(), totp.ValidateOpts{
		Period: 30, Skew: 1, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1,
	})
	return err == nil && ok
}

// qrImage 는 TOTP 키를 base64 PNG 로 만듭니다.
func qrImage(key *otp.Key) (string, error) {
	img, err := key.Image(200, 200)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

// saveInitialSettings 는 설치 위저드에서 받은 설정 초기값을 system_settings 에 저장합니다.
func saveInitialSettings(database *sqlx.DB, payload setupPayload, adminID uint64) error {
	values := map[string]string{
		"server_timezone": payload.Timezone,
		"cookie_secure":   boolString(payload.CookieSecure),
		"slack_verify":    boolString(payload.slackVerify()),
	}
	for key, raw := range values {
		value, err := settings.Normalize(key, raw)
		if err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		if err := settings.Upsert(database, key, value, adminID); err != nil {
			return err
		}
	}
	// 초기 관리자(슈퍼관리자) — 미사용 계정 잠금에서 제외
	return bootstrap.SaveSuperAdmin(database, adminID)
}

func boolString(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

// setupFailure 는 finalize 단계 실패(HTTP 상태 + 사용자 메시지)입니다.
type setupFailure struct {
	status  int
	message string
}

// installSchemaAndAccount 는 설치 계정(없으면 서비스 계정)으로 스키마를 만들고,
// 요청 시 서비스 계정을 만들어 DML 권한을 줍니다. 스키마를 새로 만들었으면 true 를 돌려줍니다.
func installSchemaAndAccount(payload setupPayload) (bool, *setupFailure) {
	installer, closeInstaller, err := openInstallDatabase(payload, true)
	if err != nil {
		who := "서비스 계정"
		if payload.InstallUser != "" {
			who = "설치 계정"
		}
		return false, &setupFailure{fiber.StatusBadRequest, fmt.Sprintf("%s DB 연결 실패: %v", who, err)}
	}
	defer closeInstaller()

	execCtx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	inspection, err := InspectDatabase(execCtx, installer)
	if err != nil {
		return false, &setupFailure{fiber.StatusInternalServerError, fmt.Sprintf("DB 상태 조회 실패: %v", err)}
	}

	created := false
	ddlHint := ""
	if payload.InstallUser == "" {
		ddlHint = " 서비스 계정에 DDL 권한이 없다면 설치 계정을 입력하세요."
	}
	switch {
	case inspection.State == DatabaseStateForeign:
		return false, &setupFailure{fiber.StatusUnprocessableEntity,
			"대상 DB 에 Bugle 이 아닌 다른 테이블이 존재합니다. 비어 있는 신규 DB 를 가리켜 주세요."}
	case inspection.State == DatabaseStateEmpty, !inspection.HasSettings:
		// 빈 DB → 전체 생성. 설치 표준 이전 Bugle DB → 없는 테이블(system_settings)만 생성(IF NOT EXISTS).
		if _, err := installer.ExecContext(execCtx, migrations.InitSQL); err != nil {
			return false, &setupFailure{fiber.StatusUnprocessableEntity, fmt.Sprintf("스키마 생성 실패: %v.%s", err, ddlHint)}
		}
		after, err := InspectDatabase(execCtx, installer)
		if err != nil || after.State != DatabaseStatePopulated || !after.HasSettings {
			return false, &setupFailure{fiber.StatusUnprocessableEntity, "스키마를 실행했지만 notice_schedules · system_settings 테이블을 확인하지 못했습니다."}
		}
		created = inspection.State == DatabaseStateEmpty
	}

	if payload.CreateServiceAccount {
		if err := ensureServiceAccount(execCtx, installer, payload); err != nil {
			return created, &setupFailure{fiber.StatusInternalServerError, fmt.Sprintf("서비스 계정 준비 실패: %v", err)}
		}
	}
	return created, nil
}

// ensureServiceAccount 는 서비스 계정이 없으면 만들고, 메타DB 에 DML 권한만 부여합니다.
// 식별자는 validateConnection 에서 정규식으로 검사한 값만 들어옵니다. 비밀번호는 interpolateParams 로 이스케이프됩니다.
// 이미 있는 계정의 비밀번호는 바꾸지 않습니다(이후 verifyServiceAccount 가 입력한 비밀번호로 접속을 확인).
func ensureServiceAccount(ctx context.Context, installer *sqlx.DB, payload setupPayload) error {
	account := fmt.Sprintf("'%s'@'%s'", payload.User, payload.ServiceAccountHost)
	if _, err := installer.ExecContext(ctx, "CREATE USER IF NOT EXISTS "+account+" IDENTIFIED BY ?", payload.Password); err != nil {
		return fmt.Errorf("CREATE USER: %w", err)
	}
	grant := fmt.Sprintf("GRANT SELECT, INSERT, UPDATE, DELETE ON `%s`.* TO %s", payload.Database, account)
	if _, err := installer.ExecContext(ctx, grant); err != nil {
		return fmt.Errorf("GRANT: %w", err)
	}
	return nil
}

// verifyServiceAccount 는 서비스 계정으로 접속해 스키마를 읽을 수 있는지,
// 기존 마스터 키가 있으면 이번 패스프레이즈로 풀리는지 확인합니다.
func verifyServiceAccount(payload setupPayload) *setupFailure {
	database, closeDatabase, err := openServiceDatabase(payload)
	if err != nil {
		return &setupFailure{fiber.StatusBadRequest, fmt.Sprintf("서비스 계정 DB 연결 실패: %v", err)}
	}
	defer closeDatabase()

	storedKey, err := bootstrap.ReadEncryptionKey(database)
	if err != nil {
		return &setupFailure{fiber.StatusUnprocessableEntity, fmt.Sprintf("서비스 계정으로 system_settings 를 읽을 수 없습니다(권한 확인): %v", err)}
	}
	if err := secret.VerifyMasterKeyPassphrase(storedKey, payload.passphrase()); err != nil {
		return &setupFailure{fiber.StatusUnprocessableEntity,
			"이 DB 에는 이미 다른 패스프레이즈로 보호된 데이터가 있습니다. 처음 설치할 때 쓴 패스프레이즈를 입력하세요."}
	}
	return nil
}

// applyBootstrapAdmin 은 초기 관리자를 users 에 등록합니다.
//
//   - 같은 이메일의 활성 계정(delete_yn=0)이 있으면 ADMIN · 승인 · 사용 상태로 올립니다.
//   - 없으면 privileges_type='ADMIN', verify_yn=1 로 새로 만듭니다. otp_code 는 NULL 이라
//     첫 로그인 때 OTP 등록 화면으로 들어갑니다.
//
// users.email 에 UNIQUE 키가 없어 ON DUPLICATE KEY 대신 조회 후 분기합니다.
func applyBootstrapAdmin(database *sqlx.DB, payload setupPayload) (uint64, error) {
	execCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	email := payload.BootstrapAdminEmail
	name := payload.BootstrapAdminName
	if name == "" {
		name = email
		if at := strings.Index(email, "@"); at > 0 {
			name = email[:at]
		}
	}
	var organization *string
	if payload.BootstrapAdminOrganization != "" {
		organization = &payload.BootstrapAdminOrganization
	}

	var ids []uint64
	if err := database.SelectContext(execCtx, &ids,
		"SELECT id FROM users WHERE email = ? AND delete_yn = 0 ORDER BY id", email); err != nil {
		return 0, fmt.Errorf("관리자 조회 실패: %w", err)
	}
	if len(ids) > 0 {
		_, err := database.ExecContext(execCtx,
			"UPDATE users SET privileges_type = 'ADMIN', verify_yn = 1, use_yn = 1, locked_yn = 0, lock_reason = NULL, login_fail_count = 0, inactive_base_dt = NOW() WHERE id = ?", ids[0])
		return ids[0], err
	}
	res, err := database.ExecContext(execCtx,
		`INSERT INTO users (user_name, email, organization, privileges_type, verify_yn, use_yn, delete_yn)
		 VALUES (?, ?, ?, 'ADMIN', 1, 1, 0)`, name, email, organization)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if id < 0 {
		return 0, fmt.Errorf("잘못된 사용자 ID: %d", id)
	}
	return uint64(id), nil // #nosec G115 -- 바로 위에서 음수를 걸렀습니다.
}
