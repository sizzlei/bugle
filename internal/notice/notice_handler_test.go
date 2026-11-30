package notice

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/jmoiron/sqlx"
)

// TestHandleTestSendNotice_RedirectsToEditPage 는 테스트 발송 뒤 Referer 헤더와 관계없이
// 같은 공지의 수정 화면으로 돌아가는지 확인합니다.
// (수정 전에는 Referer 값으로 그대로 이동해 외부 주소로도 보낼 수 있었습니다.)
func TestHandleTestSendNotice_RedirectsToEditPage(t *testing.T) {
	// 닫힌 포트로 연 DB — sqlx.Open 은 연결하지 않고, 첫 쿼리에서 바로 연결 실패합니다.
	// 그래서 테스트 발송은 실패 안내를 남기고 이동 단계까지 갑니다 (DB · Slack 불필요).
	db, err := sqlx.Open("mysql", "u:p@tcp(127.0.0.1:1)/none?timeout=200ms")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	h := NewNoticeHandler(NewService(NewStore(db), nil, nil, nil), session.NewStore())
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error { // AuthMiddleware 가 채우는 값
		c.Locals("user_email", "tester@example.com")
		c.Locals("user_id", uint64(1))
		c.Locals("user_role", "USERS")
		return c.Next()
	})
	app.Post("/notices/test/:id", h.HandleTestSendNotice)

	cases := []struct {
		name    string
		referer string
	}{
		{"외부 주소 Referer", "https://evil.example.com/phish"},
		{"Referer 없음", ""},
		{"정상 Referer(수정 화면)", "http://harbinger.local/notices/edit/5"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/notices/test/5", nil)
			if tc.referer != "" {
				req.Header.Set("Referer", tc.referer)
			}
			resp, err := app.Test(req, fiber.TestConfig{Timeout: 5 * time.Second})
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != http.StatusSeeOther {
				t.Errorf("status = %d, want 303", resp.StatusCode)
			}
			if loc := resp.Header.Get("Location"); loc != "/notices/edit/5" {
				t.Errorf("Location = %q, want /notices/edit/5", loc)
			}
		})
	}
}

// TestCanViewNotice 는 수정 화면 · 발송 이력 · 테스트 발송의 조회 규칙이
// 공지 목록과 같은지(관리자는 전체, 일반 사용자는 본인 공지만) 확인합니다.
func TestCanViewNotice(t *testing.T) {
	ns := &NoticeSchedule{ID: 5, CreatedID: 1}
	cases := []struct {
		name   string
		userID uint64
		role   string
		want   bool
	}{
		{"관리자 + 남의 공지", 9, "ADMIN", true},
		{"일반 사용자 + 본인 공지", 1, "USERS", true},
		{"일반 사용자 + 남의 공지", 2, "USERS", false},
	}
	for _, tc := range cases {
		if got := canViewNotice(ns, tc.userID, tc.role); got != tc.want {
			t.Errorf("%s: canViewNotice = %v, want %v", tc.name, got, tc.want)
		}
	}
}
