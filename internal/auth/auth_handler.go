package auth

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/session"
	log "github.com/sirupsen/logrus" // (logrus 표준 사용)

	"harbinger/internal/flash"
)

// AuthHandler 는 인증 관련 HTTP 라우트(가입/로그인/OTP/관리자) 를 처리합니다.
// 라우트 등록은 internal/auth/routes.go 의 RegisterPublicRoutes / RegisterProtectedRoutes /
// RegisterAdminRoutes 를 통해 일괄 위임됩니다.
type AuthHandler struct {
	service *Service
	store   *session.Store
}

// NewAuthHandler 는 AuthHandler 의 생성자입니다.
// service: 인증 비즈니스 로직, store: fiber 세션 스토어 (MySQL 백엔드).
func NewAuthHandler(service *Service, store *session.Store) *AuthHandler {
	return &AuthHandler{
		service: service,
		store:   store,
	}
}

// HandleShowRegisterPage 는 'GET /auth/register' — 회원가입 폼 페이지를 렌더합니다.
func (h *AuthHandler) HandleShowRegisterPage(c *fiber.Ctx) error {
	return c.Render("register", fiber.Map{
		"Title": "Harbinger | 회원가입",
		// (에러는 POST 핸들러가 직접 전달하므로 FlashError 제거)
	}, "layout")
}

