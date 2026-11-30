package auth

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/csrf"
	"github.com/gofiber/fiber/v3/middleware/session"
	log "github.com/sirupsen/logrus" // (logrus 표준 사용)

	"harbinger/internal/audit"
	"harbinger/internal/flash"
	"harbinger/internal/runtimeenv"
)

// AuthHandler 는 인증 관련 HTTP 라우트(가입/로그인/OTP/관리자) 를 처리합니다.
// 라우트 등록은 internal/auth/routes.go 의 RegisterPublicRoutes / RegisterProtectedRoutes /
// RegisterAdminRoutes 를 통해 일괄 위임됩니다.
type AuthHandler struct {
	service *Service
	store   *session.Store
	audit   *audit.Store
}

// NewAuthHandler 는 AuthHandler 의 생성자입니다.
// service: 인증 비즈니스 로직, store: fiber 세션 스토어 (MySQL 백엔드), auditStore: 감사 로그.
func NewAuthHandler(service *Service, store *session.Store, auditStore *audit.Store) *AuthHandler {
	return &AuthHandler{
		service: service,
		store:   store,
		audit:   auditStore,
	}
}

// loginBlockedMessage 는 미등록 · 비활성 · 승인 대기 · 잠김 계정에 공통으로 보여주는 문구입니다.
// 어떤 이메일이 등록되어 있는지 화면 문구로 구분되지 않게 합니다(상세 사유는 서버 로그 · 감사 로그에만).
const loginBlockedMessage = "로그인할 수 없습니다. 이메일을 확인하거나, 가입 · 승인 · 잠금 상태는 관리자에게 문의하세요."

// lockedMessage 는 연속 실패로 계정이 잠긴 직후 보여주는 문구입니다.
const lockedMessage = "인증 코드를 여러 번 잘못 입력해 계정이 잠겼습니다. 관리자에게 잠금 해제를 요청하세요."

// renderLogin 은 로그인 화면을 오류 문구와 함께 다시 그립니다.
func renderLogin(c fiber.Ctx, msg string) error {
	return c.Render("login", fiber.Map{
		"Title": "Harbinger | 로그인",
		"Error": msg,
	}, "layout")
}

// auditUser 는 로그인 전 단계(세션 Locals 가 없는 요청)에서 사용자 기준 감사 로그를 남깁니다.
func (h *AuthHandler) auditUser(c fiber.Ctx, user *User, email, action, detail string) {
	if h.audit == nil {
		return
	}
	ev := audit.Event{Action: action, TargetType: "USER", Detail: detail, ActorEmail: email, IP: c.IP()}
	if user != nil {
		ev.ActorID = user.ID
		ev.ActorEmail = user.Email
		ev.TargetID = strconv.FormatUint(user.ID, 10)
	}
	h.audit.Record(ev)
}

// adminAudit 는 관리자 조작을 감사 로그에 남깁니다(행위자는 세션 Locals).
func (h *AuthHandler) adminAudit(c fiber.Ctx, action string, targetID uint64, detail string) {
	if h.audit == nil {
		return
	}
	h.audit.Log(c, action, "USER", strconv.FormatUint(targetID, 10), detail)
}

// recordFailure 는 OTP · 인증 코드 실패를 계정에 누적하고, 잠기면 true 를 돌려줍니다.
func (h *AuthHandler) recordFailure(c fiber.Ctx, user *User, detail string) bool {
	locked, err := h.service.RecordLoginFailure(user.ID)
	if err != nil {
		log.Errorf("로그인 실패 기록 실패 (%s): %v", user.Email, err)
	}
	h.auditUser(c, user, user.Email, audit.ActionLoginFail, detail)
	if locked {
		log.Warnf("연속 실패로 계정 잠금: %s", user.Email)
		h.auditUser(c, user, user.Email, audit.ActionLoginLocked,
			fmt.Sprintf("연속 실패 %d회", runtimeenv.LoginMaxFailures()))
	}
	return locked
}

// completeLogin 은 인증을 통과한 사용자를 로그인 상태로 만듭니다.
// 세션 ID 를 새로 발급해(세션 고정 방지) 로그인 전 단계의 키를 지우고 로그인 키를 넣은 뒤 한 번만 저장합니다.
func (h *AuthHandler) completeLogin(c fiber.Ctx, sess *session.Session, user *User, detail string) error {
	if err := h.service.RecordLoginSuccess(user.ID); err != nil {
		log.Warnf("로그인 성공 기록 실패 (%s): %v", user.Email, err)
	}
	if err := sess.Regenerate(); err != nil {
		log.Errorf("세션 ID 재발급 실패 (%s): %v", user.Email, err)
		return c.Status(fiber.StatusInternalServerError).SendString("세션 오류")
	}
	for _, k := range preLoginKeys {
		sess.Delete(k)
	}
	sess.Set("logged_in_email", user.Email)
	sess.Set("user_id", user.ID)
	sess.Set("user_name", user.UserName)
	sess.Set("privileges_type", user.PrivilegesType)
	if err := sess.Save(); err != nil {
		log.Errorf("최종 로그인 세션 저장 실패: %v", err)
		return c.Status(fiber.StatusInternalServerError).SendString("세션 저장 오류")
	}
	setThemeCookie(c, user.ThemePref)
	h.auditUser(c, user, user.Email, audit.ActionLoginSuccess, detail)
	return c.Redirect().To("/dashboard")
}

// preLoginKeys 는 로그인 전 단계에서만 쓰는 세션 키입니다(로그인 완료 시 지웁니다).
var preLoginKeys = []string{
	"otp_setup_email", "otp_setup_secret", "otp_setup_verified", "otp_verify_email",
	"slack_code_hash", "slack_code_expires", "slack_code_attempts", "slack_code_sent_at", "flash_error", "flash_info",
}

// HandleShowRegisterPage 는 'GET /auth/register' — 회원가입 폼 페이지를 렌더합니다.
func (h *AuthHandler) HandleShowRegisterPage(c fiber.Ctx) error {
	return c.Render("register", fiber.Map{
		"Title": "Harbinger | 회원가입",
		// (에러는 POST 핸들러가 직접 전달하므로 FlashError 제거)
	}, "layout")
}

