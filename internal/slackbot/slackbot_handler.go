package slackbot

import (
	"fmt"
	"strconv"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session" // (플래시 메시지용)
	log "github.com/sirupsen/logrus"

	"harbinger/internal/audit"
	"harbinger/internal/flash"
	"harbinger/internal/httperror"
	"harbinger/internal/policy"
)

// SlackbotHandler 는 Slack 봇(토큰) CRUD 라우트를 처리합니다.
// 봇 토큰은 보안을 위해 수정 화면에서 마스킹되며, 빈 입력 시 기존 토큰을 보존합니다(COALESCE).
type SlackbotHandler struct {
	service *Service
	store   *session.Store
	audit   *audit.Store
}

// WithAudit 는 봇 생성 · 수정 · 삭제(토큰 변경 포함)를 감사 로그에 남기도록 설정합니다.
func (h *SlackbotHandler) WithAudit(a *audit.Store) *SlackbotHandler {
	h.audit = a
	return h
}

func (h *SlackbotHandler) log(c fiber.Ctx, action string, id uint64, detail string) {
	if h.audit != nil {
		h.audit.Log(c, action, "BOT", strconv.FormatUint(id, 10), detail)
	}
}

// NewSlackbotHandler 는 SlackbotHandler 의 생성자입니다.
func NewSlackbotHandler(service *Service, store *session.Store) *SlackbotHandler {
	return &SlackbotHandler{
		service: service,
		store:   store,
	}
}

// HandleShowBotPage는 'GET /bots' 요청을 처리합니다.
func (h *SlackbotHandler) HandleShowBotPage(c fiber.Ctx) error {
	// 1. 플래시 메시지 읽기 (세션을 못 읽으면 안내만 생략)
	flashSuccess, flashError := flash.Pop(c, h.store)

	// 2. 서비스 호출 (봇 목록 조회)
	bots, err := h.service.GetAllSlackbots()
	if err != nil {
		log.Errorf("봇 페이지 데이터 조회 실패: %v", err)
		return c.Status(500).SendString("데이터 조회 중 오류 발생")
	}

	// 3. Locals에서 UserRole 가져오기
	userEmail := c.Locals("user_email").(string)
	userRole := c.Locals("user_role").(string)

	// 4. 'bots.html' 뷰(View)에 데이터 전달
	return c.Render("bots", fiber.Map{
		"Title":        "Harbinger | Slack 봇 관리",
		"UserEmail":    userEmail,
		"UserRole":     userRole, // (layout.html이 사용할 수 있도록 역할 전달)
		"Bots":         bots,
		"FlashSuccess": flashSuccess,
		"FlashError":   flashError,
	}, "layout")
}

// HandleCreateBot는 'POST /bots' 요청을 처리합니다.
func (h *SlackbotHandler) HandleCreateBot(c fiber.Ctx) error {
	// 1. 폼 데이터 파싱
	type botForm struct {
		BotName  string `form:"bot_name"`
		BotToken string `form:"bot_token"`
	}
	form := new(botForm)
	if err := c.Bind().Body(form); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("봇 폼 입력이 잘못되었습니다.")
	}

	createdID := c.Locals("user_id").(uint64)

	// 2. 서비스 호출
	err := h.service.CreateSlackbot(CreateBotRequest{
		BotName:  form.BotName,
		BotToken: form.BotToken,
	}, createdID)

	if err != nil {
		log.Errorf("봇 생성 실패: %v", err)
		flash.Error(c, h.store, "봇 생성 실패: "+httperror.SafeMessage(err))
	} else {
		flash.Success(c, h.store, "Slack 봇이 성공적으로 등록되었습니다.")
		h.log(c, audit.ActionBotCreate, 0, "이름="+form.BotName)
	}

	return c.Redirect().To("/bots")
}