// setThemeCookie 는 사용자 테마 선호를 클라이언트가 즉시 읽을 수 있도록 쿠키에 저장합니다.
// HttpOnly=false 로 설정하므로 JS(layout head 의 FOUC 방지 스크립트) 가 첫 페인트 전에 읽을 수 있습니다.
func setThemeCookie(c *fiber.Ctx, theme string) {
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
func clearThemeCookie(c *fiber.Ctx) {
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
func (h *AuthHandler) HandleSetThemePref(c *fiber.Ctx) error {
	type form struct {
		Theme string `form:"theme"`
	}
	f := new(form)
	if err := c.BodyParser(f); err != nil {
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
func (h *AuthHandler) HandleExtendSession(c *fiber.Ctx) error {
	sess, err := h.store.Get(c)
	if err != nil {
		log.Errorf("세션 가져오기 실패 (extend): %v", err)
		return c.SendStatus(fiber.StatusUnauthorized)
	}
	sess.SetExpiry(sessionExtendMinutes * time.Minute)
	if err := sess.Save(); err != nil {
		log.Errorf("세션 연장 저장 실패: %v", err)
		return c.SendStatus(fiber.StatusInternalServerError)
	}
	return c.JSON(fiber.Map{"ok": true, "extended_until_minutes": sessionExtendMinutes})
}

// sessionExtendMinutes 는 [연장] 버튼 한 번에 늘리는 세션 만료 시간(분)입니다 (미들웨어 sliding renewal 과 같은 값).
const sessionExtendMinutes = 30

// HandleRegister (수정: 에러 발생 시 Render 사용)
func (h *AuthHandler) HandleRegister(c *fiber.Ctx) error {
	type registerForm struct {
		UserName     string `form:"user_name"`
		Email        string `form:"email"`
		Organization string `form:"organization"`
	}
	form := new(registerForm)

	if err := c.BodyParser(form); err != nil {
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
			"FlashError": "가입 실패: " + err.Error(), // (에러 메시지 전달)
			"Form":       form,                       // (입력한 폼 데이터 다시 전달)
		}, "layout")
	}

	// Slack 검증을 끈 환경(HARBINGER_SIGNUP_SLACK_VERIFY=false)은 관리자 승인 대기 안내로.
	if !approved {
		return c.Redirect("/auth/register/pending")
	}

	// (자동 승인 정책) 가입 즉시 활성화되므로 바로 로그인 페이지로 안내.
	flash.Success(c, h.store, "가입이 완료되었습니다. 등록한 이메일로 로그인하세요.")
	return c.Redirect("/auth/login")
}

// HandleRegisterPending 은 'GET /auth/register/pending' — 관리자 승인 대기 안내.
// HARBINGER_SIGNUP_SLACK_VERIFY=false 로 가입했거나 레거시 사용자(verify_yn=false)일 때 보입니다.
func (h *AuthHandler) HandleRegisterPending(c *fiber.Ctx) error {
	return c.Render("register_pending", fiber.Map{
		"Title": "Harbinger | 가입 신청 완료",
	}, "layout")
}

// HandleShowLoginPage 는 'GET /auth/login' — 로그인 폼.
// 가입 직후 redirect 로 들어온 flash_success/flash_error 토스트도 함께 노출.
func (h *AuthHandler) HandleShowLoginPage(c *fiber.Ctx) error {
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
func (h *AuthHandler) HandleLogin(c *fiber.Ctx) error {
	type loginForm struct {
		Email string `form:"email"`
	}
	form := new(loginForm)
	if err := c.BodyParser(form); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("입력 값이 올바르지 않습니다.")
	}

	status, user, err := h.service.CheckLoginStatus(form.Email)
	if err != nil {
		return c.Render("login", fiber.Map{
			"Title": "Harbinger | 로그인",
			"Error": "로그인 처리 중 서버 오류가 발생했습니다.",
		}, "layout")
	}

	sess, err := h.store.Get(c)
	if err != nil {
		log.Errorf("세션 가져오기 실패: %v", err)
		return c.Status(fiber.StatusInternalServerError).SendString("세션 오류")
	}

	switch status {
	case StatusUserNotFound:
		return c.Render("login", fiber.Map{
			"Title": "Harbinger | 로그인",
			"Error": "등록되지 않은 이메일입니다.",
		}, "layout")

	case StatusDeactivated:
		log.Infof("로그인 거부: 비활성 계정 (%s)", form.Email)
		return c.Render("login", fiber.Map{
			"Title": "Harbinger | 로그인",
			"Error": "비활성화된 계정입니다. 관리자에게 문의해 주세요.",
		}, "layout")

	case StatusPendingVerification:
		log.Infof("로그인 거부: 승인 대기 (%s)", form.Email)
		return c.Render("login", fiber.Map{
			"Title": "Harbinger | 로그인",
			"Error": "계정이 아직 관리자 승인 대기 중입니다. 승인 후 다시 시도해 주세요.",
		}, "layout")

	case StatusRequiresOtpSetup:
		sess.Set("otp_setup_email", user.Email)
		if err := sess.Save(); err != nil {
			log.Errorf("세션 저장 실패 (otp_setup): %v", err)
			return c.Status(fiber.StatusInternalServerError).SendString("세션 저장 오류")
		}
		log.Infof("세션 저장: 'otp_setup_email' = %s", user.Email)
		return c.Redirect("/auth/setup-otp")

	case StatusRequiresOtp:
		sess.Set("otp_verify_email", user.Email)
		if err := sess.Save(); err != nil {
			log.Errorf("세션 저장 실패 (otp_verify): %v", err)
			return c.Status(fiber.StatusInternalServerError).SendString("세션 저장 오류")
		}
		log.Infof("세션 저장: 'otp_verify_email' = %s", user.Email)
		return c.Redirect("/auth/verify-otp")

	default:
		return c.Status(fiber.StatusInternalServerError).SendString("알 수 없는 로그인 상태")
	}
}

// HandleShowSetupOTP 는 'GET /auth/setup-otp' — TOTP 비밀키를 새로 생성해
// QR 코드와 함께 화면에 표시. 비밀키는 세션에 임시 저장 후 검증 단계에서 확정.
func (h *AuthHandler) HandleShowSetupOTP(c *fiber.Ctx) error {
	sess, err := h.store.Get(c)
	if err != nil {
		log.Errorf("세션 가져오기 실패 (setup-otp): %v", err)
		return c.Redirect("/auth/login")
	}

	emailInterface := sess.Get("otp_setup_email")
	if emailInterface == nil {
		log.Warn("'otp_setup_email' 세션 값이 없습니다.")
		return c.Redirect("/auth/login")
	}
	email := emailInterface.(string)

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
		return c.Render("login", fiber.Map{"Error": "OTP 생성 실패"}, "layout")
	}

	// Fiber v2 의 Session.Save() 는 세션 객체를 풀에 반납하므로 한 요청에서 한 번만 호출합니다.
	// (두 번 호출하면 두 번째에서 nil 포인터 패닉 → 서버 프로세스 종료)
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

func (h *AuthHandler) HandleProcessSetupOTP(c *fiber.Ctx) error {
	type otpForm struct {
		OtpToken string `form:"otp_token"`
	}
	form := new(otpForm)
	if err := c.BodyParser(form); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("입력 값이 올바르지 않습니다.")
	}

	sess, err := h.store.Get(c)
	if err != nil {
		log.Errorf("세션 가져오기 실패 (process-setup-otp): %v", err)
		return c.Redirect("/auth/login")
	}

	email := sess.Get("otp_setup_email")
	secret := sess.Get("otp_setup_secret")

	if email == nil || secret == nil {
		log.Warn("OTP 등록 세션 값이 없습니다. (email 또는 secret 누락)")
		return c.Redirect("/auth/login")
	}
	emailStr := email.(string)
	secretStr := secret.(string)

	isValid := h.service.ValidateOTP(form.OtpToken, secretStr)

	if !isValid {
		log.Warnf("OTP 코드 검증 실패: %s", emailStr)
		sess.Set("flash_error", "인증 코드가 올바르지 않습니다. 다시 시도해 주세요.")
		if err := sess.Save(); err != nil {
			log.Errorf("플래시 에러 저장 실패: %v", err)
		}
		return c.Redirect("/auth/setup-otp")
	}

	err = h.service.FinalizeOTPSetup(emailStr, secretStr)
	if err != nil {
		log.Errorf("FinalizeOTPSetup 서비스 실패: %v", err)
		return c.Status(fiber.StatusInternalServerError).SendString("OTP 저장 중 오류 발생")
	}

	user, err := h.service.store.GetUserByEmail(emailStr)
	if user == nil || err != nil {
		log.Errorf("OTP 등록 후 사용자 정보 조회 실패: %v", err)
		return c.Redirect("/auth/login")
	}

	sess.Delete("otp_setup_email")
	sess.Delete("otp_setup_secret")
	sess.Set("logged_in_email", user.Email)
	sess.Set("user_id", user.ID)
	sess.Set("user_name", user.UserName)
	sess.Set("privileges_type", user.PrivilegesType)
	if err := sess.Save(); err != nil {
		log.Errorf("최종 로그인 세션 저장 실패: %v", err)
	}

	setThemeCookie(c, user.ThemePref)
	log.Infof("최초 OTP 등록 및 로그인 성공: %s", emailStr)

	return c.Redirect("/dashboard")
}

// HandleProcessSetupOTP 는 'POST /auth/setup-otp' — 사용자가 입력한 6자리 코드를
// 세션의 임시 비밀키와 검증한 뒤 통과 시 DB(otp_code) 에 영구 저장하고 로그인 처리.
// HandleProcessSetupOTP 정의는 위 함수 (HandleShowSetupOTP 다음) 입니다.

// HandleShowVerifyOTP 는 'GET /auth/verify-otp' — 등록된 OTP 사용자의 6자리 코드 입력 폼.
func (h *AuthHandler) HandleShowVerifyOTP(c *fiber.Ctx) error {
	sess, err := h.store.Get(c)
	if err != nil {
		log.Errorf("세션 가져오기 실패 (show-verify-otp): %v", err)
		return c.Redirect("/auth/login")
	}

	emailInterface := sess.Get("otp_verify_email")
	if emailInterface == nil {
		log.Warn("'otp_verify_email' 세션 값이 없습니다.")
		return c.Redirect("/auth/login")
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
func (h *AuthHandler) HandleProcessVerifyOTP(c *fiber.Ctx) error {
	type otpForm struct {
		OtpToken string `form:"otp_token"`
	}
	form := new(otpForm)
	if err := c.BodyParser(form); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("입력 값이 올바르지 않습니다.")
	}

	sess, err := h.store.Get(c)
	if err != nil {
		log.Errorf("세션 가져오기 실패 (process-verify-otp): %v", err)
		return c.Redirect("/auth/login")
	}

	email := sess.Get("otp_verify_email")
	if email == nil {
		log.Warn("OTP 인증 세션 값이 없습니다. (email 누락)")
		return c.Redirect("/auth/login")
	}
	emailStr := email.(string)

	user, err := h.service.store.GetUserByEmail(emailStr)
	if user == nil || err != nil || user.OtpCode == nil {
		log.Errorf("OTP 인증 중 사용자/OTP코드를 찾을 수 없음: %s", emailStr)
		return c.Redirect("/auth/login")
	}
	secretStr := *user.OtpCode

	isValid := h.service.ValidateOTP(form.OtpToken, secretStr)

	if !isValid {
		log.Warnf("일반 OTP 코드 검증 실패: %s", emailStr)
		sess.Set("flash_error", "인증 코드가 올바르지 않습니다.")
		if err := sess.Save(); err != nil {
			log.Errorf("플래시 에러 저장 실패: %v", err)
		}
		return c.Redirect("/auth/verify-otp")
	}

	// 최근 로그인 시각 기록 — 관리자 화면 표시용이라 실패해도 로그인은 막지 않습니다.
	if err := h.service.RecordLogin(user.ID); err != nil {
		log.Warnf("최근 로그인 시각 기록 실패 (%s): %v", emailStr, err)
	}

	sess.Delete("otp_verify_email")
	sess.Set("logged_in_email", emailStr)
	sess.Set("user_id", user.ID)
	sess.Set("user_name", user.UserName)
	sess.Set("privileges_type", user.PrivilegesType)
	if err := sess.Save(); err != nil {
		log.Errorf("최종 로그인 세션 저장 실패: %v", err)
	}

	setThemeCookie(c, user.ThemePref)
	log.Infof("일반 OTP 인증 및 로그인 성공: %s", emailStr)

	return c.Redirect("/dashboard")
}

// HandleLogout 은 'GET /auth/logout' — 세션 파기 + 테마 쿠키 클리어.
func (h *AuthHandler) HandleLogout(c *fiber.Ctx) error {
	sess, err := h.store.Get(c)
	if err != nil {
		log.Errorf("로그아웃: 세션 가져오기 실패: %v", err)
		return c.Redirect("/auth/login")
	}

	if err := sess.Destroy(); err != nil {
		log.Errorf("로그아웃: 세션 파기 실패: %v", err)
		return c.Status(500).SendString("로그아웃 처리 중 오류 발생")
	}
	clearThemeCookie(c)
	log.Info("사용자 로그아웃 성공")

	return c.Redirect("/auth/login")
}

// --- 관리자 기능 ---

// adminUsersRedirect 는 관리자 사용자 조작 후 돌아갈 경로를 만듭니다.
// tab 쿼리를 붙여 리다이렉트 후에도 조작한 탭이 열린 상태를 유지합니다.
// (tab 값은 화이트리스트로 제한 — 사용자 입력이 Location 헤더에 그대로 들어가지 않게 함)
func adminUsersRedirect(c *fiber.Ctx) string {
	if c.Query("tab") == "pending" {
		return "/admin/users?tab=pending"
	}
	return "/admin/users?tab=verified"
}

// HandleShowAdminPage 는 'GET /admin/users' — 승인 대기/승인된 사용자 목록 페이지.
// AdminOnlyMiddleware 가 ADMIN 권한을 강제합니다.
func (h *AuthHandler) HandleShowAdminPage(c *fiber.Ctx) error {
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
		"CsrfToken":      c.Locals("csrf_token"),
		"FlashSuccess":   flashSuccess,
		"FlashError":     flashError,
	}, "layout")
}

