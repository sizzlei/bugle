package middleware

import (
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	log "github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
)

// newTestApp 은 패닉 · 에러 · 거절 · 정상 라우트를 가진 앱을 만듭니다.
// Recover 는 항상 등록합니다 — 없으면 /panic 호출이 테스트 프로세스째 종료시킵니다.
func newTestApp(errorHandler fiber.ErrorHandler) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: errorHandler})
	app.Use(Recover())
	app.Get("/panic", func(c fiber.Ctx) error {
		// 세션 조회 에러를 무시한 핸들러(sess, _ := store.Get(c))가 DB 장애 때 겪는 상태와 같습니다.
		var sess *session.Session
		sess.Get("flash_success")
		return nil
	})
	app.Get("/fail", func(fiber.Ctx) error { return errors.New("템플릿 렌더 실패") })
	app.Get("/forbidden", func(fiber.Ctx) error { return fiber.ErrForbidden })
	app.Get("/ok", func(c fiber.Ctx) error { return c.SendString("ok") })
	return app
}

type result struct {
	status      int
	body        string
	contentType string
}

func get(t *testing.T, app *fiber.App, path string) result {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest(fiber.MethodGet, path, nil), fiber.TestConfig{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("GET %s 실패: %v", path, err)
	}
	body, _ := io.ReadAll(resp.Body)
	return result{resp.StatusCode, string(body), resp.Header.Get(fiber.HeaderContentType)}
}

// captureLogs 는 표준 logrus 로거의 출력을 버리고 기록만 모읍니다.
func captureLogs(t *testing.T) *logtest.Hook {
	t.Helper()
	prev := log.StandardLogger().Out
	log.SetOutput(io.Discard)
	hook := logtest.NewGlobal()
	t.Cleanup(func() {
		log.SetOutput(prev)
		log.StandardLogger().ReplaceHooks(make(log.LevelHooks))
	})
	return hook
}

func entriesFor(hook *logtest.Hook, path string) []log.Entry {
	var out []log.Entry
	for _, e := range hook.AllEntries() {
		if e.Data["path"] == path {
			out = append(out, *e)
		}
	}
	return out
}

func TestRecover_PanicBecomes500AndServerSurvives(t *testing.T) {
	hook := captureLogs(t)
	app := newTestApp(ErrorHandler)

	if r := get(t, app, "/panic"); r.status != fiber.StatusInternalServerError {
		t.Fatalf("/panic 상태 = %d, want 500", r.status)
	}
	// 패닉 뒤에도 같은 앱이 다음 요청을 처리해야 합니다(프로세스 생존).
	if r := get(t, app, "/ok"); r.status != fiber.StatusOK || r.body != "ok" {
		t.Fatalf("패닉 뒤 /ok = %d %q, want 200 \"ok\"", r.status, r.body)
	}

	entries := entriesFor(hook, "/panic")
	if len(entries) != 1 {
		t.Fatalf("/panic 로그 %d줄, want 1줄(패닉 기록만, 요청 처리 실패 중복 없음)", len(entries))
	}
	e := entries[0]
	if e.Level != log.ErrorLevel {
		t.Errorf("로그 레벨 = %s, want error", e.Level)
	}
	if p, _ := e.Data["panic"].(string); !strings.Contains(p, "nil pointer") {
		t.Errorf("panic 필드 = %q, nil pointer 내용이 없습니다", p)
	}
	if s, _ := e.Data["stack"].(string); !strings.Contains(s, "recover_test.go") {
		t.Error("stack 필드에 패닉 위치(recover_test.go)가 없습니다")
	}
}

func TestErrorHandler_LogsByStatus(t *testing.T) {
	hook := captureLogs(t)
	app := newTestApp(ErrorHandler)

	if r := get(t, app, "/fail"); r.status != fiber.StatusInternalServerError || strings.Contains(r.body, "템플릿 렌더 실패") {
		t.Fatalf("/fail = %d %q", r.status, r.body)
	}
	if r := get(t, app, "/forbidden"); r.status != fiber.StatusForbidden {
		t.Fatalf("/forbidden 상태 = %d, want 403", r.status)
	}
	get(t, app, "/ok")

	cases := []struct {
		path  string
		level log.Level
	}{
		{"/fail", log.ErrorLevel},
		{"/forbidden", log.WarnLevel},
	}
	for _, tc := range cases {
		entries := entriesFor(hook, tc.path)
		if len(entries) != 1 {
			t.Errorf("%s 로그 %d줄, want 1줄", tc.path, len(entries))
			continue
		}
		if entries[0].Level != tc.level {
			t.Errorf("%s 로그 레벨 = %s, want %s", tc.path, entries[0].Level, tc.level)
		}
		if entries[0].Data[log.ErrorKey] == nil {
			t.Errorf("%s 로그에 error 필드가 없습니다", tc.path)
		}
	}
	if n := len(entriesFor(hook, "/ok")); n != 0 {
		t.Errorf("정상 요청 /ok 로그 %d줄, want 0", n)
	}
}

// 응답 상태 코드는 Fiber 기본 핸들러와 같고, 본문에는 내부 에러 문자열이 들어가지 않아야 합니다.
func TestErrorHandler_GenericBody(t *testing.T) {
	captureLogs(t)
	ours := newTestApp(ErrorHandler)
	def := newTestApp(fiber.DefaultErrorHandler)

	for _, path := range []string{"/panic", "/fail", "/forbidden", "/ok", "/no-such-path"} {
		got, want := get(t, ours, path), get(t, def, path)
		if got.status != want.status {
			t.Errorf("%s 상태 = %d, 기본 핸들러 = %d", path, got.status, want.status)
		}
		if path != "/ok" && got.body == want.body {
			t.Errorf("%s 본문이 기본 핸들러와 같습니다(내부 문구 노출): %q", path, got.body)
		}
	}
}
