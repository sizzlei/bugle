package dashboard

import "github.com/gofiber/fiber/v2"

// RegisterRoutes 는 대시보드 라우트를 등록합니다.
func RegisterRoutes(r fiber.Router, h *DashboardHandler) {
	r.Get("/dashboard", h.HandleShowDashboard)
}
