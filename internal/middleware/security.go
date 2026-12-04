package middleware

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/gofiber/fiber/v3"
)

// LocalsCSPNonce 는 요청별 CSP nonce 를 담는 Locals 키입니다.
// 템플릿은 PassLocalsToViews 로 {{.cspNonce}} 를 읽어 인라인 <script nonce="…"> 에 넣습니다.
const LocalsCSPNonce = "cspNonce"

// SecurityHeaders 는 모든 응답에 보안 헤더를 붙입니다.
//
//   - Content-Security-Policy: 스크립트는 self + 요청별 nonce 만 허용(인라인 이벤트 핸들러 · eval 불가).
//     스타일도 self 만 허용합니다(인라인 <style> · style 속성 불가 — 화면은 클래스만 쓰고, htmx 의
//     기본 인디케이터 <style> 은 layout 의 htmx-config 로 끕니다). JS 의 element.style 조작(CSSOM)은 영향 없음.
//     Slack 미리보기가 외부 이미지(아바타 등)를 그리므로 img-src 에 https: 를 둡니다.
//   - X-Content-Type-Options: nosniff, X-Frame-Options: DENY(+ frame-ancestors 'none'), Referrer-Policy: same-origin
//   - Permissions-Policy: 카메라 · 마이크 · 위치 등 쓰지 않는 브라우저 기능 차단
//   - Cross-Origin-Opener-Policy · Cross-Origin-Resource-Policy: same-origin (다른 사이트 창 · 자원 공유 차단)
//   - Cache-Control: no-store (정적 자원 /public 제외)
//   - hsts() 가 true(HTTPS 운영)면 Strict-Transport-Security
func SecurityHeaders(hsts func() bool) fiber.Handler {
	return func(c fiber.Ctx) error {
		nonce := newNonce()
		c.Locals(LocalsCSPNonce, nonce)
		c.Set("Content-Security-Policy", fmt.Sprintf(
			"default-src 'self'; script-src 'self' 'nonce-%s'; style-src 'self'; "+
				"img-src 'self' data: https:; font-src 'self' data:; connect-src 'self'; "+
				"object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'", nonce))
		c.Set("X-Content-Type-Options", "nosniff")
		c.Set("X-Frame-Options", "DENY")
		c.Set("Referrer-Policy", "same-origin")
		c.Set("Permissions-Policy", permissionsPolicy)
		c.Set("Cross-Origin-Opener-Policy", "same-origin")
		c.Set("Cross-Origin-Resource-Policy", "same-origin")
		// 화면 · API 응답에는 OTP QR · 등록 코드 같은 1회성 비밀값이 실릴 수 있어 캐시하지 않습니다(정적 자원 제외).
		if !strings.HasPrefix(c.Path(), "/public/") {
			c.Set(fiber.HeaderCacheControl, "no-store")
		}
		if hsts != nil && hsts() {
			c.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		return c.Next()
	}
}

// permissionsPolicy 는 Bugle 이 쓰지 않는 브라우저 기능을 모두 끕니다.
const permissionsPolicy = "accelerometer=(), autoplay=(), camera=(), display-capture=(), geolocation=(), gyroscope=(), " +
	"magnetometer=(), microphone=(), midi=(), payment=(), usb=()"

func newNonce() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand 실패는 사실상 없지만, 실패하면 nonce 없는 정책(인라인 스크립트 차단)으로 둡니다.
		return "unavailable"
	}
	return base64.StdEncoding.EncodeToString(b)
}
