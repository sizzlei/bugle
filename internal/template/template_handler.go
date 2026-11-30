package template

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session" // (플래시 메시지용)
	log "github.com/sirupsen/logrus"

	"harbinger/internal/flash"
	"harbinger/internal/httperror"
)

// TemplateHandler 는 Slack Block Kit 템플릿 CRUD 라우트를 처리합니다.
type TemplateHandler struct {
	service *Service
	store   *session.Store
}

// NewTemplateHandler 는 TemplateHandler 의 생성자입니다.
func NewTemplateHandler(service *Service, store *session.Store) *TemplateHandler {
	return &TemplateHandler{
		service: service,
		store:   store,
	}
}

// HandleShowTemplatePage 는 'GET /templates' — 템플릿 목록 + 검색.
// 쿼리 파라미터: q=이름검색.
func (h *TemplateHandler) HandleShowTemplatePage(c fiber.Ctx) error {
	// 1. 플래시 메시지 읽기 (세션을 못 읽으면 안내만 생략)
	flashSuccess, flashError := flash.Pop(c, h.store)

	// 2. 검색 파라미터
	queryStr := strings.TrimSpace(c.Query("q"))

	// 3. 서비스 호출
	templates, err := h.service.SearchTemplates(queryStr)
	if err != nil {
		log.Errorf("템플릿 페이지 데이터 조회 실패: %v", err)
		return c.Status(500).SendString("데이터 조회 중 오류 발생")
	}

	userEmail := c.Locals("user_email").(string)
	userRole := c.Locals("user_role").(string)

	return c.Render("templates", fiber.Map{
		"Title":        "Harbinger | 템플릿 관리",
		"UserEmail":    userEmail,
		"UserRole":     userRole,
		"Templates":    templates,
		"Query":        queryStr,
		"FlashSuccess": flashSuccess,
		"FlashError":   flashError,
	}, "layout")
}

// HandleCreateTemplate는 'POST /templates' 요청을 처리합니다.
func (h *TemplateHandler) HandleCreateTemplate(c fiber.Ctx) error {
	// 1. 폼 데이터 파싱
	type templateForm struct {
		TemplateName     string `form:"template_name"`
		TemplateContents string `form:"template_contents"`
	}
	form := new(templateForm)
	if err := c.Bind().Body(form); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("템플릿 폼 입력이 잘못되었습니다.")
	}

	createdID := c.Locals("user_id").(uint64)

	// 2. 서비스 호출
	err := h.service.CreateTemplate(CreateTemplateRequest{
		TemplateName:     form.TemplateName,
		TemplateContents: form.TemplateContents,
	}, createdID)

	if err != nil {
		log.Errorf("템플릿 생성 실패: %v", err)
		flash.Error(c, h.store, "템플릿 생성 실패: "+httperror.SafeMessage(err))
	} else {
		flash.Success(c, h.store, "템플릿이 성공적으로 생성되었습니다.")
	}

	return c.Redirect().To("/templates")
}

// HandleShowEditTemplatePage는 'GET /templates/edit/:id' 요청을 처리합니다.
func (h *TemplateHandler) HandleShowEditTemplatePage(c fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(400).SendString("유효하지 않은 ID입니다.")
	}

	// 1. 서비스 호출 (템플릿 1개 조회)
	template, err := h.service.GetTemplateByID(uint64(id))
	if err != nil {
		log.Errorf("템플릿 조회 실패(ID: %d): %v", id, err)
		// (TODO: 404 페이지 처리)
		return c.Status(404).SendString("템플릿을 찾을 수 없습니다.")
	}

	// 2. (수정) Locals에서 UserRole 가져오기
	userEmail := c.Locals("user_email").(string)
	userRole := c.Locals("user_role").(string)

	// 3. 'templates_edit.html' 뷰(View)에 데이터 전달
	return c.Render("templates_edit", fiber.Map{
		"Title":     fmt.Sprintf("Harbinger | 템플릿 수정 (ID: %d)", id),
		"UserEmail": userEmail,
		"UserRole":  userRole, // (layout.html이 사용할 수 있도록 역할 전달)
		"Template":  template,
	}, "layout")
}

// HandleUpdateTemplate는 'POST /templates/edit/:id' 요청을 처리합니다.
func (h *TemplateHandler) HandleUpdateTemplate(c fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(400).SendString("유효하지 않은 ID입니다.")
	}

	// 1. 폼 데이터 파싱
	type templateForm struct {
		TemplateName     string `form:"template_name"`
		TemplateContents string `form:"template_contents"`
	}
	form := new(templateForm)
	if err := c.Bind().Body(form); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("템플릿 폼 입력이 잘못되었습니다.")
	}

	// 2. (권한) 미들웨어에서 'user_id'와 'user_role' 가져오기
	userID := c.Locals("user_id").(uint64)
	userRole := c.Locals("user_role").(string)

	// 3. 서비스 호출 (권한 인자 전달)
	err = h.service.UpdateTemplate(UpdateTemplateRequest{
		ID:               uint64(id),
		TemplateName:     form.TemplateName,
		TemplateContents: form.TemplateContents,
	}, userID, userRole)

	if err != nil {
		log.Errorf("템플릿 수정 실패: %v", err)
		flash.Error(c, h.store, "템플릿 수정 실패: "+httperror.SafeMessage(err))
	} else {
		flash.Success(c, h.store, "템플릿(ID: "+strconv.Itoa(id)+")이 성공적으로 수정되었습니다.")
	}
	
	return c.Redirect().To("/templates")
}

// HandleDeleteTemplate는 'POST /templates/delete/:id' 요청을 처리합니다.
func (h *TemplateHandler) HandleDeleteTemplate(c fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(400).SendString("유효하지 않은 ID입니다.")
	}

	// 1. (권한) 미들웨어에서 'user_id'와 'user_role' 가져오기
	userID := c.Locals("user_id").(uint64)
	userRole := c.Locals("user_role").(string)

	// 2. 서비스 호출 (권한 인자 전달)
	err = h.service.DeleteTemplate(uint64(id), userID, userRole)

	if err != nil {
		log.Errorf("템플릿 삭제 실패: %v", err)
		flash.Error(c, h.store, "템플릿 삭제 실패: "+httperror.SafeMessage(err))
	} else {
		flash.Success(c, h.store, "템플릿(ID: "+strconv.Itoa(id)+")이 성공적으로 삭제되었습니다.")
	}

	return c.Redirect().To("/templates")
}