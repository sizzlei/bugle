package runtimeenv

import (
	"testing"
	"time"
)

func TestMySQLOffsetDefault(t *testing.T) {
	if got := MySQLOffset(time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)); got != "+09:00" {
		t.Errorf("MySQLOffset = %q, want +09:00", got)
	}
}

func TestConfigure(t *testing.T) {
	defer Configure(Values{Timezone: DefaultTimezone, SlackVerify: true, LoginMaxFailures: DefaultLoginMaxFailures})

	if ok := Configure(Values{Timezone: "UTC", SlackVerify: false, LoginMaxFailures: 3}); !ok {
		t.Fatal("UTC 는 유효한 타임존이어야 합니다")
	}
	if TimezoneName() != "UTC" || SlackVerify() || LoginMaxFailures() != 3 {
		t.Fatalf("값이 반영되지 않았습니다: %s %v %d", TimezoneName(), SlackVerify(), LoginMaxFailures())
	}
	if got := MySQLOffset(time.Now()); got != "+00:00" {
		t.Errorf("UTC 오프셋 = %q", got)
	}
	if ok := Configure(Values{Timezone: "Nowhere/City", SlackVerify: true}); ok {
		t.Fatal("잘못된 타임존은 false 여야 합니다")
	}
	if TimezoneName() != "UTC" {
		t.Fatal("잘못된 타임존이면 기존 값을 유지해야 합니다")
	}
	if LoginMaxFailures() != 3 {
		t.Fatal("0 이하 실패 횟수는 무시해야 합니다")
	}
}
