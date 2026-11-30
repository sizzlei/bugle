package slackbot

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
)

// downStorage 는 세션 저장소(DB) 장애를 흉내 냅니다 — 읽기 · 쓰기가 모두 실패합니다.
type downStorage struct{}

var errStoreDown = errors.New("세션 DB 연결 실패")

func (downStorage) Get(string) ([]byte, error)              { return nil, errStoreDown }
func (downStorage) Set(string, []byte, time.Duration) error { return errStoreDown }
func (downStorage) Delete(string) error                     { return errStoreDown }
func (downStorage) Reset() error                            { return nil }
func (downStorage) Close() error                            { return nil }

// Fiber v3 Storage 인터페이스의 context 버전 — 위 메서드에 위임합니다.
func (d downStorage) GetWithContext(_ context.Context, key string) ([]byte, error) { return d.Get(key) }
func (d downStorage) SetWithContext(_ context.Context, key string, val []byte, exp time.Duration) error {
	return d.Set(key, val, exp)
}
func (d downStorage) DeleteWithContext(_ context.Context, key string) error { return d.Delete(key) }
func (d downStorage) ResetWithContext(_ context.Context) error              { return d.Reset() }

// 세션 저장소가 실패해도 안내 문구만 빠지고 원래 이동(기본 봇 수정 차단 → 봇 목록)은 그대로여야 합니다.
// 예전 코드는 세션 조회 에러를 버리고 nil 세션을 써서 패닉했습니다.
func TestHandleShowEditBotPage_SessionStoreDown(t *testing.T) {
	store := session.NewStore(session.Config{Storage: downStorage{}})
	h := NewSlackbotHandler(&Service{}, store) // id=1 경로는 서비스를 호출하지 않음

	app := fiber.New()
	app.Get("/bots/edit/:id", h.HandleShowEditBotPage)

	req := httptest.NewRequest(http.MethodGet, "/bots/edit/1", nil)
	// 세션 쿠키가 있어야 저장소 읽기를 시도합니다(로그인한 사용자와 같은 상태).
	req.AddCookie(&http.Cookie{Name: "session_id", Value: "logged-in-session"})
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("요청 실패: %v", err)
	}
	if resp.StatusCode != fiber.StatusSeeOther {
		t.Fatalf("상태 코드 = %d, want 303", resp.StatusCode)
	}
	if loc := resp.Header.Get(fiber.HeaderLocation); loc != "/bots" {
		t.Errorf("이동 위치 = %q, want /bots", loc)
	}
}
