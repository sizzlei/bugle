package middleware

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
)

func TestSecurityHeaders(t *testing.T) {
	https := false
	app := fiber.New()
	app.Use(SecurityHeaders(func() bool { return https }))
	app.Get("/page", func(c *fiber.Ctx) error { return c.SendString(c.Locals(LocalsCSPNonce).(string)) })
	app.Get("/public/x.js", func(c *fiber.Ctx) error { return c.SendString("x") })

	resp, err := app.Test(httptest.NewRequest("GET", "/page", nil))
	if err != nil {
		t.Fatal(err)
	}
	csp := resp.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self' 'nonce-") || !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("CSP = %q", csp)
	}
	for h, want := range map[string]string{
		"X-Content-Type-Options": "nosniff", "X-Frame-Options": "DENY",
		"Referrer-Policy": "same-origin", "Cache-Control": "no-store",
	} {
		if got := resp.Header.Get(h); got != want {
			t.Errorf("%s = %q, want %q", h, got, want)
		}
	}
	if resp.Header.Get("Strict-Transport-Security") != "" {
		t.Error("HTTP 인데 HSTS 가 붙었습니다")
	}

	resp, _ = app.Test(httptest.NewRequest("GET", "/public/x.js", nil))
	if resp.Header.Get("Cache-Control") == "no-store" {
		t.Error("정적 자원에 no-store 가 붙었습니다")
	}

	https = true
	resp, _ = app.Test(httptest.NewRequest("GET", "/page", nil))
	if resp.Header.Get("Strict-Transport-Security") == "" {
		t.Error("HTTPS 인데 HSTS 가 없습니다")
	}
}
