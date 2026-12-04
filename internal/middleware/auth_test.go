package middleware

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
)

// countingStorage 는 세션 저장소 읽기 · 쓰기 횟수를 세는 메모리 저장소입니다.
// (운영은 MySQL fiber_sessions — 읽기 · 쓰기 1번이 DB 쿼리 1번)
type countingStorage struct {
	mu     sync.Mutex
	data   map[string][]byte
	gets   int
	writes int
}

func newCountingStorage() *countingStorage {
	return &countingStorage{data: map[string][]byte{}}
}

func (s *countingStorage) Get(key string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gets++
	return s.data[key], nil
}

func (s *countingStorage) Set(key string, val []byte, _ time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writes++
	s.data[key] = append([]byte(nil), val...)
	return nil
}

func (s *countingStorage) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.data, key)
	return nil
}

func (s *countingStorage) Reset() error { return nil }
func (s *countingStorage) Close() error { return nil }

// Fiber v3 Storage 인터페이스의 context 버전 — 위 메서드에 위임합니다.
func (s *countingStorage) GetWithContext(_ context.Context, key string) ([]byte, error) {
	return s.Get(key)
}
func (s *countingStorage) SetWithContext(_ context.Context, key string, val []byte, exp time.Duration) error {
	return s.Set(key, val, exp)
}
func (s *countingStorage) DeleteWithContext(_ context.Context, key string) error {
	return s.Delete(key)
}
func (s *countingStorage) ResetWithContext(_ context.Context) error { return s.Reset() }

func (s *countingStorage) resetCounts() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gets, s.writes = 0, 0
}

func (s *countingStorage) counts() (gets, writes int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gets, s.writes
}

// newAuthTestApp 은 main.go 와 같은 모양으로 미들웨어를 겁니다.
// "/" 그룹의 AuthMiddleware 는 모든 경로에 걸리므로 /admin/* 는 AuthMiddleware 를 두 번 지납니다.
func newAuthTestApp(storage *countingStorage) *fiber.App {
	store := session.NewStore(session.Config{Storage: storage})
	isActive := func(uint64) (bool, error) { return true, nil }

	app := fiber.New()
	// 세션 준비용 — main.go 의 공개 라우트처럼 그룹보다 먼저 등록
	app.Get("/seed/:role", func(c fiber.Ctx) error {
		sess, err := store.Get(c)
		if err != nil {
			return err
		}
		sess.Set("logged_in_email", "tester@example.com")
		sess.Set("user_id", uint64(42))
		sess.Set("privileges_type", c.Params("role"))
		// 마지막 연장 · 활성 재확인 시각을 N초 전으로 (쿼리에 있을 때만)
		if ago := fiber.Query[int](c, "renewed_ago", -1); ago >= 0 {
			sess.Set(sessionRenewedAt, time.Now().Add(-time.Duration(ago)*time.Second).Unix())
		}
		if ago := fiber.Query[int](c, "checked_ago", -1); ago >= 0 {
			sess.Set(sessionActiveCheckedAt, time.Now().Add(-time.Duration(ago)*time.Second).Unix())
		}
		return sess.Save()
	})

	appGroup := app.Group("/", AuthMiddleware(store, isActive))
	appGroup.Get("/dashboard", func(c fiber.Ctx) error { return c.SendString("dashboard") })

	adminGroup := app.Group("/admin", AuthMiddleware(store, isActive), AdminOnlyMiddleware(store))
	adminGroup.Get("/users", func(c fiber.Ctx) error { return c.SendString("admin users") })
	return app
}

func doGet(t *testing.T, app *fiber.App, path string, cookies []*http.Cookie) *http.Response {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for _, ck := range cookies {
		req.AddCookie(ck)
	}
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	return resp
}

