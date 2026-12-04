package template

import "github.com/gofiber/fiber/v3"

// RegisterRoutes 는 템플릿 관리 라우트를 등록합니다.
func RegisterRoutes(r fiber.Router, h *TemplateHandler) {
	r.Get("/templates", h.HandleShowTemplatePage)
	r.Post("/templates", h.HandleCreateTemplate)
	r.Get("/templates/edit/:id", h.HandleShowEditTemplatePage)
	r.Post("/templates/edit/:id", h.HandleUpdateTemplate)
	r.Post("/templates/delete/:id", h.HandleDeleteTemplate)
}
