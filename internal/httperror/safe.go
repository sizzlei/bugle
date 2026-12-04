// Package httperror 는 사용자에게 돌려줄 오류 문구에서 내부 정보를 걸러냅니다.
// Harpoon internal/httperror/safe.go 와 같은 기준입니다.
package httperror

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"net"

	"github.com/go-sql-driver/mysql"
	log "github.com/sirupsen/logrus"
)

// GenericMessage 는 내부 오류를 숨길 때 쓰는 문구입니다.
const GenericMessage = "요청을 처리하지 못했습니다. 잠시 후 다시 시도하거나 관리자에게 문의하세요."

// SafeMessage 는 사용자에게 돌려줄 오류 문구를 고릅니다.
//
// 서비스 계층의 검증 오류(fmt.Errorf 로 만든 안내 문구)는 그대로 돌려주고,
// DB 드라이버 · 네트워크 · 컨텍스트 오류처럼 내부 정보(SQL · 테이블 · 호스트 주소)가 담길 수 있는 오류는
// 서버 로그에만 남기고 일반 문구로 바꿉니다.
func SafeMessage(err error) string {
	if err == nil {
		return ""
	}
	if isInternal(err) {
		log.WithError(err).Warn("[httperror] 내부 오류를 일반 문구로 응답")
		return GenericMessage
	}
	return err.Error()
}

func isInternal(err error) bool {
	var mysqlErr *mysql.MySQLError
	var netErr net.Error
	var opErr *net.OpError
	switch {
	case errors.As(err, &mysqlErr), errors.As(err, &netErr), errors.As(err, &opErr):
		return true
	case errors.Is(err, driver.ErrBadConn), errors.Is(err, sql.ErrConnDone), errors.Is(err, sql.ErrTxDone),
		errors.Is(err, mysql.ErrInvalidConn), errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return true
	}
	return false
}
