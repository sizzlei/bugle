// Package flash 는 다음 화면에 한 번 보여 줄 안내 메시지(플래시)를 세션에 넣고 꺼냅니다.
//
// 플래시는 부가 정보입니다. 세션 저장소(DB)를 읽거나 쓰지 못하면 로그만 남기고 메시지를 생략하며,
// 호출한 화면 · 작업은 그대로 진행되게 합니다. (예전에는 세션 조회 에러를 버리고 nil 세션을 써서
// 패닉 → 서버 종료로 이어졌습니다)
package flash

import (
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/gofiber/utils/v2"
	log "github.com/sirupsen/logrus"
)

// 세션 키 — OTP 등록 · 인증 화면이 직접 쓰는 flash_error 와 같은 키입니다.
const (
	keySuccess = "flash_success"
	keyError   = "flash_error"
)

// Pop 은 저장된 성공 · 실패 안내를 꺼내고 세션에서 지웁니다. 지운 것이 있을 때만 세션을 저장합니다.
// 세션을 읽지 못하면 빈 값을 돌려줍니다(화면은 안내 문구 없이 그대로 표시).
func Pop(c fiber.Ctx, store *session.Store) (success, failure string) {
	sess, err := store.Get(c)
	if err != nil {
		warn(c, err, "세션을 읽지 못해 안내 메시지를 생략합니다")
		return "", ""
	}
	defer sess.Release() // v3: 세션 객체를 풀에 돌려줌(자동 반환 없음)

	success, hasSuccess := take(sess, keySuccess)
	failure, hasFailure := take(sess, keyError)
	if !hasSuccess && !hasFailure {
		return "", ""
	}
	// 세션 반납은 위 defer sess.Release() 가 합니다(v3 는 Save 가 반납하지 않음).
	if err := sess.Save(); err != nil {
		warn(c, err, "안내 메시지를 지운 세션을 저장하지 못했습니다(다음 화면에 한 번 더 보일 수 있음)")
	}
	return success, failure
}

// Success 는 다음 화면에 보일 성공 안내를 저장합니다.
func Success(c fiber.Ctx, store *session.Store, msg string) {
	set(c, store, keySuccess, msg)
}

// Error 는 다음 화면에 보일 실패 안내를 저장합니다.
func Error(c fiber.Ctx, store *session.Store, msg string) {
	set(c, store, keyError, msg)
}

func set(c fiber.Ctx, store *session.Store, key, msg string) {
	sess, err := store.Get(c)
	if err != nil {
		warn(c, err, "세션을 읽지 못해 안내 메시지를 남기지 못했습니다")
		return
	}
	defer sess.Release() // v3: 세션 객체를 풀에 돌려줌(자동 반환 없음)
	sess.Set(key, msg)
	if err := sess.Save(); err != nil {
		warn(c, err, "안내 메시지를 세션에 저장하지 못했습니다")
	}
}

// take 는 key 값을 꺼내 세션에서 지웁니다. 값이 있었는지도 함께 돌려줍니다.
func take(sess *session.Session, key string) (string, bool) {
	v := sess.Get(key)
	if v == nil {
		return "", false
	}
	sess.Delete(key)
	s, _ := v.(string)
	return s, true
}

func warn(c fiber.Ctx, err error, msg string) {
	// Fiber 는 c.Path() 문자열 메모리를 다음 요청에서 재사용하므로 복사해서 기록합니다.
	log.WithError(err).WithField("path", utils.CopyString(c.Path())).Warn("[flash] " + msg)
}