// TestAuthMiddleware_RunsOncePerRequest 는 /admin/* 요청에서도 세션 읽기 · 쓰기가 1번씩만
// 일어나는지 확인합니다. (수정 전에는 AuthMiddleware 가 두 번 돌아 2번 · 2번)
func TestAuthMiddleware_RunsOncePerRequest(t *testing.T) {
	cases := []struct {
		name         string
		role         string
		path         string
		wantStatus   int
		wantLocation string
	}{
		{"관리자 화면", "ADMIN", "/admin/users", http.StatusOK, ""},
		{"일반 화면", "USERS", "/dashboard", http.StatusOK, ""},
		{"일반 사용자의 관리자 화면 접근", "USERS", "/admin/users", http.StatusSeeOther, "/dashboard"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			storage := newCountingStorage()
			app := newAuthTestApp(storage)
			cookies := doGet(t, app, "/seed/"+tc.role, nil).Cookies()
			storage.resetCounts()

			resp := doGet(t, app, tc.path, cookies)
			if resp.StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tc.wantStatus)
			}
			if loc := resp.Header.Get("Location"); loc != tc.wantLocation {
				t.Errorf("Location = %q, want %q", loc, tc.wantLocation)
			}
			if gets, writes := storage.counts(); gets != 1 || writes != 1 {
				t.Errorf("세션 읽기 %d번 · 쓰기 %d번, want 1번 · 1번", gets, writes)
			}
		})
	}
}

// TestAuthMiddleware_NotLoggedIn 은 로그인하지 않은 요청이 그대로 로그인 화면으로 가는지 확인합니다.
func TestAuthMiddleware_NotLoggedIn(t *testing.T) {
	app := newAuthTestApp(newCountingStorage())
	for _, path := range []string{"/dashboard", "/admin/users"} {
		resp := doGet(t, app, path, nil)
		if loc := resp.Header.Get("Location"); resp.StatusCode != http.StatusSeeOther || loc != "/auth/login" {
			t.Errorf("%s: status = %d, Location = %q, want 303 /auth/login", path, resp.StatusCode, loc)
		}
	}
}

// TestAuthMiddleware_RenewSavesAtMostOncePerMinute 는 연속 요청에서 만료 연장 저장(세션 DB 쓰기)이
// 1분에 한 번만 일어나는지 확인합니다. (수정 전에는 요청마다 저장)
func TestAuthMiddleware_RenewSavesAtMostOncePerMinute(t *testing.T) {
	storage := newCountingStorage()
	app := newAuthTestApp(storage)
	cookies := doGet(t, app, "/seed/USERS", nil).Cookies()
	storage.resetCounts()

	for i := 0; i < 3; i++ {
		if resp := doGet(t, app, "/dashboard", cookies); resp.StatusCode != http.StatusOK {
			t.Fatalf("%d번째 요청 status = %d", i+1, resp.StatusCode)
		}
	}
	if gets, writes := storage.counts(); gets != 3 || writes != 1 {
		t.Errorf("요청 3번: 세션 읽기 %d번 · 쓰기 %d번, want 3번 · 1번", gets, writes)
	}
}

// TestAuthMiddleware_RenewAfterInterval 은 마지막 연장 뒤 1분이 지났을 때만 다시 저장하는지 확인합니다.
// (활성 재확인 시각은 방금으로 두어 연장 조건만 봅니다)
func TestAuthMiddleware_RenewAfterInterval(t *testing.T) {
	cases := []struct {
		name       string
		renewedAgo int
		wantWrites int
	}{
		{"마지막 연장 10초 전 → 저장 안 함", 10, 0},
		{"마지막 연장 2분 전 → 저장", 120, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			storage := newCountingStorage()
			app := newAuthTestApp(storage)
			seed := fmt.Sprintf("/seed/USERS?renewed_ago=%d&checked_ago=0", tc.renewedAgo)
			cookies := doGet(t, app, seed, nil).Cookies()
			storage.resetCounts()

			if resp := doGet(t, app, "/dashboard", cookies); resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d", resp.StatusCode)
			}
			if _, writes := storage.counts(); writes != tc.wantWrites {
				t.Errorf("세션 쓰기 %d번, want %d번", writes, tc.wantWrites)
			}
		})
	}
}