// setThemeCookie 는 사용자 테마 선호를 클라이언트가 즉시 읽을 수 있도록 쿠키에 저장합니다.
// HttpOnly=false 로 설정하므로 JS(layout head 의 FOUC 방지 스크립트) 가 첫 페인트 전에 읽을 수 있습니다.
func setThemeCookie(c fiber.Ctx, theme string) {
	if theme != "light" && theme != "dark" {
		theme = "light"
	}
	c.Cookie(&fiber.Cookie{
		Name:     "harbinger_theme",
		Value:    theme,
		Path:     "/",
		MaxAge:   60 * 60 * 24 * 365, // 1년
		HTTPOnly: false,
		SameSite: "Lax",
	})
}

// clearThemeCookie 는 로그아웃 시 호출되어 테마 쿠키를 즉시 만료시킵니다.
// (다른 사용자가 같은 브라우저로 로그인할 때 이전 사용자의 테마가 잔존하지 않도록)
func clearThemeCookie(c fiber.Ctx) {
	c.Cookie(&fiber.Cookie{
		Name:     "harbinger_theme",
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HTTPOnly: false,
		SameSite: "Lax",
	})
}

// HandleSetThemePref 는 'POST /api/me/theme' 요청을 처리합니다 (테마 토글).
// body: theme=light|dark
func (h *AuthHandler) HandleSetThemePref(c fiber.Ctx) error {
	type form struct {
		Theme string `form:"theme"`
	}
	f := new(form)
	if err := c.Bind().Body(f); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid input"})
	}
	if f.Theme != "light" && f.Theme != "dark" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "theme must be 'light' or 'dark'"})
	}

	userID := c.Locals("user_id").(uint64)
	if err := h.service.UpdateThemePref(userID, f.Theme); err != nil {
		log.WithError(err).Error("테마 갱신 실패")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "update failed"})
	}
	setThemeCookie(c, f.Theme)
	return c.JSON(fiber.Map{"ok": true, "theme": f.Theme})
}

// HandleExtendSession 은 인증된 사용자의 세션 만료를 즉시 30분 연장합니다.
// 클라이언트 idle 모달의 [연장] 버튼 → POST /auth/extend.
// AuthMiddleware 는 만료 연장을 1분 간격으로만 저장하므로, 버튼을 누르면 여기서 직접
// 30분 연장 · 저장합니다 (화면의 "세션이 30분 연장되었습니다" 안내와 맞춤).
func (h *AuthHandler) HandleExtendSession(c fiber.Ctx) error {
	sess, err := h.store.Get(c)
	if err != nil {
		log.Errorf("세션 가져오기 실패 (extend): %v", err)
		return c.SendStatus(fiber.StatusUnauthorized)
	}
	defer sess.Release() // v3: 세션 객체를 풀에 돌려줌(자동 반환 없음)
	sess.SetIdleTimeout(sessionExtendMinutes * time.Minute)
	if err := sess.Save(); err != nil {
		log.Errorf("세션 연장 저장 실패: %v", err)
		return c.SendStatus(fiber.StatusInternalServerError)
	}
	return c.JSON(fiber.Map{"ok": true, "extended_until_minutes": sessionExtendMinutes})
}

// sessionExtendMinutes 는 [연장] 버튼 한 번에 늘리는 세션 만료 시간(분)입니다 (미들웨어 sliding renewal 과 같은 값).
const sessionExtendMinutes = 30

// HandleRegister (수정: 에러 발생 시 Render 사용)
func (h *AuthHandler) HandleRegister(c fiber.Ctx) error {
	type registerForm struct {
		UserName     string `form:"user_name"`
		Email        string `form:"email"`
		Organization string `form:"organization"`
	}
	form := new(registerForm)

	if err := c.Bind().Body(form); err != nil {
		log.Warnf("회원가입 폼 파싱 실패: %v", err)
		return c.Status(fiber.StatusBadRequest).SendString("입력 값이 올바르지 않습니다.")
	}
	if form.Email == "" || form.UserName == "" {
		return c.Status(fiber.StatusBadRequest).SendString("필수 값을 입력하세요.")
	}
	log.Infof("신규 가입 요청 (핸들러): %s", form.Email)

	// 2. 서비스 호출 (Slack 이메일 검증 포함)
	approved, err := h.service.RegisterUser(RegisterRequest{
		UserName:     form.UserName,
		Email:        form.Email,
		Organization: form.Organization,
	})

	// (수정) 3. 에러 발생 시, 'Render'를 사용하여 폼 데이터와 에러 메시지 전달
	if err != nil {
		log.Warnf("가입 처리 실패: %v", err)
		// (Redirect 대신 Render 사용)
		return c.Render("register", fiber.Map{
			"Title":      "Harbinger | 회원가입",
			"FlashError": "가입 실패: " + err.Error(), // 서비스가 사용자용 문구만 돌려줍니다(DB 오류는 일반 문구)
			"Form":       form,                    // (입력한 폼 데이터 다시 전달)
		}, "layout")
	}

	if h.audit != nil {
		detail := "Slack 확인으로 자동 승인"
		if !approved {
			detail = "관리자 승인 대기"
		}
		h.audit.Record(audit.Event{Action: audit.ActionRegister, TargetType: "USER", ActorEmail: form.Email, Detail: detail, IP: c.IP()})
	}

	// Slack 본인 확인을 끈 환경은 관리자 승인 대기 안내로.
	if !approved {
		return c.Redirect().To("/auth/register/pending")
	}

	// (자동 승인 정책) 가입 즉시 활성화되므로 바로 로그인 페이지로 안내.
	flash.Success(c, h.store, "가입이 완료되었습니다. 등록한 이메일로 로그인하세요.")
	return c.Redirect().To("/auth/login")
}

// HandleRegisterPending 은 'GET /auth/register/pending' — 관리자 승인 대기 안내.
// Slack 본인 확인(slack_verify)을 끈 상태로 가입했거나 레거시 사용자(verify_yn=false)일 때 보입니다.
func (h *AuthHandler) HandleRegisterPending(c fiber.Ctx) error {
	return c.Render("register_pending", fiber.Map{
		"Title": "Harbinger | 가입 신청 완료",
	}, "layout")
}

