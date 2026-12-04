package auth

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/gofiber/template/html/v3"
)

// TestHandleShowSetupOTP_AfterWrongCode 는 OTP 등록 코드를 틀린 직후(flash_error 가
// 세션에 남은 상태) 등록 화면을 다시 열어도 서버가 패닉하지 않는지 확인합니다.
//
// Fiber v2 의 Session.Save() 는 저장 뒤 세션 객체를 풀에 반납했습니다. 예전 핸들러는
// 같은 요청에서 Save 를 두 번 호출해, 두 번째 호출이 반납된 객체의 nil 설정을
// 참조하며 패닉했고 recover 가 없어 서버 프로세스가 종료됐습니다.
// v3 는 Save 가 반납하지 않고 핸들러의 defer sess.Release() 가 반납합니다 — 회귀 방지용으로 유지합니다.
func TestHandleShowSetupOTP_AfterWrongCode(t *testing.T) {
	store := session.NewStore() // 메모리 저장소 — DB 불필요
	h := NewAuthHandler(&Service{}, store, nil)

	app := fiber.New(fiber.Config{Views: html.New("../../web/views", ".html")})

	// POST /auth/setup-otp 에서 코드를 틀렸을 때 남는 세션 상태를 그대로 만듭니다.
	const wrongCodeMsg = "인증 코드가 올바르지 않습니다. 다시 시도해 주세요."
	app.Get("/seed", func(c fiber.Ctx) error {
		sess, err := store.Get(c)
		if err != nil {
			return err
		}
		sess.Set("otp_setup_email", "tester@example.com")
		sess.Set("otp_setup_verified", true) // Slack 본인 확인(또는 꺼짐)을 통과한 상태
		sess.Set("flash_error", wrongCodeMsg)
		return sess.Save()
	})
	app.Get("/auth/setup-otp", h.HandleShowSetupOTP)
	app.Get("/peek", func(c fiber.Ctx) error {
		sess, err := store.Get(c)
		if err != nil {
			return err
		}
		return c.JSON(fiber.Map{
			"has_secret": sess.Get("otp_setup_secret") != nil,
			"has_flash":  sess.Get("flash_error") != nil,
		})
	})

	// 1) 세션 준비 → 세션 쿠키 확보
	seedResp := doRequest(t, app, "/seed", nil)
	cookies := seedResp.Cookies()
	if len(cookies) == 0 {
		t.Fatal("세션 쿠키가 발급되지 않았습니다")
	}

	// 2) 등록 화면 다시 열기 — 수정 전에는 여기서 패닉
	resp := doRequest(t, app, "/auth/setup-otp", cookies)
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != fiber.StatusOK {
		t.Fatalf("상태 코드 = %d, want 200 (body: %s)", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), wrongCodeMsg) {
		t.Error("오입력 안내 문구가 화면에 보이지 않습니다")
	}

	// 3) 세션 상태 — 새 비밀키는 저장되고, 보여 준 flash_error 는 지워져야 합니다.
	peekResp := doRequest(t, app, "/peek", cookies)
	var state struct {
		HasSecret bool `json:"has_secret"`
		HasFlash  bool `json:"has_flash"`
	}
	if err := json.NewDecoder(peekResp.Body).Decode(&state); err != nil {
		t.Fatalf("세션 상태 응답 파싱 실패: %v", err)
	}
	if !state.HasSecret {
		t.Error("otp_setup_secret 이 세션에 저장되지 않았습니다")
	}
	if state.HasFlash {
		t.Error("flash_error 가 세션에 남아 있습니다")
	}
}

func doRequest(t *testing.T, app *fiber.App, path string, cookies []*http.Cookie) *http.Response {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for _, ck := range cookies {
		req.AddCookie(ck)
	}
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("GET %s 실패: %v", path, err)
	}
	return resp
}

// 본인 확인(등록 코드 · Slack)을 거치지 않은 세션은 OTP QR 을 받을 수 없어야 합니다.
func TestHandleShowSetupOTP_RequiresVerification(t *testing.T) {
	store := session.NewStore()
	h := NewAuthHandler(&Service{}, store, nil)
	app := fiber.New()
	app.Get("/seed", func(c fiber.Ctx) error {
		sess, err := store.Get(c)
		if err != nil {
			return err
		}
		sess.Set("otp_setup_email", "tester@example.com")
		return sess.Save()
	})
	app.Get("/auth/setup-otp", h.HandleShowSetupOTP)

	cookies := doRequest(t, app, "/seed", nil).Cookies()
	resp := doRequest(t, app, "/auth/setup-otp", cookies)
	if resp.StatusCode != fiber.StatusSeeOther || resp.Header.Get(fiber.HeaderLocation) != "/auth/verify" {
		t.Fatalf("미확인 세션 = %d %q, want 303 /auth/verify", resp.StatusCode, resp.Header.Get(fiber.HeaderLocation))
	}
}
