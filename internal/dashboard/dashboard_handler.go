package dashboard

import (
	"github.com/gofiber/fiber/v2"
	
	log "github.com/sirupsen/logrus"
)

// DashboardHandler 는 'GET /dashboard' 단일 라우트를 처리합니다.
// (Dashboard 관련 데이터 조회는 dashboard_service.go 의 Service 가 담당)
type DashboardHandler struct {
	service *Service
}

// NewDashboardHandler 는 DashboardHandler 의 생성자입니다.
func NewDashboardHandler(service *Service) *DashboardHandler {
	return &DashboardHandler{service: service}
}

// HandleShowDashboard 는 'GET /dashboard' — 대시보드 페이지 (KPI/차트/타임라인/진행공지/퀵액션).
// 활성 공지 목록 + 템플릿/그룹 카운트를 병렬 조회한 결과를 dashboard.html 에 렌더.
func (h *DashboardHandler) HandleShowDashboard(c *fiber.Ctx) error {
	userEmail := c.Locals("user_email").(string)
	userRole := c.Locals("user_role").(string)
	userID := c.Locals("user_id").(uint64)
	userName, _ := c.Locals("user_name").(string)

	data, err := h.service.GetDashboardData(userID, userRole)
	if err != nil {
		log.Errorf("대시보드 데이터 조회 실패: %v", err)
		return c.Status(500).SendString("데이터 조회 중 오류 발생")
	}

	return c.Render("dashboard", fiber.Map{
		"Title":     "Harbinger | 대시보드",
		"Data":      data,
		"UserEmail": userEmail,
		"UserRole":  userRole,
		"UserName":  userName,
	}, "layout")
}