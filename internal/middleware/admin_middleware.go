package middleware

import (
	"log"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
)

// AdminOnlyMiddleware 는 ADMIN 권한이 필요한 라우트의 추가 가드입니다.
// AuthMiddleware 가 먼저 실행되어 c.Locals("user_role") 이 채워져 있어야 합니다.
// ADMIN 이 아니면 /dashboard 로 redirect 됩니다.
func AdminOnlyMiddleware(store *session.Store) fiber.Handler {

	return func(c fiber.Ctx) error {
		// 1. (AuthMiddleware가 이미 실행했다고 가정하고) c.Locals에서 역할을 가져옵니다.
		roleInterface := c.Locals("user_role")

		// 2. 역할이 없거나 'ADMIN'이 아닌 경우
		if roleInterface == nil || roleInterface.(string) != "ADMIN" {
			log.Printf("[WARN] [Admin] 권한 없는 접근 (Role: %v, Path: %s)", roleInterface, c.Path())
			
			// (참고: 에러 페이지 대신 대시보드로 리다"이렉트)
			return c.Redirect().To("/dashboard") 
		}

		// 3. (ADMIN 확인) 다음 핸들러로 통과
		log.Printf("[INFO] [Admin] 관리자 접근 허용 (Path: %s)", c.Path())
		return c.Next()
	}
}