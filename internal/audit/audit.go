// Package audit 는 감사 로그(audit_logs)를 남기고 조회합니다.
//
// 공통 지침 「보안 · 비밀값 · 로그」: 로그인 성공 · 실패 · 잠금, 권한 · 설정 변경, 비밀값 변경을
// 행위자 · IP · 시각과 함께 남깁니다. detail 에 비밀번호 · 토큰 · OTP 시크릿을 넣지 않습니다.
// 기록 실패는 요청을 막지 않고 서버 로그에만 남깁니다.
package audit

import (
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jmoiron/sqlx"
	log "github.com/sirupsen/logrus"
)

// 행위 유형
const (
	ActionSetupComplete = "SETUP_COMPLETE"
	ActionLoginSuccess  = "LOGIN_SUCCESS"
	ActionLoginFail     = "LOGIN_FAIL"
	ActionLoginLocked   = "LOGIN_LOCKED"
	ActionLoginBlocked  = "LOGIN_BLOCKED"
	ActionLogout        = "LOGOUT"
	ActionOTPEnroll     = "OTP_ENROLL"
	ActionSlackCodeSent = "SLACK_CODE_SENT"
	ActionSlackCodeFail = "SLACK_CODE_FAIL"
	ActionSlackCodeUse  = "SLACK_CODE_USE"
	// 관리자 발급 OTP 등록 코드 — 코드 값은 남기지 않습니다.
	ActionEnrollCodeIssue   = "ENROLL_CODE_ISSUE"
	ActionEnrollCodeUse     = "ENROLL_CODE_USE"
	ActionEnrollCodeFail    = "ENROLL_CODE_FAIL"
	ActionEnrollCodeInvalid = "ENROLL_CODE_INVALID"
	ActionRegister          = "REGISTER"
	ActionUserApprove       = "USER_APPROVE"
	ActionUserPrivilege     = "USER_PRIVILEGE"
	ActionUserDeactivate    = "USER_DEACTIVATE"
	ActionUserActivate      = "USER_ACTIVATE"
	ActionUserDelete        = "USER_DELETE"
	ActionUserUnlock        = "USER_UNLOCK"
	ActionUserOTPReset      = "USER_OTP_RESET"
	ActionSettingUpdate     = "SETTING_UPDATE"
	ActionBotCreate         = "BOT_CREATE"
	ActionBotUpdate         = "BOT_UPDATE"
	ActionBotDelete         = "BOT_DELETE"
)

// Actions 는 조회 화면 필터 목록입니다.
var Actions = []string{
	ActionLoginSuccess, ActionLoginFail, ActionLoginLocked, ActionLoginBlocked, ActionLogout,
	ActionOTPEnroll, ActionSlackCodeSent, ActionSlackCodeFail, ActionSlackCodeUse,
	ActionEnrollCodeIssue, ActionEnrollCodeUse, ActionEnrollCodeFail, ActionEnrollCodeInvalid, ActionRegister,
	ActionUserApprove, ActionUserPrivilege, ActionUserDeactivate, ActionUserActivate, ActionUserDelete,
	ActionUserUnlock, ActionUserOTPReset, ActionSettingUpdate,
	ActionBotCreate, ActionBotUpdate, ActionBotDelete, ActionSetupComplete,
}

// Entry 는 감사 로그 1건입니다.
type Entry struct {
	ID           uint64    `db:"id"`
	ActionType   string    `db:"action_type"`
	TargetType   *string   `db:"target_type"`
	TargetID     *string   `db:"target_id"`
	Detail       *string   `db:"detail_contents"`
	ClientIP     *string   `db:"client_ip"`
	CreatedID    *uint64   `db:"created_id"`
	CreatedEmail *string   `db:"created_email"`
	CreatedAt    time.Time `db:"created_at"`
}

// Event 는 남길 내용입니다.
type Event struct {
	Action     string
	TargetType string
	TargetID   string
	Detail     string
	ActorID    uint64 // 0 이면 NULL
	ActorEmail string
	IP         string
}

// Store 는 audit_logs 입출력입니다.
type Store struct {
	db *sqlx.DB
}

// NewStore 는 Store 생성자입니다.
func NewStore(db *sqlx.DB) *Store { return &Store{db: db} }

// Record 는 감사 로그를 남깁니다. 실패해도 에러를 돌려주지 않습니다.
func (s *Store) Record(e Event) {
	if s == nil || s.db == nil {
		return
	}
	_, err := s.db.Exec(`
		INSERT INTO audit_logs (action_type, target_type, target_id, detail_contents, client_ip, created_id, created_email)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		e.Action, nullable(e.TargetType), nullable(e.TargetID), nullable(truncate(e.Detail, 1000)),
		nullable(truncate(e.IP, 45)), nullableID(e.ActorID), nullable(truncate(e.ActorEmail, 150)))
	if err != nil {
		log.Errorf("[Audit] 감사 로그 기록 실패 (%s): %v", e.Action, err)
	}
}

// Log 는 요청 컨텍스트(로그인 사용자 · IP)를 채워 기록합니다.
// 로그인 전 요청이면 actorEmail 로 행위자를 지정합니다.
func (s *Store) Log(c *fiber.Ctx, action, targetType, targetID, detail string) {
	e := Event{Action: action, TargetType: targetType, TargetID: targetID, Detail: detail, IP: c.IP()}
	if id, ok := c.Locals("user_id").(uint64); ok {
		e.ActorID = id
	}
	if email, ok := c.Locals("user_email").(string); ok {
		e.ActorEmail = email
	}
	s.Record(e)
}

// LogAs 는 로그인 전 요청(로그인 · OTP)처럼 행위자를 직접 지정해 기록합니다.
func (s *Store) LogAs(c *fiber.Ctx, actorID uint64, actorEmail, action, detail string) {
	s.Record(Event{Action: action, TargetType: "USER", TargetID: idString(actorID), Detail: detail,
		ActorID: actorID, ActorEmail: actorEmail, IP: c.IP()})
}

// Filter 는 조회 조건입니다.
type Filter struct {
	Action string
	Email  string
	From   string // YYYY-MM-DD
	To     string // YYYY-MM-DD
}

// List 는 조건에 맞는 최근 로그를 최대 limit 건 돌려줍니다.
func (s *Store) List(f Filter, limit int) ([]Entry, error) {
	query := `SELECT id, action_type, target_type, target_id, detail_contents, client_ip, created_id, created_email, created_at
		FROM audit_logs WHERE 1=1`
	var args []interface{}
	if f.Action != "" {
		query += " AND action_type = ?"
		args = append(args, f.Action)
	}
	if f.Email != "" {
		query += " AND created_email LIKE ?"
		args = append(args, "%"+f.Email+"%")
	}
	if f.From != "" {
		query += " AND created_at >= ?"
		args = append(args, f.From)
	}
	if f.To != "" {
		query += " AND created_at <= ?"
		args = append(args, f.To+" 23:59:59")
	}
	query += " ORDER BY id DESC LIMIT ?"
	args = append(args, limit)
	var out []Entry
	err := s.db.Select(&out, query, args...)
	return out, err
}

func nullable(v string) interface{} {
	if v == "" {
		return nil
	}
	return v
}

func nullableID(id uint64) interface{} {
	if id == 0 {
		return nil
	}
	return id
}

func idString(id uint64) string {
	if id == 0 {
		return ""
	}
	return fmtUint(id)
}

func truncate(v string, max int) string {
	r := []rune(v)
	if len(r) <= max {
		return v
	}
	return string(r[:max])
}
