package middleware

import (
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	log "github.com/sirupsen/logrus"

	"bugle/internal/runtimeenv"
)

// 정적 자산 / 헬스체크 / 비인증 라우트는 AuthMiddleware 를 통과시킴.
// (Group 의 prefix 가 "/" 이라 일부 경로에서 미들웨어가 호출되는 경우의 안전망)
func isAuthBypassed(path string) bool {
	if path == "/health" || path == "/" {
		return true
	}
	return strings.HasPrefix(path, "/public/") ||
		strings.HasPrefix(path, "/auth/login") ||
		strings.HasPrefix(path, "/auth/register") ||
		strings.HasPrefix(path, "/auth/setup-otp") ||
		strings.HasPrefix(path, "/auth/verify-otp")
}

// 세션 sliding renewal — 인증된 요청의 만료 시각을 설정 「세션 유휴 만료」(runtimeenv.SessionIdle, 기본 60분)로 다시 연장합니다.

// sessionRenewEvery 는 만료 연장을 세션 저장소(MySQL fiber_sessions)에 저장하는 최소 간격입니다.
// 요청마다 저장하면 화면 이동 · htmx 요청 수만큼 세션 DB 쓰기가 생기므로, 마지막 연장 뒤
// 이 시간이 지났을 때만 저장합니다. 그 사이 요청은 마지막 저장 때의 만료로 유효하며,
// 실제 만료는 마지막 활동 뒤 (유휴 만료 - 1분) ~ 유휴 만료가 됩니다.
const sessionRenewEvery = 60 * time.Second

// sessionRenewedAt 은 만료를 마지막으로 연장 · 저장한 시각(unix)을 담는 세션 키입니다.
const sessionRenewedAt = "renewed_at"

// activeRecheckEvery 는 로그인된 사용자의 활성 상태(use_yn)를 DB 로 재확인하는 주기입니다.
// 매 요청마다 조회하면 부담이 크므로, 세션에 마지막 확인 시각을 남겨 이 간격으로만 조회합니다.
// 관리자가 계정을 비활성화하면 최대 이 시간 안에 강제 로그아웃됩니다.
const activeRecheckEvery = 60 * time.Second

// IsUserActiveFunc 는 사용자 ID 로 계정 활성 여부를 조회하는 함수입니다.
// auth.Store.IsUserActive 를 main 에서 주입합니다 (middleware → auth 패키지 의존 회피).
type IsUserActiveFunc func(userID uint64) (bool, error)

// sessionActiveCheckedAt 은 활성 여부를 마지막으로 DB 확인한 시각(unix)을 담는 세션 키입니다.
const sessionActiveCheckedAt = "active_checked_at"

// localsAuthChecked 는 이 요청에서 AuthMiddleware 확인을 이미 통과했다는 요청 단위 표시입니다.
// cmd/bugle/server.go 의 Group("/") 미들웨어는 모든 경로에 걸려 /admin/* 는 AuthMiddleware 를 두 번 지나는데,
// 두 번째는 세션 DB 읽기 · 쓰기 없이 넘깁니다. 확인을 통과했을 때만 남기므로 실패한 요청은 해당 없음.
const localsAuthChecked = "auth_checked"

// redirectToLogin 은 로그인 화면으로 보냅니다.
// HTMX 요청은 페이지 전체 교체 대신 HX-Redirect 헤더로 부드럽게 이동시킵니다.
func redirectToLogin(c fiber.Ctx) error {
	if c.Get("HX-Request") != "" {
		c.Set("HX-Redirect", "/auth/login")
		return c.SendStatus(fiber.StatusUnauthorized)
	}
	return c.Redirect().To("/auth/login")
}

// markIfDue 는 세션 key 에 남긴 마지막 시각(unix)으로부터 every 가 지났는지 판단하고,
// 지났다면 그 시각을 현재로 갱신합니다 (세션이 바뀌므로 호출자가 저장해야 합니다).
func markIfDue(sess *session.Session, key string, every time.Duration) bool {
	now := time.Now()

	if v := sess.Get(key); v != nil {
		if last, ok := v.(int64); ok && now.Sub(time.Unix(last, 0)) < every {
			return false
		}
	}

	sess.Set(key, now.Unix())
	return true
}

// activeRecheckDue 는 활성 여부를 다시 확인할 시점인지 판단하고, 그렇다면 확인 시각을 현재로 갱신합니다.
func activeRecheckDue(sess *session.Session) bool {
	return markIfDue(sess, sessionActiveCheckedAt, activeRecheckEvery)
}