// HandleShowEditBotPage는 'GET /bots/edit/:id' 요청을 처리합니다.
func (h *SlackbotHandler) HandleShowEditBotPage(c fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(400).SendString("유효하지 않은 ID입니다.")
	}

	// (신규) 기본 봇(ID=1)은 수정 페이지 접근 차단 (UI 보호)
	if id == 1 {
		flash.Error(c, h.store, "기본 봇(ID: 1)은 수정할 수 없습니다.")
		return c.Redirect().To("/bots")
	}

	// 1. 서비스 호출 (봇 1개 조회)
	bot, err := h.service.GetSlackbotByID(uint64(id))
	if err != nil {
		log.Errorf("봇 조회 실패(ID: %d): %v", id, err)
		return c.Status(404).SendString("봇을 찾을 수 없습니다.")
	}

	// 수정 화면도 수정 권한(작성자 또는 ADMIN)이 있을 때만 보여줍니다 — 저장 API 와 같은 기준.
	if err := policy.CanModifyResource(c.Locals("user_id").(uint64), c.Locals("user_role").(string), uint64(bot.CreatedID), "봇"); err != nil {
		flash.Error(c, h.store, httperror.SafeMessage(err))
		return c.Redirect().To("/bots")
	}

	// 2. Locals에서 UserRole 가져오기
	userEmail := c.Locals("user_email").(string)
	userRole := c.Locals("user_role").(string)

	// 3. 'bots_edit.html' 뷰(View)에 데이터 전달
	return c.Render("bots_edit", fiber.Map{
		"Title":     fmt.Sprintf("Harbinger | 봇 수정 (ID: %d)", id),
		"UserEmail": userEmail,
		"UserRole":  userRole, // (layout.html이 사용할 수 있도록 역할 전달)
		"Bot":       bot,
	}, "layout")
}

// HandleUpdateBot는 'POST /bots/edit/:id' 요청을 처리합니다.
func (h *SlackbotHandler) HandleUpdateBot(c fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(400).SendString("유효하지 않은 ID입니다.")
	}

	// 1. 폼 데이터 파싱
	type botForm struct {
		BotName  string `form:"bot_name"`
		BotToken string `form:"bot_token"`
	}
	form := new(botForm)
	if err := c.Bind().Body(form); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("봇 폼 입력이 잘못되었습니다.")
	}

	// 2. (수정) 권한 정보 가져오기
	userID := c.Locals("user_id").(uint64)
	userRole := c.Locals("user_role").(string)

	// 3. (수정) 서비스 호출 (권한 인자 전달)
	err = h.service.UpdateSlackbot(UpdateBotRequest{
		ID:       uint64(id),
		BotName:  form.BotName,
		BotToken: form.BotToken,
	}, userID, userRole)

	if err != nil {
		log.Errorf("봇 수정 실패: %v", err)
		flash.Error(c, h.store, "봇 수정 실패: "+httperror.SafeMessage(err))
	} else {
		flash.Success(c, h.store, "봇(ID: "+strconv.Itoa(id)+")이 성공적으로 수정되었습니다.")
		detail := "이름=" + form.BotName
		if form.BotToken != "" {
			detail += ", 토큰 변경"
		}
		h.log(c, audit.ActionBotUpdate, uint64(id), detail)
	}

	return c.Redirect().To("/bots")
}

// HandleDeleteBot는 'POST /bots/delete/:id' 요청을 처리합니다.
func (h *SlackbotHandler) HandleDeleteBot(c fiber.Ctx) error {
	id, err := strconv.Atoi(c.Params("id"))
	if err != nil || id <= 0 {
		return c.Status(400).SendString("유효하지 않은 ID입니다.")
	}

	// 1. (수정) 권한 정보 가져오기
	userID := c.Locals("user_id").(uint64)
	userRole := c.Locals("user_role").(string)

	// 2. (수정) 서비스 호출 (권한 인자 전달)
	err = h.service.DeleteSlackbot(uint64(id), userID, userRole)

	if err != nil {
		log.Errorf("봇 삭제 실패: %v", err)
		flash.Error(c, h.store, "봇 삭제 실패: "+httperror.SafeMessage(err))
	} else {
		flash.Success(c, h.store, "봇(ID: "+strconv.Itoa(id)+")이 성공적으로 삭제되었습니다.")
		h.log(c, audit.ActionBotDelete, uint64(id), "")
	}

	return c.Redirect().To("/bots")
}
