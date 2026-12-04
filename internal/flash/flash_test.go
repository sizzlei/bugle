package flash

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	log "github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
)

// testStorage 는 저장 횟수를 세고, down 이면 읽기 · 쓰기가 실패하는 세션 저장소입니다.
type testStorage struct {
	mu   sync.Mutex
	data map[string][]byte
	sets int
	down bool
}

var errStoreDown = errors.New("세션 DB 연결 실패")

func newTestStorage(down bool) *testStorage {
	return &testStorage{data: map[string][]byte{}, down: down}
}

func (s *testStorage) Get(key string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.down {
		return nil, errStoreDown
	}
	return s.data[key], nil
}

func (s *testStorage) Set(key string, val []byte, _ time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sets++
	if s.down {
		return errStoreDown
	}
	s.data[key] = append([]byte(nil), val...)
	return nil
}

func (s *testStorage) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.data, key)
	return nil
}

func (s *testStorage) Reset() error { return nil }
func (s *testStorage) Close() error { return nil }

// Fiber v3 Storage 인터페이스의 context 버전 — 위 메서드에 위임합니다.
func (s *testStorage) GetWithContext(_ context.Context, key string) ([]byte, error) {
	return s.Get(key)
}
func (s *testStorage) SetWithContext(_ context.Context, key string, val []byte, exp time.Duration) error {
	return s.Set(key, val, exp)
}
func (s *testStorage) DeleteWithContext(_ context.Context, key string) error { return s.Delete(key) }
func (s *testStorage) ResetWithContext(_ context.Context) error              { return s.Reset() }

func (s *testStorage) setCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sets
}

type popped struct {
	Success string `json:"success"`
	Failure string `json:"failure"`
}

func newTestApp(store *session.Store) *fiber.App {
	app := fiber.New()
	app.Get("/success", func(c fiber.Ctx) error {
		Success(c, store, "등록했습니다")
		return c.SendString("ok")
	})
	app.Get("/error", func(c fiber.Ctx) error {
		Error(c, store, "등록 실패")
		return c.SendString("ok")
	})
	app.Get("/pop", func(c fiber.Ctx) error {
		s, f := Pop(c, store)
		return c.JSON(popped{s, f})
	})
	return app
}

func do(t *testing.T, app *fiber.App, path string, cookies []*http.Cookie) *http.Response {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for _, ck := range cookies {
		req.AddCookie(ck)
	}
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("GET %s 실패: %v", path, err)
	}
	if resp.StatusCode != fiber.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("GET %s 상태 = %d (body: %s)", path, resp.StatusCode, body)
	}
	return resp
}

func pop(t *testing.T, app *fiber.App, cookies []*http.Cookie) popped {
	t.Helper()
	var p popped
	if err := json.NewDecoder(do(t, app, "/pop", cookies).Body).Decode(&p); err != nil {
		t.Fatalf("/pop 응답 파싱 실패: %v", err)
	}
	return p
}

func TestSuccessErrorPop_RoundTrip(t *testing.T) {
	store := session.NewStore(session.Config{Storage: newTestStorage(false)})
	app := newTestApp(store)

	cookies := do(t, app, "/success", nil).Cookies()
	do(t, app, "/error", cookies)

	if got := pop(t, app, cookies); got != (popped{"등록했습니다", "등록 실패"}) {
		t.Fatalf("첫 Pop = %+v", got)
	}
	// 한 번 보여 준 안내는 지워져야 합니다.
	if got := pop(t, app, cookies); got != (popped{}) {
		t.Fatalf("두 번째 Pop = %+v, want 빈 값", got)
	}
}

func TestPop_NoFlashDoesNotSave(t *testing.T) {
	storage := newTestStorage(false)
	store := session.NewStore(session.Config{Storage: storage})
	app := newTestApp(store)

	// 세션 없는 첫 방문(로그인 화면 등) — 빈 세션을 만들어 저장하지 않아야 합니다.
	resp := do(t, app, "/pop", nil)
	if storage.setCount() != 0 {
		t.Errorf("안내가 없는데 세션을 %d번 저장했습니다", storage.setCount())
	}
	if len(resp.Cookies()) != 0 {
		t.Error("안내가 없는데 세션 쿠키를 발급했습니다")
	}

	// 안내를 다 꺼낸 뒤의 Pop 도 저장하지 않아야 합니다.
	cookies := do(t, app, "/success", nil).Cookies()
	pop(t, app, cookies)
	before := storage.setCount()
	pop(t, app, cookies)
	if storage.setCount() != before {
		t.Errorf("비어 있는 Pop 이 세션을 저장했습니다(%d → %d)", before, storage.setCount())
	}
}

func TestStoreDown_NoPanicAndWarns(t *testing.T) {
	prev := log.StandardLogger().Out
	log.SetOutput(io.Discard)
	hook := logtest.NewGlobal()
	t.Cleanup(func() {
		log.SetOutput(prev)
		log.StandardLogger().ReplaceHooks(make(log.LevelHooks))
	})

	store := session.NewStore(session.Config{Storage: newTestStorage(true)})
	app := newTestApp(store)
	// 세션 쿠키가 있어야 저장소 읽기를 시도합니다(로그인한 사용자와 같은 상태).
	loggedIn := []*http.Cookie{{Name: "session_id", Value: "logged-in-session"}}

	if got := pop(t, app, loggedIn); got != (popped{}) { // 읽기 실패
		t.Errorf("저장소 장애 Pop = %+v, want 빈 값", got)
	}
	do(t, app, "/success", loggedIn) // 읽기 실패
	do(t, app, "/error", nil)        // 쿠키 없음 → 새 세션, 저장 실패

	var warns []string
	for _, e := range hook.AllEntries() {
		if e.Level == log.WarnLevel && strings.HasPrefix(e.Message, "[flash]") {
			warns = append(warns, e.Message)
		}
	}
	if len(warns) != 3 {
		t.Fatalf("Warn 로그 %d건, want 3건: %v", len(warns), warns)
	}
	if !strings.Contains(warns[2], "저장하지 못했습니다") {
		t.Errorf("저장 실패 로그 = %q", warns[2])
	}
}