// HandleShowLoginPage 는 'GET /auth/login' — 로그인 폼.
// 가입 직후 redirect 로 들어온 flash_success/flash_error 토스트도 함께 노출.
func (h *AuthHandler) HandleShowLoginPage(c fiber.Ctx) error {
	// 가입 직후 redirect로 들어온 flash_success 토스트 노출용
	flashSuccess, flashError := flash.Pop(c, h.store)

	return c.Render("login", fiber.Map{
		"Title":        "Harbinger | 로그인",
		"FlashSuccess": flashSuccess,
		"FlashError":   flashError,
	}, "layout")
}

// HandleLogin 은 'POST /auth/login' — 이메일 입력 후 OTP 등록/인증으로 분기합니다.
//   - StatusUserNotFound        : 등록되지 않은 이메일
//   - StatusDeactivated         : 관리자가 비활성화한 계정 → 로그인 차단
//   - StatusPendingVerification : 관리자 승인 대기 (자동승인 정책 도입 후엔 거의 발생 X)
//   - StatusRequiresOtpSetup    : 최초 로그인 → OTP 등록 화면으로
//   - StatusRequiresOtp         : 일반 로그인 → OTP 인증 화면으로
func (h *AuthHandler) HandleLogin(c fiber.Ctx) error {
	type loginForm struct {
		Email string `form:"email"`
	}
	form := new(loginForm)
	if err := c.Bind().Body(form); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("입력 값이 올바르지 않습니다.")
	}

	status, user, err := h.service.CheckLoginStatus(form.Email)
	if err != nil {
		return renderLogin(c, "로그인 처리 중 서버 오류가 발생했습니다.")
	}

	sess, err := h.store.Get(c)
	if err != nil {
		log.Errorf("세션 가져오기 실패: %v", err)
		return c.Status(fiber.StatusInternalServerError).SendString("세션 오류")
	}
	defer sess.Release() // v3: 세션 객체를 풀에 돌려줌(자동 반환 없음)

	switch status {
	case StatusUserNotFound, StatusDeactivated, StatusPendingVerification, StatusLocked:
		reason := map[LoginStatus]string{
			StatusUserNotFound:        "미등록 이메일",
			StatusDeactivated:         "비활성 계정",
			StatusPendingVerification: "승인 대기",
			StatusLocked:              "잠긴 계정",
		}[status]
		h.auditUser(c, user, form.Email, audit.ActionLoginBlocked, reason)
		return renderLogin(c, loginBlockedMessage)

	case StatusRequiresOtpSetup:
		// OTP 를 처음 등록(또는 관리자 초기화 후 재등록)하는 사용자.
		// 관리자 발급 등록 코드 · Slack DM 인증 코드로 본인 확인을 먼저 해야 OTP QR 을 보여줍니다(NeedsIdentityCheck).
		// 등록 코드가 없고 Slack 도 꺼져 있으면 가입을 관리자가 승인한 것이 본인 확인입니다.
		for _, k := range preLoginKeys {
			sess.Delete(k)
		}
		sess.Set("otp_setup_email", user.Email)
		next := "/auth/setup-otp"
		if h.service.NeedsIdentityCheck(user) {
			next = "/auth/verify"
		} else {
			sess.Set("otp_setup_verified", true)
		}
		if err := sess.Save(); err != nil {
			log.Errorf("세션 저장 실패 (otp_setup): %v", err)
			return c.Status(fiber.StatusInternalServerError).SendString("세션 저장 오류")
		}
		return c.Redirect().To(next)

	case StatusRequiresOtp:
		sess.Set("otp_verify_email", user.Email)
		if err := sess.Save(); err != nil {
			log.Errorf("세션 저장 실패 (otp_verify): %v", err)
			return c.Status(fiber.StatusInternalServerError).SendString("세션 저장 오류")
		}
		return c.Redirect().To("/auth/verify-otp")

	default:
		return c.Status(fiber.StatusInternalServerError).SendString("알 수 없는 로그인 상태")
	}
}

// --- OTP 등록 전 본인 확인 (관리자 발급 등록 코드 · Slack DM 인증 코드) ---

// slackResendInterval 은 Slack 인증 코드 재발송 최소 간격입니다.
const slackResendInterval = 60 * time.Second

// noEnrollCodeMessage 는 본인 확인 수단이 없을 때 안내 문구입니다.
const noEnrollCodeMessage = "등록 코드가 없거나 만료 · 무효가 되었습니다. 관리자에게 등록 코드를 요청하세요."

// verifySession 은 본인 확인 단계의 세션 · 사용자를 읽습니다. 진행할 수 없으면 user 가 nil 입니다.
func (h *AuthHandler) verifySession(c fiber.Ctx) (*session.Session, *User, string) {
	sess, err := h.store.Get(c)
	if err != nil {
		return nil, nil, ""
	}
	email, _ := sess.Get("otp_setup_email").(string)
	if email == "" {
		return sess, nil, ""
	}
	user, err := h.service.store.GetUserByEmail(email)
	if err != nil || !user.CanLogin() || user.OtpCode != nil {
		return sess, nil, email
	}
	return sess, user, email
}

// markVerified 는 본인 확인을 마친 세션을 OTP 등록 단계로 넘깁니다.
func markVerified(sess *session.Session) error {
	for _, k := range []string{"slack_code_hash", "slack_code_expires", "slack_code_attempts", "slack_code_sent_at"} {
		sess.Delete(k)
	}
	sess.Set("otp_setup_verified", true)
	return sess.Save()
}