// renewDue 는 만료 연장을 저장할 시점인지 판단하고, 그렇다면 연장 시각을 현재로 갱신합니다.
func renewDue(sess *session.Session) bool {
	return markIfDue(sess, sessionRenewedAt, sessionRenewEvery)
}

// AuthMiddleware 는 모든 보호 라우트의 진입 가드입니다.
//   - 세션에 logged_in_email/user_id/privileges_type 이 없으면 /auth/login 으로 redirect
//   - HTMX 요청은 HX-Redirect 헤더 + 401 응답으로 클라이언트에서 부드럽게 이동
//   - 세션 정보(email/id/role/name)를 c.Locals 로 노출 → 핸들러가 바로 사용 가능
//   - sliding renewal: sessionRenewEvery 간격으로 만료를 유휴 만료 설정값으로 연장 · 저장 (매 요청 저장 X)
//   - activeRecheckEvery 주기로 계정 활성 여부(use_yn)를 재확인해 비활성 계정 세션을 파기
//
// isActive 가 nil 이면 활성 재검증을 건너뜁니다.
func AuthMiddleware(store *session.Store, isActive IsUserActiveFunc) fiber.Handler {
	return func(c fiber.Ctx) error {
		if isAuthBypassed(c.Path()) {
			return c.Next()
		}
		if c.Locals(localsAuthChecked) == true {
			return c.Next() // 같은 요청에서 이미 확인함 (/admin/* 이중 가드)
		}

		sess, err := store.Get(c)
		if err != nil {
			log.WithError(err).Warn("미들웨어: 세션 조회 실패")
			return c.Redirect().To("/auth/login")
		}
		defer sess.Release() // v3: 세션 객체를 풀에 돌려줌(자동 반환 없음)

		emailInterface := sess.Get("logged_in_email")
		userIDInterface := sess.Get("user_id")
		roleInterface := sess.Get("privileges_type")

		if emailInterface == nil || userIDInterface == nil || roleInterface == nil {
			log.WithField("path", c.Path()).Info("미들웨어: 로그인되지 않은 접근")
			return redirectToLogin(c)
		}

		// 계정 활성 여부 주기적 재확인 — 관리자가 비활성화/삭제한 계정의 기존 세션을 끊습니다.
		// 확인 시각을 갱신했으면 아래에서 반드시 저장합니다 (안 하면 매 요청 users 조회).
		recheckMarked := false
		if isActive != nil {
			userID := userIDInterface.(uint64)
			if activeRecheckDue(sess) {
				recheckMarked = true
				active, err := isActive(userID)
				if err != nil {
					// DB 조회 실패 시엔 통과시킵니다 (일시 장애로 전체 로그아웃되는 것을 방지).
					log.WithError(err).Warn("미들웨어: 계정 활성 여부 확인 실패 — 통과 처리")
				} else if !active {
					log.WithFields(log.Fields{"user_id": userID, "email": emailInterface}).
						Info("미들웨어: 비활성 계정 세션 파기")
					if err := sess.Destroy(); err != nil {
						log.WithError(err).Warn("미들웨어: 비활성 계정 세션 파기 실패")
					}
					return redirectToLogin(c)
				}
			}
		}

		c.Locals("user_email", emailInterface.(string))
		c.Locals("user_id", userIDInterface.(uint64))
		c.Locals("user_role", roleInterface.(string))
		// 화면의 세션 만료 경고(layout)가 쓰는 유휴 만료(분)
		c.Locals("sessionIdleMinutes", int(runtimeenv.SessionIdle().Minutes()))

		// user_name 은 nil-safe (구버전 세션 호환): 없으면 이메일 앞부분으로 폴백.
		if v := sess.Get("user_name"); v != nil {
			c.Locals("user_name", v.(string))
		} else {
			email := emailInterface.(string)
			fallback := email
			if at := strings.Index(email, "@"); at > 0 {
				fallback = email[:at]
			}
			c.Locals("user_name", fallback)
		}

		// sliding renewal: 활성 사용자의 세션을 자동 연장 — 마지막 연장 뒤 sessionRenewEvery 가 지났거나
		// 활성 확인 시각을 갱신했을 때만 저장합니다 (그 사이 요청은 저장 없이 통과).
		// renewDue 를 먼저 불러 저장할 때 연장 시각도 함께 남깁니다.
		if renewDue(sess) || recheckMarked {
			sess.SetIdleTimeout(runtimeenv.SessionIdle())
			if err := sess.Save(); err != nil {
				log.WithError(err).Warn("미들웨어: 세션 만료 갱신 저장 실패")
			}
		}

		c.Locals(localsAuthChecked, true)
		return c.Next()
	}
}
