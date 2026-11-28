package runtimeenv

import (
	"testing"
	"time"
)

func TestMySQLOffset(t *testing.T) {
	// 기본값(Asia/Seoul) 기준 — 테스트 환경에 HARBINGER_TIMEZONE 이 없다고 가정
	t.Setenv(envTimezone, "")
	if got := MySQLOffset(time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)); got != "+09:00" {
		t.Errorf("MySQLOffset = %q, want +09:00", got)
	}
}

func TestParseBool(t *testing.T) {
	cases := []struct {
		raw  string
		def  bool
		want bool
	}{
		{"", true, true},
		{"false", true, false},
		{"0", true, false},
		{"TRUE", false, true},
		{"nope", true, true},
	}
	for _, c := range cases {
		if got := parseBool(c.raw, c.def); got != c.want {
			t.Errorf("parseBool(%q, %v) = %v, want %v", c.raw, c.def, got, c.want)
		}
	}
}