// HandleShowVerify 는 'GET /auth/verify' — 관리자 등록 코드 입력 화면(Slack 이 켜져 있으면 Slack 인증 코드도).
// 상태를 바꾸지 않습니다(Slack 코드 발송은 POST /auth/verify/slack-send).
func (h *AuthHandler) HandleShowVerify(c fiber.Ctx) error {
	sess, user, email := h.verifySession(c)
	defer sess.Release() // nil 이어도 안전
	if sess == nil || user == nil {
		if sess != nil && email != "" {
			_ = sess.Destroy()
			return renderLogin(c, loginBlockedMessage)
		}
		return c.Redirect().To("/auth/login")
	}
	if v, _ := sess.Get("otp_setup_verified").(bool); v || !h.service.NeedsIdentityCheck(user) {
		if !v {
			if err := markVerified(sess); err != nil {
				return c.Status(fiber.StatusInternalServerError).SendString("세션 저장 오류")
			}
		}
		return c.Redirect().To("/auth/setup-otp")
	}

	errorMsg, _ := sess.Get("flash_error").(string)
	info, _ := sess.Get("flash_info").(string)
	sess.Delete("flash_error")
	sess.Delete("flash_info")
	slackSent := false
	if exp, _ := sess.Get("slack_code_expires").(int64); exp > time.Now().Unix() {
		slackSent = true
	}
	if err := sess.Save(); err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("세션 저장 오류")
	}

	slackOn := runtimeenv.SlackVerify()
	if errorMsg == "" && !slackOn && !user.EnrollCodeActive {
		errorMsg = noEnrollCodeMessage
	}
	return c.Render("verify_identity", fiber.Map{
		"Title":        "Harbinger | 본인 확인",
		"Email":        email,
		"Error":        errorMsg,
		"Info":         info,
		"SlackEnabled": slackOn,
		"SlackSent":    slackSent,
		"HasCode":      user.EnrollCode != nil,
		"TTL":          int(SlackCodeTTL.Minutes()),
	}, "layout")
}

// HandleProcessEnrollCode 는 'POST /auth/verify/code' — 관리자가 발급한 등록 코드를 확인합니다.
func (h *AuthHandler) HandleProcessEnrollCode(c fiber.Ctx) error {
	sess, user, email := h.verifySession(c)
	defer sess.Release() // nil 이어도 안전
	if sess == nil || user == nil {
		if sess != nil && email != "" {
			_ = sess.Destroy()
			return renderLogin(c, loginBlockedMessage)
		}
		return c.Redirect().To("/auth/login")
	}
	ok, invalidated, err := h.service.VerifyEnrollCode(user, c.FormValue("enroll_code"))
	if err != nil {
		log.Errorf("등록 코드 확인 실패 (%s): %v", email, err)
		return c.Status(fiber.StatusInternalServerError).SendString("처리 중 오류가 발생했습니다.")
	}
	if !ok {
		switch {
		case user.EnrollCode == nil || !user.EnrollCodeActive:
			sess.Set("flash_error", noEnrollCodeMessage)
		case invalidated:
			h.auditUser(c, user, email, audit.ActionEnrollCodeInvalid, fmt.Sprintf("연속 실패 %d회", runtimeenv.EnrollCodeMaxFailures()))
			sess.Set("flash_error", "등록 코드를 여러 번 잘못 입력해 코드가 무효가 되었습니다. 관리자에게 재발급을 요청하세요.")
		default:
			sess.Set("flash_error", "등록 코드가 올바르지 않습니다.")
		}
		if user.EnrollCode != nil && user.EnrollCodeActive {
			h.auditUser(c, user, email, audit.ActionEnrollCodeFail, "")
		}
		_ = sess.Save()
		return c.Redirect().To("/auth/verify")
	}
	h.auditUser(c, user, email, audit.ActionEnrollCodeUse, "")
	if err := markVerified(sess); err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("세션 저장 오류")
	}
	return c.Redirect().To("/auth/setup-otp")
}

// HandleSendSlackCode 는 'POST /auth/verify/slack-send' — Slack DM 으로 6자리 인증 코드를 보냅니다(60초 간격).
func (h *AuthHandler) HandleSendSlackCode(c fiber.Ctx) error {
	sess, user, email := h.verifySession(c)
	defer sess.Release() // nil 이어도 안전
	if sess == nil || user == nil || !runtimeenv.SlackVerify() {
		return c.Redirect().To("/auth/verify")
	}
	now := time.Now().Unix()
	sentAt, _ := sess.Get("slack_code_sent_at").(int64)
	if now-sentAt < int64(slackResendInterval.Seconds()) {
		sess.Set("flash_error", "잠시 후 다시 요청하세요.")
		_ = sess.Save()
		return c.Redirect().To("/auth/verify")
	}
	code, err := h.service.SendSlackVerificationCode(email)
	if err != nil {
		sess.Set("flash_error", "Slack 인증 코드를 보내지 못했습니다. 관리자에게 등록 코드를 요청하세요.")
	} else {
		sess.Set("slack_code_hash", HashCode(email, code))
		sess.Set("slack_code_expires", now+int64(SlackCodeTTL.Seconds()))
		sess.Set("slack_code_sent_at", now)
		sess.Set("slack_code_attempts", 0)
		sess.Set("flash_info", "Slack DM 으로 인증 코드를 보냈습니다.")
		h.auditUser(c, user, email, audit.ActionSlackCodeSent, "")
	}
	if err := sess.Save(); err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("세션 저장 오류")
	}
	return c.Redirect().To("/auth/verify")
}