// setAdminFlash 는 관리자 조작 결과를 플래시 메시지로 기록합니다.
// ErrNoChange(이미 그 상태임)는 실패가 아니므로 안내(success) 로 분류합니다.
func (h *AuthHandler) setAdminFlash(c *fiber.Ctx, err error, action, successMsg string) {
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
func adminTargetID(c *fiber.Ctx) (uint64, error) {
	id, err := c.ParamsInt("id")
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("유효하지 않은 사용자 ID입니다")
	}
	return uint64(id), nil
}

// HandleApproveUser 는 'POST /admin/approve/:id' — 승인 대기 사용자를 활성화 (verify_yn=true).
// 자동승인 정책 도입 후엔 거의 호출되지 않지만 레거시 사용자가 있을 때를 위해 유지.
func (h *AuthHandler) HandleApproveUser(c *fiber.Ctx) error {
	targetID, err := adminTargetID(c)
	if err != nil {
		return c.Status(400).SendString(err.Error())
	}

	adminRole := c.Locals("user_role").(string)
	adminID := c.Locals("user_id").(uint64)

	err = h.service.ApproveUser(adminRole, adminID, targetID)
	h.setAdminFlash(c, err, "승인",
		"사용자(ID: "+strconv.FormatUint(targetID, 10)+")가 성공적으로 승인되었습니다.")

	return c.Redirect("/admin/users")
}

