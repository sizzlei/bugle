// Package admin 은 관리자 설정 화면(/admin/settings)과 감사 로그 화면(/admin/audit)을 담당합니다.
package admin

import (
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/csrf"
	"github.com/gofiber/fiber/v3/middleware/session"
	log "github.com/sirupsen/logrus"

	"harbinger/internal/audit"
	"harbinger/internal/config"
	"harbinger/internal/flash"
	"harbinger/internal/settings"
)

// Handler 는 관리자 설정 · 감사 로그 라우트입니다.
type Handler struct {
	settings *settings.Service
	audit    *audit.Store
	session  *session.Store

	// 메타DB TLS 는 DB 에 접속하기 전에 필요하므로 설정 파일에 둡니다(설정 화면에서 바꾸면 파일을 다시 씁니다).
	mu      sync.Mutex
	cfg     *config.Config
	cfgPath string
	bootTLS string
}

// NewHandler 는 Handler 생성자입니다. cfg 는 기동 시 읽은 설정 파일 내용입니다.
func NewHandler(svc *settings.Service, auditStore *audit.Store, sess *session.Store, cfg *config.Config, cfgPath string) *Handler {
	return &Handler{settings: svc, audit: auditStore, session: sess, cfg: cfg, cfgPath: cfgPath, bootTLS: cfg.Repository.TLS}
}

// RegisterRoutes 는 /admin 그룹(관리자 전용 미들웨어 적용)에 라우트를 등록합니다.
func RegisterRoutes(r fiber.Router, h *Handler) {
	r.Get("/settings", h.ShowSettings)
	r.Post("/settings", h.SaveSettings)
	r.Get("/audit", h.ShowAudit)
}

// tlsModes 는 메타DB TLS 선택지입니다.
var tlsModes = []struct{ Value, Label string }{
	{"", "사용 안 함"},
	{"preferred", "preferred — 서버가 지원하면 TLS"},
	{"skip-verify", "skip-verify — TLS, 인증서 검증 생략"},
	{"true", "true — TLS + 인증서 검증"},
}

func layoutData(c fiber.Ctx, m fiber.Map) fiber.Map {
	m["UserEmail"] = c.Locals("user_email")
	m["UserRole"] = c.Locals("user_role")
	m["CsrfToken"] = csrf.TokenFromContext(c)
	return m
}

// ShowSettings 는 'GET /admin/settings' 입니다.
func (h *Handler) ShowSettings(c fiber.Ctx) error {
	ok, fail := flash.Pop(c, h.session)
	h.mu.Lock()
	tls := h.cfg.Repository.TLS
	h.mu.Unlock()
	return c.Render("admin_settings", layoutData(c, fiber.Map{
		"Title":        "Harbinger | 설정",
		"Items":        h.settings.Items(),
		"TLSModes":     tlsModes,
		"TLS":          tls,
		"TLSPending":   tls != h.bootTLS,
		"FlashSuccess": ok,
		"FlashError":   fail,
	}), "layout")
}

// SaveSettings 는 'POST /admin/settings' 입니다. 바뀐 항목만 저장하고 항목마다 감사 로그를 남깁니다.
func (h *Handler) SaveSettings(c fiber.Ctx) error {
	userID, _ := c.Locals("user_id").(uint64)

	input := map[string]string{}
	for _, d := range settings.Defs {
		if d.Kind == settings.KindBool {
			// 체크박스는 꺼지면 값이 오지 않습니다.
			if c.FormValue(d.Key) == "true" {
				input[d.Key] = "true"
			} else {
				input[d.Key] = "false"
			}
			continue
		}
		input[d.Key] = c.FormValue(d.Key)
	}

	changes, err := h.settings.Update(input, userID)
	for _, ch := range changes {
		h.audit.Log(c, audit.ActionSettingUpdate, "SETTING", ch.Key, fmt.Sprintf("%q → %q", ch.Old, ch.New))
	}
	if err != nil {
		flash.Error(c, h.session, "저장 실패: "+err.Error())
		return c.Redirect().To("/admin/settings")
	}

	restart := false
	for _, ch := range changes {
		restart = restart || ch.Restart
	}

	// 메타DB TLS (설정 파일)
	newTLS := strings.TrimSpace(c.FormValue("db_tls"))
	if !config.ValidTLSMode(newTLS) {
		flash.Error(c, h.session, "메타DB TLS 값이 올바르지 않습니다")
		return c.Redirect().To("/admin/settings")
	}
	h.mu.Lock()
	oldTLS := h.cfg.Repository.TLS
	if newTLS != oldTLS {
		next := *h.cfg
		next.Repository.TLS = newTLS
		if err := config.WriteToFileWith(h.cfgPath, &next, config.Passphrase()); err != nil {
			h.mu.Unlock()
			log.Errorf("설정 파일 갱신 실패 (db_tls): %v", err)
			flash.Error(c, h.session, "메타DB TLS 저장 실패: 설정 파일을 쓰지 못했습니다(서버 로그 확인)")
			return c.Redirect().To("/admin/settings")
		}
		h.cfg = &next
		changes = append(changes, settings.Change{Key: "db_tls", Old: oldTLS, New: newTLS, Restart: true})
		restart = true
		h.audit.Log(c, audit.ActionSettingUpdate, "SETTING", "db_tls", fmt.Sprintf("%q → %q", oldTLS, newTLS))
	}
	h.mu.Unlock()

	switch {
	case len(changes) == 0:
		flash.Success(c, h.session, "바뀐 항목이 없습니다.")
	case restart:
		flash.Success(c, h.session, fmt.Sprintf("%d개 항목을 저장했습니다. 재기동 표시가 있는 항목은 서버를 다시 시작해야 적용됩니다.", len(changes)))
	default:
		flash.Success(c, h.session, fmt.Sprintf("%d개 항목을 저장하고 바로 적용했습니다.", len(changes)))
	}
	return c.Redirect().To("/admin/settings")
}

var datePattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// auditLimit 은 한 번에 보여주는 감사 로그 건수입니다.
const auditLimit = 300

// ShowAudit 은 'GET /admin/audit' — 감사 로그 조회(행위 · 이메일 · 기간 필터, 최근 300건).
func (h *Handler) ShowAudit(c fiber.Ctx) error {
	f := audit.Filter{
		Action: c.Query("action"),
		Email:  strings.TrimSpace(c.Query("email")),
		From:   c.Query("from"),
		To:     c.Query("to"),
	}
	if f.Action != "" && !contains(audit.Actions, f.Action) {
		f.Action = ""
	}
	if !datePattern.MatchString(f.From) {
		f.From = ""
	}
	if !datePattern.MatchString(f.To) {
		f.To = ""
	}
	if len(f.Email) > 150 {
		f.Email = f.Email[:150]
	}
	entries, err := h.audit.List(f, auditLimit)
	errMsg := ""
	if err != nil {
		log.Errorf("감사 로그 조회 실패: %v", err)
		errMsg = "감사 로그를 불러오지 못했습니다."
	}
	return c.Render("admin_audit", layoutData(c, fiber.Map{
		"Title":      "Harbinger | 감사 로그",
		"Entries":    entries,
		"Filter":     f,
		"Actions":    audit.Actions,
		"Limit":      auditLimit,
		"Truncated":  len(entries) >= auditLimit,
		"FlashError": errMsg,
	}), "layout")
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