// HandleProcessSlackCode 는 'POST /auth/verify/slack' — Slack 인증 코드를 확인합니다.
// 틀리면 계정 실패 횟수에 함께 누적되고(잠금 대상), 코드당 5회를 넘기면 코드를 폐기합니다.
func (h *AuthHandler) HandleProcessSlackCode(c fiber.Ctx) error {
	sess, user, email := h.verifySession(c)
	defer sess.Release() // nil 이어도 안전
	if sess == nil || user == nil {
		if sess != nil && email != "" {
			_ = sess.Destroy()
			return renderLogin(c, loginBlockedMessage)
		}
		return c.Redirect().To("/auth/login")
	}
	if !runtimeenv.SlackVerify() {
		return c.Redirect().To("/auth/verify")
	}

	hash, _ := sess.Get("slack_code_hash").(string)
	expires, _ := sess.Get("slack_code_expires").(int64)
	attempts, _ := sess.Get("slack_code_attempts").(int)

	if hash == "" || expires <= time.Now().Unix() {
		sess.Delete("slack_code_hash")
		sess.Delete("slack_code_expires")
		sess.Set("flash_error", "인증 코드가 없거나 만료되었습니다. 코드를 다시 받으세요.")
		_ = sess.Save()
		return c.Redirect().To("/auth/verify")
	}

	if !CodeMatches(hash, email, c.FormValue("code")) {
		attempts++
		h.auditUser(c, user, email, audit.ActionSlackCodeFail, fmt.Sprintf("%d회째", attempts))
		if h.recordFailure(c, user, "Slack 인증 코드 불일치") {
			_ = sess.Destroy()
			return renderLogin(c, lockedMessage)
		}
		if attempts >= SlackCodeMaxAttempts {
			sess.Delete("slack_code_hash")
			sess.Delete("slack_code_expires")
			sess.Set("flash_error", "인증 코드를 여러 번 잘못 입력해 코드가 폐기되었습니다. 코드를 다시 받으세요.")
		} else {
			sess.Set("slack_code_attempts", attempts)
			sess.Set("flash_error", "인증 코드가 올바르지 않습니다.")
		}
		_ = sess.Save()
		return c.Redirect().To("/auth/verify")
	}

	// Slack 확인으로 대신한 경우 남은 등록 코드도 지웁니다(1회용 의미 유지).
	if user.EnrollCode != nil {
		if err := h.service.ClearEnrollCode(user.ID); err != nil {
			log.Warnf("등록 코드 정리 실패 (%s): %v", email, err)
		}
	}
	h.auditUser(c, user, email, audit.ActionSlackCodeUse, "")
	if err := markVerified(sess); err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("세션 저장 오류")
	}
	return c.Redirect().To("/auth/setup-otp")
}

// HandleShowSetupOTP 는 'GET /auth/setup-otp' — TOTP 비밀키를 새로 생성해
// QR 코드와 함께 화면에 표시. 비밀키는 세션에 임시 저장 후 검증 단계에서 확정.
func (h *AuthHandler) HandleShowSetupOTP(c fiber.Ctx) error {
	sess, err := h.store.Get(c)
	if err != nil {
		log.Errorf("세션 가져오기 실패 (setup-otp): %v", err)
		return c.Redirect().To("/auth/login")
	}
	defer sess.Release() // v3: 세션 객체를 풀에 돌려줌(자동 반환 없음)

	emailInterface := sess.Get("otp_setup_email")
	if emailInterface == nil {
		log.Warn("'otp_setup_email' 세션 값이 없습니다.")
		return c.Redirect().To("/auth/login")
	}
	email := emailInterface.(string)
	if v, _ := sess.Get("otp_setup_verified").(bool); !v {
		// 본인 확인을 거치지 않은 세션은 QR 을 받을 수 없습니다.
		return c.Redirect().To("/auth/verify")
	}

	// flash_error 는 지우기만 하고, 아래 otp_setup_secret 과 함께 한 번에 저장합니다.
	flashError := sess.Get("flash_error")
	var errorMsg string
	if flashError != nil {
		errorMsg, _ = flashError.(string)
		sess.Delete("flash_error")
	}

	dbSecretKey, qrImageString, err := h.service.GenerateOTP(email)
	if err != nil {
		log.Errorf("GenerateOTP 서비스 실패: %v", err)
		return renderLogin(c, "OTP 생성에 실패했습니다.")
	}

	// 한 요청에서 Save 는 한 번만 호출합니다(v2 는 Save 가 세션을 풀에 반납해 두 번째 호출이 패닉했음.
	// v3 는 반납하지 않고 위 defer sess.Release() 가 반납하지만, 저장 횟수를 줄이려 같은 규칙을 유지합니다).
	sess.Set("otp_setup_secret", dbSecretKey)
	if err := sess.Save(); err != nil {
		log.Errorf("세션 저장 실패 (otp_setup_secret): %v", err)
		return c.Status(fiber.StatusInternalServerError).SendString("세션 저장 오류")
	}

	return c.Render("setup_otp", fiber.Map{
		"Title":       "Harbinger | OTP 등록",
		"Email":       email,
		"QRCodeImage": qrImageString,
		"Error":       errorMsg,
	}, "layout")
}

func (h *AuthHandler) HandleProcessSetupOTP(c fiber.Ctx) error {
	type otpForm struct {
		OtpToken string `form:"otp_token"`
	}
	form := new(otpForm)
	if err := c.Bind().Body(form); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("입력 값이 올바르지 않습니다.")
	}

	sess, err := h.store.Get(c)
	if err != nil {
		log.Errorf("세션 가져오기 실패 (process-setup-otp): %v", err)
		return c.Redirect().To("/auth/login")
	}
	defer sess.Release() // v3: 세션 객체를 풀에 돌려줌(자동 반환 없음)

	email := sess.Get("otp_setup_email")
	secret := sess.Get("otp_setup_secret")
	verified, _ := sess.Get("otp_setup_verified").(bool)

	if email == nil || secret == nil || !verified {
		log.Warn("OTP 등록 세션 값이 없습니다. (email · secret · 본인 확인 누락)")
		return c.Redirect().To("/auth/login")
	}
	emailStr := email.(string)
	secretStr := secret.(string)

	user, err := h.service.store.GetUserByEmail(emailStr)
	if user == nil || err != nil || !user.CanLogin() {
		sess.Destroy()
		return renderLogin(c, loginBlockedMessage)
	}

	if !h.service.ValidateOTP(form.OtpToken, secretStr) {
		log.Warnf("OTP 코드 검증 실패: %s", emailStr)
		if h.recordFailure(c, user, "OTP 등록 코드 불일치") {
			sess.Destroy()
			return renderLogin(c, lockedMessage)
		}
		sess.Set("flash_error", "인증 코드가 올바르지 않습니다. 다시 시도해 주세요.")
		if err := sess.Save(); err != nil {
			log.Errorf("플래시 에러 저장 실패: %v", err)
		}
		return c.Redirect().To("/auth/setup-otp")
	}

	if err := h.service.FinalizeOTPSetup(emailStr, secretStr); err != nil {
		log.Errorf("FinalizeOTPSetup 서비스 실패: %v", err)
		return c.Status(fiber.StatusInternalServerError).SendString("OTP 저장 중 오류 발생")
	}
	h.auditUser(c, user, emailStr, audit.ActionOTPEnroll, "")
	log.Infof("최초 OTP 등록 및 로그인 성공: %s", emailStr)
	return h.completeLogin(c, sess, user, "OTP 등록")
}

