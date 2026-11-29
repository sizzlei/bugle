package auth

import "github.com/gofiber/fiber/v2"

// RegisterPublicRoutes 는 인증 불필요한 /auth/* 라우트를 등록합니다.
func RegisterPublicRoutes(r fiber.Router, h *AuthHandler) {
	g := r.Group("/auth")
	g.Get("/register", h.HandleShowRegisterPage)
	g.Post("/register", h.HandleRegister)
	g.Get("/register/pending", h.HandleRegisterPending)
	g.Get("/login", h.HandleShowLoginPage)
	g.Post("/login", h.HandleLogin)
	g.Get("/verify", h.HandleShowVerify)
	g.Post("/verify/code", h.HandleProcessEnrollCode)
	g.Post("/verify/slack-send", h.HandleSendSlackCode)
	g.Post("/verify/slack", h.HandleProcessSlackCode)
	g.Get("/setup-otp", h.HandleShowSetupOTP)
	g.Post("/setup-otp", h.HandleProcessSetupOTP)
	g.Get("/verify-otp", h.HandleShowVerifyOTP)
	g.Post("/verify-otp", h.HandleProcessVerifyOTP)
}

// RegisterProtectedRoutes 는 인증된 사용자만 접근하는 라우트(로그아웃 등)를 등록합니다.
func RegisterProtectedRoutes(r fiber.Router, h *AuthHandler) {
	r.Post("/auth/logout", h.HandleLogout)
	r.Post("/auth/extend", h.HandleExtendSession)
	r.Post("/api/me/theme", h.HandleSetThemePref)
}

// RegisterAdminRoutes 는 ADMIN 전용 사용자 관리 라우트를 등록합니다.
func RegisterAdminRoutes(r fiber.Router, h *AuthHandler) {
	r.Get("/users", h.HandleShowAdminPage)
	r.Post("/approve/:id", h.HandleApproveUser)
	r.Post("/privilege", h.HandleChangePrivilege)

	// 계정 제거 — 비활성화(복구 가능)가 기본, 비활성 상태에서만 삭제(익명화) 가능.
	r.Post("/users/deactivate/:id", h.HandleDeactivateUser)
	r.Post("/users/activate/:id", h.HandleActivateUser)
	r.Post("/users/delete/:id", h.HandleDeleteUser)

	// 로그인 잠금 해제 · OTP 초기화
	r.Post("/users/unlock/:id", h.HandleUnlockUser)
	r.Post("/users/otp-reset/:id", h.HandleResetUserOTP)
	r.Post("/users/enroll-code/:id", h.HandleIssueEnrollCode)
}
