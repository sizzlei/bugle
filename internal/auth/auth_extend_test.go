package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"

	"bugle/internal/runtimeenv"
)

// writeCountingStorage 는 세션 저장소 쓰기 횟수를 세는 메모리 저장소입니다.
type writeCountingStorage struct {
	mu     sync.Mutex
	data   map[string][]byte
	writes int
}

func (s *writeCountingStorage) Get(key string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data[key], nil
}

func (s *writeCountingStorage) Set(key string, val []byte, _ time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writes++
	s.data[key] = append([]byte(nil), val...)
	return nil
}

func (s *writeCountingStorage) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.data, key)
	return nil
}

func (s *writeCountingStorage) Reset() error { return nil }
func (s *writeCountingStorage) Close() error { return nil }

// Fiber v3 Storage 인터페이스의 context 버전 — 위 메서드에 위임합니다.
func (s *writeCountingStorage) GetWithContext(_ context.Context, key string) ([]byte, error) {
	return s.Get(key)
}
func (s *writeCountingStorage) SetWithContext(_ context.Context, key string, val []byte, exp time.Duration) error {
	return s.Set(key, val, exp)
}
func (s *writeCountingStorage) DeleteWithContext(_ context.Context, key string) error {
	return s.Delete(key)
}
func (s *writeCountingStorage) ResetWithContext(_ context.Context) error { return s.Reset() }

// TestHandleExtendSession_SavesSession 은 [연장] 버튼이 세션을 설정 「세션 유휴 만료」만큼 직접 연장 · 저장하는지 확인합니다.
// 미들웨어는 만료 연장을 1분 간격으로만 저장하므로, 버튼은 미들웨어 저장에 기대지 않아야 합니다.
func TestHandleExtendSession_SavesSession(t *testing.T) {
	storage := &writeCountingStorage{data: map[string][]byte{}}
	store := session.NewStore(session.Config{Storage: storage})
	h := NewAuthHandler(&Service{}, store, nil)

	app := fiber.New()
	app.Get("/seed", func(c fiber.Ctx) error {
		sess, err := store.Get(c)
		if err != nil {
			return err
		}
		sess.Set("logged_in_email", "tester@example.com")
		return sess.Save()
	})
	app.Post("/auth/extend", h.HandleExtendSession)

	cookies := doRequest(t, app, "/seed", nil).Cookies()
	storage.mu.Lock()
	storage.writes = 0
	storage.mu.Unlock()

	req := httptest.NewRequest(http.MethodPost, "/auth/extend", nil)
	for _, ck := range cookies {
		req.AddCookie(ck)
	}
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	storage.mu.Lock()
	writes := storage.writes
	storage.mu.Unlock()
	if writes != 1 {
		t.Errorf("세션 저장 %d번, want 1번", writes)
	}

	// 쿠키 만료도 유휴 만료(기본 60분)로 다시 내려가야 합니다.
	want := int(runtimeenv.SessionIdle().Seconds())
	var maxAge int
	for _, ck := range resp.Cookies() {
		if ck.Name == "session_id" {
			maxAge = ck.MaxAge
		}
	}
	if maxAge != want {
		t.Errorf("세션 쿠키 Max-Age = %d, want %d", maxAge, want)
	}
}
