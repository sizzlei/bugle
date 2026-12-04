package httperror

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/go-sql-driver/mysql"
)

func TestSafeMessage(t *testing.T) {
	dup := &mysql.MySQLError{Number: 1062, Message: "Duplicate entry 'a' for key 'udx_channel_detail_01'"}
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"nil", nil, ""},
		{"검증 오류는 그대로", errors.New("채널 이름을 입력하세요"), "채널 이름을 입력하세요"},
		{"MySQL 오류는 숨김", dup, GenericMessage},
		{"감싼 MySQL 오류도 숨김", fmt.Errorf("저장 실패: %w", dup), GenericMessage},
		{"컨텍스트 만료", fmt.Errorf("조회: %w", context.DeadlineExceeded), GenericMessage},
		{"연결 끊김", mysql.ErrInvalidConn, GenericMessage},
	}
	for _, tc := range cases {
		if got := SafeMessage(tc.err); got != tc.want {
			t.Errorf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
}
