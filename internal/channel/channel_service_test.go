package channel

import (
	"errors"
	"fmt"
	"testing"

	"github.com/go-sql-driver/mysql"
)

// TestDetailDuplicateError 는 상세 채널 등록 · 수정의 중복 키 에러가
// MySQL 원문 대신 안내 문구로 바뀌는지 확인합니다.
// (수정 전에는 수정 경로가 이 에러를 그대로 반환해 화면에 "Error 1062 ... Duplicate entry" 가 보였습니다.)
func TestDetailDuplicateError(t *testing.T) {
	req := CreateDetailRequest{ChannelName: "공지채널", ChannelID: "C222"}
	dup := func(key string) error {
		return &mysql.MySQLError{Number: 1062, Message: "Duplicate entry 'x' for key 'channel_details." + key + "'"}
	}

	cases := []struct {
		name string
		err  error
		want string // "" 이면 nil 기대
	}{
		{"채널명 중복", dup("udx_channel_details_01"), "이미 존재하는 채널명입니다: 공지채널"},
		{"채널 ID 중복", dup("udx_channel_details_02"), "이미 등록된 Slack 채널 ID입니다: C222"},
		{"그 밖의 중복", dup("PRIMARY"), "이미 등록된 채널명 또는 Slack 채널 ID입니다: 공지채널 / C222"},
		{"감싼 중복 에러", fmt.Errorf("저장 실패: %w", dup("udx_channel_details_01")), "이미 존재하는 채널명입니다: 공지채널"},
		{"중복이 아닌 MySQL 에러", &mysql.MySQLError{Number: 1451, Message: "foreign key"}, ""},
		{"일반 에러", errors.New("connection refused"), ""},
		{"에러 없음", nil, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := detailDuplicateError(tc.err, req)
			if tc.want == "" {
				if got != nil {
					t.Errorf("got %v, want nil", got)
				}
				return
			}
			if got == nil || got.Error() != tc.want {
				t.Errorf("got %v, want %q", got, tc.want)
			}
		})
	}
}
