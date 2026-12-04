package channel

import "github.com/gofiber/fiber/v3"

// RegisterRoutes 는 채널 관리 라우트를 등록합니다.
func RegisterRoutes(r fiber.Router, h *ChannelHandler) {
	r.Get("/channels", h.HandleShowChannelPage)

	// HTMX 프래그먼트: 그룹의 매핑된 채널 라이브 정보
	r.Get("/channels/groups/:id/info", h.HandleGroupInfoFragment)

	// Groups
	r.Post("/channels/groups", h.HandleCreateChannelGroup)
	r.Post("/channels/groups/edit/:id", h.HandleUpdateGroup)
	r.Post("/channels/groups/delete/:id", h.HandleDeleteGroup)

	// Details
	r.Post("/channels/details", h.HandleCreateChannelDetail)
	r.Post("/channels/details/edit/:id", h.HandleUpdateDetail)
	r.Post("/channels/details/delete/:id", h.HandleDeleteDetail)

	// Mapping
	r.Post("/channels/map", h.HandleUpdateMapping)
}