// HandleProcessSetupOTP 는 'POST /auth/setup-otp' — 사용자가 입력한 6자리 코드를
// 세션의 임시 비밀키와 검증한 뒤 통과 시 DB(otp_code) 에 영구 저장하고 로그인 처리.
// HandleProcessSetupOTP 정의는 위 함수 (HandleShowSetupOTP 다음) 입니다.

// HandleShowVerifyOTP 는 'GET /auth/verify-otp' — 등록된 OTP 사용자의 6자리 코드 입력 폼.
func (h *AuthHandler) HandleShowVerifyOTP(c fiber.Ctx) error {
	sess, err := h.store.Get(c)
	if err != nil {
		log.Errorf("세션 가져오기 실패 (show-verify-otp): %v", err)
		return c.Redirect().To("/auth/login")
	}
	defer sess.Release() // v3: 세션 객체를 풀에 돌려줌(자동 반환 없음)

	emailInterface := sess.Get("otp_verify_email")
	if emailInterface == nil {
		log.Warn("'otp_verify_email' 세션 값이 없습니다.")
		return c.Redirect().To("/auth/login")
	}
	email := emailInterface.(string)

	flashError := sess.Get("flash_error")
	var errorMsg string
	if flashError != nil {
		errorMsg = flashError.(string)
		sess.Delete("flash_error")
		if err := sess.Save(); err != nil {
			log.Errorf("플래시 에러 삭제 세션 저장 실패: %v", err)
		}
	}

	return c.Render("verify_otp", fiber.Map{
		"Title": "Harbinger | 2단계 인증",
		"Email": email,
		"Error": errorMsg,
	}, "layout")
}

// HandleProcessVerifyOTP 는 'POST /auth/verify-otp' — 입력 코드를 DB 에 저장된
// otp_code 와 검증. 통과 시 logged_in_email/user_id/user_name/privileges_type 을 세션에
// 저장하고, theme_pref 를 쿠키로 발급한 뒤 대시보드로 redirect.
func (h *AuthHandler) HandleProcessVerifyOTP(c fiber.Ctx) error {
	type otpForm struct {
		OtpToken string `form:"otp_token"`
	}
	form := new(otpForm)
	if err := c.Bind().Body(form); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("입력 값이 올바르지 않습니다.")
	}

	sess, err := h.store.Get(c)
	if err != nil {
		log.Errorf("세션 가져오기 실패 (process-verify-otp): %v", err)
		return c.Redirect().To("/auth/login")
	}
	defer sess.Release() // v3: 세션 객체를 풀에 돌려줌(자동 반환 없음)

	email := sess.Get("otp_verify_email")
	if email == nil {
		log.Warn("OTP 인증 세션 값이 없습니다. (email 누락)")
		return c.Redirect().To("/auth/login")
	}
	emailStr := email.(string)

	user, err := h.service.store.GetUserByEmail(emailStr)
	if user == nil || err != nil || user.OtpCode == nil {
		log.Errorf("OTP 인증 중 사용자/OTP코드를 찾을 수 없음: %s", emailStr)
		return c.Redirect().To("/auth/login")
	}
	if !user.CanLogin() {
		sess.Destroy()
		return renderLogin(c, loginBlockedMessage)
	}

	if !h.service.ValidateOTP(form.OtpToken, *user.OtpCode) {
		log.Warnf("일반 OTP 코드 검증 실패: %s", emailStr)
		if h.recordFailure(c, user, "OTP 불일치") {
			sess.Destroy()
			return renderLogin(c, lockedMessage)
		}
		sess.Set("flash_error", "인증 코드가 올바르지 않습니다.")
		if err := sess.Save(); err != nil {
			log.Errorf("플래시 에러 저장 실패: %v", err)
		}
		return c.Redirect().To("/auth/verify-otp")
	}

	log.Infof("일반 OTP 인증 및 로그인 성공: %s", emailStr)
	return h.completeLogin(c, sess, user, "OTP")
}

// HandleLogout 은 'POST /auth/logout' — 서버 세션 파기 + 테마 쿠키 클리어.
// 상태를 바꾸는 요청이므로 GET 으로 받지 않습니다(CSRF 토큰 필요).
func (h *AuthHandler) HandleLogout(c fiber.Ctx) error {
	sess, err := h.store.Get(c)
	if err != nil {
		log.Errorf("로그아웃: 세션 가져오기 실패: %v", err)
		return c.Redirect().To("/auth/login")
	}
	defer sess.Release() // v3: 세션 객체를 풀에 돌려줌(자동 반환 없음)
	if h.audit != nil {
		h.audit.Log(c, audit.ActionLogout, "", "", "")
	}
	if err := sess.Destroy(); err != nil {
		log.Errorf("로그아웃: 세션 파기 실패: %v", err)
		return c.Status(500).SendString("로그아웃 처리 중 오류 발생")
	}
	clearThemeCookie(c)
	return c.Redirect().To("/auth/login")
}

// --- 관리자 기능 ---

// adminUsersRedirect 는 관리자 사용자 조작 후 돌아갈 경로를 만듭니다.
// tab 쿼리를 붙여 리다이렉트 후에도 조작한 탭이 열린 상태를 유지합니다.
// (tab 값은 화이트리스트로 제한 — 사용자 입력이 Location 헤더에 그대로 들어가지 않게 함)
func adminUsersRedirect(c fiber.Ctx) string {
	if c.Query("tab") == "pending" {
		return "/admin/users?tab=pending"
	}
	return "/admin/users?tab=verified"
}

