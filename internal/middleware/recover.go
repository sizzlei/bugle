package middleware

import (
	"errors"
	"fmt"
	"runtime/debug"

	"github.com/gofiber/fiber/v2"
	fiberrecover "github.com/gofiber/fiber/v2/middleware/recover"
	"github.com/gofiber/fiber/v2/utils"
	log "github.com/sirupsen/logrus"
)

// requestFields 는 로그에 남길 요청 정보입니다.
// Fiber 는 c.Method() · c.Path() 문자열의 메모리를 다음 요청에서 재사용하므로 복사해서 넣습니다
// (복사하지 않으면 로그 항목을 나중에 읽을 때 다른 요청의 경로로 바뀌어 있습니다).
func requestFields(c *fiber.Ctx) log.Fields {
	return log.Fields{
		"method": utils.CopyString(c.Method()),
		"path":   utils.CopyString(c.Path()),
	}
}

// localsPanicLogged 는 Recover 가 이미 패닉을 기록했음을 ErrorHandler 에 알리는 Locals 키입니다.
// 패닉 1건이 로그 2줄(패닉 + 요청 처리 실패)로 남지 않게 합니다.
const localsPanicLogged = "panic_logged"

// Recover 는 핸들러 · 미들웨어에서 난 패닉을 잡아 서버 프로세스가 죽지 않게 합니다.
//
// Fiber(fasthttp)는 요청 처리 중 패닉을 복구하지 않아, 이 미들웨어가 없으면 패닉 한 번에
// 프로세스가 종료되고 재기동될 때까지 로드밸런서가 502 를 냅니다. 패닉은 에러로 바뀌어
// ErrorHandler 로 넘어가므로 그 요청만 500 으로 끝납니다.
//
// 모든 경로를 감싸도록 fiber.New 바로 다음, 다른 미들웨어보다 먼저 등록해야 합니다.
func Recover() fiber.Handler {
	return fiberrecover.New(fiberrecover.Config{
		EnableStackTrace: true,
		StackTraceHandler: func(c *fiber.Ctx, e interface{}) {
			// 스택을 필드로 넣어 패닉 1건이 로그 1줄로 남게 합니다.
			log.WithFields(requestFields(c)).WithFields(log.Fields{
				"panic": fmt.Sprint(e),
				"stack": string(debug.Stack()),
			}).Error("패닉 복구 — 이 요청만 500 으로 끝내고 서버는 계속 동작합니다")
			c.Locals(localsPanicLogged, true)
		},
	})
}

// ErrorHandler 는 핸들러가 반환한 에러를 응답으로 바꿉니다.
//
// 상세(에러 문자열 · SQL · 경로)는 서버 로그에만 남기고, 응답에는 상태별 일반 문구만 보냅니다.
// 5xx 는 Error, 4xx(CSRF 거절 · 없는 경로 등)는 Warn 입니다.
func ErrorHandler(c *fiber.Ctx, err error) error {
	code := fiber.StatusInternalServerError
	var fe *fiber.Error
	if errors.As(err, &fe) {
		code = fe.Code
	}

	if logged, _ := c.Locals(localsPanicLogged).(bool); !logged {
		entry := log.WithFields(requestFields(c)).WithField("status", code).WithError(err)
		if code >= fiber.StatusInternalServerError {
			entry.Error("요청 처리 실패")
		} else {
			entry.Warn("요청 거절")
		}
	}

	c.Set(fiber.HeaderContentType, fiber.MIMETextPlainCharsetUTF8)
	return c.Status(code).SendString(publicMessage(code))
}

// publicMessage 는 응답에 내보내는 일반 문구입니다.
func publicMessage(code int) string {
	switch {
	case code == fiber.StatusNotFound:
		return "페이지를 찾을 수 없습니다."
	case code == fiber.StatusForbidden:
		return "요청이 거부되었습니다. 페이지를 새로 고친 뒤 다시 시도하세요."
	case code == fiber.StatusRequestEntityTooLarge:
		return "요청 크기가 너무 큽니다."
	case code == fiber.StatusTooManyRequests:
		return "요청이 너무 많습니다. 잠시 후 다시 시도하세요."
	case code >= fiber.StatusInternalServerError:
		return "서버 오류가 발생했습니다. 잠시 후 다시 시도하세요."
	default:
		return "잘못된 요청입니다."
	}
}