// HandleChangePrivilege 는 'POST /admin/privilege' — 사용자 권한을 ADMIN/USERS 로 변경.
func (h *AuthHandler) HandleChangePrivilege(c *fiber.Ctx) error {
	type privilegeForm struct {
		UserID  uint64 `form:"user_id"`
		NewRole string `form:"new_role"`
	}
	form := new(privilegeForm)
	if err := c.BodyParser(form); err != nil {
		return c.Status(400).SendString("권한 변경 폼 입력이 잘못되었습니다.")
	}

	adminRole := c.Locals("user_role").(string)
	adminID := c.Locals("user_id").(uint64)

	err := h.service.ChangeUserPrivilege(adminRole, adminID, form.UserID, form.NewRole)
	h.setAdminFlash(c, err, "권한 변경",
		"사용자(ID: "+strconv.FormatUint(form.UserID, 10)+")의 권한이 "+form.NewRole+"(으)로 변경되었습니다.")

	return c.Redirect(adminUsersRedirect(c))
}

// HandleDeactivateUser 는 'POST /admin/users/deactivate/:id' — 계정을 비활성화합니다.
// 로그인만 차단되며 사용자 row 와 등록한 공지/템플릿/봇/채널은 그대로 보존됩니다.
// (등록된 공지는 스케줄대로 계속 발송됩니다)
func (h *AuthHandler) HandleDeactivateUser(c *fiber.Ctx) error {
	return h.handleSetActive(c, false)
}