// HandleShowAdminPage 는 'GET /admin/users' — 승인 대기/승인된 사용자 목록 페이지.
// AdminOnlyMiddleware 가 ADMIN 권한을 강제합니다.
func (h *AuthHandler) HandleShowAdminPage(c fiber.Ctx) error {
	// 1. 플래시 메시지 읽기 (세션을 못 읽으면 안내만 생략)
	flashSuccess, flashError := flash.Pop(c, h.store)

	// 2. 서비스 호출 (미승인/승인 사용자 목록 + 소유 리소스 건수 병렬 조회)
	adminRole := c.Locals("user_role").(string)
	data, err := h.service.GetAdminPageData(adminRole)
	if err != nil {
		log.Errorf("관리자 페이지 사용자 조회 실패: %v", err)
		return c.Status(500).SendString("데이터 조회 중 오류 발생")
	}

	// 3. (수정) Locals에서 UserRole 가져오기
	userEmail := c.Locals("user_email").(string)
	adminID := c.Locals("user_id").(uint64)

	// 4. 'admin_users.html' 뷰(View) 렌더링
	return c.Render("admin_users", fiber.Map{
		"Title":          "Harbinger | 사용자 승인 관리",
		"UserEmail":      userEmail,
		"UserRole":       adminRole,           // (layout.html이 사용할 수 있도록 역할 전달)
		"CurrentUserID":  adminID,             // 본인 계정에는 조작 버튼을 노출하지 않기 위함
		"PendingUsers":   data.PendingUsers,   // 승인 대기 목록
		"VerifiedUsers":  data.VerifiedUsers,  // 승인된 사용자 목록
		"ResourceCounts": data.ResourceCounts, // 사용자 ID → 소유 리소스 건수
		"ActiveTab":      c.Query("tab"),      // "verified" 면 승인된 사용자 탭을 열어둠
		"CsrfToken":      csrf.TokenFromContext(c),
		"FlashSuccess":   flashSuccess,
		"FlashError":     flashError,
	}, "layout")
}

// setAdminFlash 는 관리자 조작 결과를 플래시 메시지로 기록합니다.
// ErrNoChange(이미 그 상태임)는 실패가 아니므로 안내(success) 로 분류합니다.
func (h *AuthHandler) setAdminFlash(c fiber.Ctx, err error, action, successMsg string) {
	switch {
	case err == nil:
		flash.Success(c, h.store, successMsg)
	case errors.Is(err, ErrNoChange):
		// "이미 USERS 권한입니다: 변경할 내용이 없습니다" → 뒷부분은 내부용이라 잘라냄
		flash.Success(c, h.store, strings.TrimSuffix(err.Error(), ": "+ErrNoChange.Error()))
	default:
		log.Errorf("%s 실패: %v", action, err)
		flash.Error(c, h.store, action+" 실패: "+err.Error())
	}
}

// adminTargetID 는 URL 파라미터 :id 를 사용자 ID 로 파싱합니다.
func adminTargetID(c fiber.Ctx) (uint64, error) {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("유효하지 않은 사용자 ID입니다")
	}
	return uint64(id), nil
}

// HandleApproveUser 는 'POST /admin/approve/:id' — 승인 대기 사용자를 활성화 (verify_yn=true).
// 자동승인 정책 도입 후엔 거의 호출되지 않지만 레거시 사용자가 있을 때를 위해 유지.
func (h *AuthHandler) HandleApproveUser(c fiber.Ctx) error {
	targetID, err := adminTargetID(c)
	if err != nil {
		return c.Status(400).SendString(err.Error())
	}

	adminRole := c.Locals("user_role").(string)
	adminID := c.Locals("user_id").(uint64)

	err = h.service.ApproveUser(adminRole, adminID, targetID)
	if err == nil {
		h.adminAudit(c, audit.ActionUserApprove, targetID, "")
	}
	h.setAdminFlash(c, err, "승인",
		"사용자(ID: "+strconv.FormatUint(targetID, 10)+")가 성공적으로 승인되었습니다.")

	return c.Redirect().To("/admin/users")
}

// HandleChangePrivilege 는 'POST /admin/privilege' — 사용자 권한을 ADMIN/USERS 로 변경.
func (h *AuthHandler) HandleChangePrivilege(c fiber.Ctx) error {
	type privilegeForm struct {
		UserID  uint64 `form:"user_id"`
		NewRole string `form:"new_role"`
	}
	form := new(privilegeForm)
	if err := c.Bind().Body(form); err != nil {
		return c.Status(400).SendString("권한 변경 폼 입력이 잘못되었습니다.")
	}

	adminRole := c.Locals("user_role").(string)
	adminID := c.Locals("user_id").(uint64)

	err := h.service.ChangeUserPrivilege(adminRole, adminID, form.UserID, form.NewRole)
	if err == nil {
		h.adminAudit(c, audit.ActionUserPrivilege, form.UserID, "→ "+form.NewRole)
	}
	h.setAdminFlash(c, err, "권한 변경",
		"사용자(ID: "+strconv.FormatUint(form.UserID, 10)+")의 권한이 "+form.NewRole+"(으)로 변경되었습니다.")

	return c.Redirect().To(adminUsersRedirect(c))
}

// HandleDeactivateUser 는 'POST /admin/users/deactivate/:id' — 계정을 비활성화합니다.
// 로그인만 차단되며 사용자 row 와 등록한 공지/템플릿/봇/채널은 그대로 보존됩니다.
// (등록된 공지는 스케줄대로 계속 발송됩니다)
func (h *AuthHandler) HandleDeactivateUser(c fiber.Ctx) error {
	return h.handleSetActive(c, false)
}

// HandleActivateUser 는 'POST /admin/users/activate/:id' — 비활성 계정을 다시 활성화합니다.
func (h *AuthHandler) HandleActivateUser(c fiber.Ctx) error {
	return h.handleSetActive(c, true)
}

