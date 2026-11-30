package notice

import "github.com/gofiber/fiber/v3"

// RegisterRoutes 는 공지 관리 라우트를 등록합니다.
func RegisterRoutes(r fiber.Router, h *NoticeHandler) {
	r.Get("/notices", h.HandleShowNoticePage)
	r.Get("/notices/new", h.HandleShowCreateNoticePage)
	r.Post("/notices", h.HandleCreateNotice)
	r.Get("/notices/edit/:id", h.HandleShowEditNoticePage)
	r.Post("/notices/edit/:id", h.HandleUpdateNotice)
	r.Post("/notices/delete/:id", h.HandleDeleteNotice)
	r.Post("/notices/test/:id", h.HandleTestSendNotice)
	r.Get("/notices/history/:id", h.HandleShowNoticeHistoryPage)
}
