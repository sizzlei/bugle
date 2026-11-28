package slackbot

import "github.com/gofiber/fiber/v2"

// RegisterRoutes 는 Slack 봇 관리 라우트를 등록합니다.
func RegisterRoutes(r fiber.Router, h *SlackbotHandler) {
	r.Get("/bots", h.HandleShowBotPage)
	r.Post("/bots", h.HandleCreateBot)
	r.Get("/bots/edit/:id", h.HandleShowEditBotPage)
	r.Post("/bots/edit/:id", h.HandleUpdateBot)
	r.Post("/bots/delete/:id", h.HandleDeleteBot)
}