func (h *AuthHandler) handleSetActive(c fiber.Ctx, active bool) error {
	targetID, err := adminTargetID(c)
	if err != nil {
		return c.Status(400).SendString(err.Error())
	}

	action := "비활성화"
	if active {
		action = "활성화"
	}

	adminRole := c.Locals("user_role").(string)
	adminID := c.Locals("user_id").(uint64)

	err = h.service.SetUserActive(adminRole, adminID, targetID, active)
	if err == nil {
		act := audit.ActionUserDeactivate
		if active {
			act = audit.ActionUserActivate
		}
		h.adminAudit(c, act, targetID, "")
	}
	h.setAdminFlash(c, err, action,
		"사용자(ID: "+strconv.FormatUint(targetID, 10)+") 계정을 "+action+"했습니다.")

	return c.Redirect().To(adminUsersRedirect(c))
}

// HandleDeleteUser 는 'POST /admin/users/delete/:id' — 사용자 계정을 삭제합니다.
// 실제 동작은 row DELETE 가 아닌 익명화입니다 (Service.DeleteUser 주석 참고).
// '비활성 상태 + 본인 아님' 조건은 서비스가 검증합니다.
func (h *AuthHandler) HandleDeleteUser(c fiber.Ctx) error {
	targetID, err := adminTargetID(c)
	if err != nil {
		return c.Status(400).SendString(err.Error())
	}

	adminRole := c.Locals("user_role").(string)
	adminID := c.Locals("user_id").(uint64)

	counts, err := h.service.DeleteUser(adminRole, adminID, targetID)
	if err == nil {
		h.adminAudit(c, audit.ActionUserDelete, targetID, "익명화")
	}

	// 리소스는 삭제를 막지 않으므로, 남아있는 것이 무엇인지 관리자에게 알려줍니다.
	msg := "사용자(ID: " + strconv.FormatUint(targetID, 10) + ")의 개인정보를 삭제했습니다."
	if counts.Total() > 0 {
		msg += " 이 사용자가 등록한 " + describeResourceCount(counts) +
			"은 그대로 유지되며 작성자만 '" + AnonymizedUserName + "'으로 표시됩니다."
	}
	h.setAdminFlash(c, err, "계정 삭제", msg)

	return c.Redirect().To(adminUsersRedirect(c))
}

// HandleUnlockUser 는 'POST /admin/users/unlock/:id' — 연속 실패로 잠긴 계정을 풉니다.
func (h *AuthHandler) HandleUnlockUser(c fiber.Ctx) error {
	targetID, err := adminTargetID(c)
	if err != nil {
		return c.Status(400).SendString(err.Error())
	}
	adminRole := c.Locals("user_role").(string)
	adminID := c.Locals("user_id").(uint64)

	target, err := h.service.UnlockUser(adminRole, adminID, targetID)
	if err == nil {
		h.adminAudit(c, audit.ActionUserUnlock, targetID, "")
	}
	name := "ID: " + strconv.FormatUint(targetID, 10)
	if target != nil {
		name = target.Email
	}
	h.setAdminFlash(c, err, "잠금 해제", "사용자("+name+")의 로그인 잠금을 해제했습니다.")
	return c.Redirect().To(adminUsersRedirect(c))
}

// renderEnrollCode 는 발급한 등록 코드를 한 번만 보여 주는 화면입니다(리다이렉트 · 플래시 · 세션에 남기지 않음).
func (h *AuthHandler) renderEnrollCode(c fiber.Ctx, target *User, code, reason string) error {
	c.Set(fiber.HeaderCacheControl, "no-store")
	return c.Render("admin_enroll_code", fiber.Map{
		"Title":     "Harbinger | 등록 코드 발급",
		"UserEmail": c.Locals("user_email"),
		"UserRole":  c.Locals("user_role"),
		"Target":    target,
		"Code":      code,
		"Reason":    reason,
		"TTLHours":  int(runtimeenv.EnrollCodeTTL().Hours()),
		"MaxFail":   runtimeenv.EnrollCodeMaxFailures(),
	}, "layout")
}

// HandleResetUserOTP 는 'POST /admin/users/otp-reset/:id' — OTP 를 초기화하고 1회용 등록 코드를 발급합니다(기기 분실 등).
// 다음 로그인에 등록 코드(또는 Slack 인증 코드)로 본인 확인 후 OTP 를 다시 등록합니다. 잠금도 함께 풉니다.
func (h *AuthHandler) HandleResetUserOTP(c fiber.Ctx) error {
	targetID, err := adminTargetID(c)
	if err != nil {
		return c.Status(400).SendString(err.Error())
	}
	adminRole := c.Locals("user_role").(string)
	adminID := c.Locals("user_id").(uint64)

	target, code, err := h.service.ResetUserOTP(adminRole, adminID, targetID)
	if err != nil {
		h.setAdminFlash(c, err, "OTP 초기화", "")
		return c.Redirect().To(adminUsersRedirect(c))
	}
	h.adminAudit(c, audit.ActionUserOTPReset, targetID, "")
	h.adminAudit(c, audit.ActionEnrollCodeIssue, targetID, "OTP 초기화")
	return h.renderEnrollCode(c, target, code, "OTP 를 초기화했습니다.")
}

// HandleIssueEnrollCode 는 'POST /admin/users/enroll-code/:id' — OTP 미등록 계정에 등록 코드를 발급 · 재발급합니다.
func (h *AuthHandler) HandleIssueEnrollCode(c fiber.Ctx) error {
	targetID, err := adminTargetID(c)
	if err != nil {
		return c.Status(400).SendString(err.Error())
	}
	adminRole := c.Locals("user_role").(string)
	adminID := c.Locals("user_id").(uint64)

	reissue := false
	target, code, err := h.service.IssueEnrollCode(adminRole, adminID, targetID)
	if err != nil {
		h.setAdminFlash(c, err, "등록 코드 발급", "")
		return c.Redirect().To(adminUsersRedirect(c))
	}
	if target.EnrollCode != nil {
		reissue = true
	}
	detail := "발급"
	if reissue {
		detail = "재발급(이전 코드 무효)"
	}
	h.adminAudit(c, audit.ActionEnrollCodeIssue, targetID, detail)
	return h.renderEnrollCode(c, target, code, "등록 코드를 "+detail+"했습니다.")
}