// HandleActivateUser 는 'POST /admin/users/activate/:id' — 비활성 계정을 다시 활성화합니다.
func (h *AuthHandler) HandleActivateUser(c *fiber.Ctx) error {
	return h.handleSetActive(c, true)
}

func (h *AuthHandler) handleSetActive(c *fiber.Ctx, active bool) error {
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
	h.setAdminFlash(c, err, action,
		"사용자(ID: "+strconv.FormatUint(targetID, 10)+") 계정을 "+action+"했습니다.")

	return c.Redirect(adminUsersRedirect(c))
}

// HandleDeleteUser 는 'POST /admin/users/delete/:id' — 사용자 계정을 삭제합니다.
// 실제 동작은 row DELETE 가 아닌 익명화입니다 (Service.DeleteUser 주석 참고).
// '비활성 상태 + 본인 아님' 조건은 서비스가 검증합니다.
func (h *AuthHandler) HandleDeleteUser(c *fiber.Ctx) error {
	targetID, err := adminTargetID(c)
	if err != nil {
		return c.Status(400).SendString(err.Error())
	}

	adminRole := c.Locals("user_role").(string)
	adminID := c.Locals("user_id").(uint64)

	counts, err := h.service.DeleteUser(adminRole, adminID, targetID)

	// 리소스는 삭제를 막지 않으므로, 남아있는 것이 무엇인지 관리자에게 알려줍니다.
	msg := "사용자(ID: " + strconv.FormatUint(targetID, 10) + ")의 개인정보를 삭제했습니다."
	if counts.Total() > 0 {
		msg += " 이 사용자가 등록한 " + describeResourceCount(counts) +
			"은 그대로 유지되며 작성자만 '" + AnonymizedUserName + "'으로 표시됩니다."
	}
	h.setAdminFlash(c, err, "계정 삭제", msg)

	return c.Redirect(adminUsersRedirect(c))
}
