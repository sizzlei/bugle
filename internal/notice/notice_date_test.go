package notice

import (
	"testing"
	"time"
)

// DB DATE 값은 parseTime(loc=UTC)으로 읽혀 UTC 00:00 이 됩니다.
func dbDate(y int, m time.Month, d int) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func TestSplitByEndDate_UsesKSTToday(t *testing.T) {
	notices := []NoticeSchedule{
		{NoticeTitle: "어제 종료", NoticeEndDe: dbDate(2026, 11, 27)},
		{NoticeTitle: "오늘 종료", NoticeEndDe: dbDate(2026, 11, 28)},
	}

	cases := []struct {
		name       string
		now        time.Time
		wantActive []string
		wantEnded  []string
	}{
		{
			// 컨테이너(UTC) 날짜는 11-27 이지만 KST 로는 11-28 — 지금 버그가 나는 시간대
			name:       "KST 11-28 08:30 (UTC 11-27 23:30)",
			now:        time.Date(2026, 11, 27, 23, 30, 0, 0, time.UTC),
			wantActive: []string{"오늘 종료"},
			wantEnded:  []string{"어제 종료"},
		},
		{
			name:       "KST 11-28 10:00 (UTC 11-28 01:00)",
			now:        time.Date(2026, 11, 28, 1, 0, 0, 0, time.UTC),
			wantActive: []string{"오늘 종료"},
			wantEnded:  []string{"어제 종료"},
		},
		{
			// 종료일 당일 마지막 순간까지 진행 중
			name:       "KST 11-27 23:59 (UTC 11-27 14:59)",
			now:        time.Date(2026, 11, 27, 14, 59, 0, 0, time.UTC),
			wantActive: []string{"어제 종료", "오늘 종료"},
			wantEnded:  nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			active, ended := splitByEndDate(notices, tc.now)
			if got := titles(active); !equal(got, tc.wantActive) {
				t.Errorf("진행 중 = %v, want %v", got, tc.wantActive)
			}
			if got := titles(ended); !equal(got, tc.wantEnded) {
				t.Errorf("종료 = %v, want %v", got, tc.wantEnded)
			}
		})
	}
}

func titles(ns []NoticeSchedule) []string {
	var out []string
	for _, n := range ns {
		out = append(out, n.NoticeTitle)
	}
	return out
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestIsEnded 는 종료일 당일까지는 수정 가능(진행 중)이고, 다음 날(서비스 시간대 기준)부터
// 종료(수정 잠금 · 재사용 대상)로 보는지 확인합니다.
func TestIsEnded(t *testing.T) {
	n := &NoticeSchedule{NoticeEndDe: dbDate(2026, 11, 28)}
	cases := []struct {
		name string
		now  time.Time
		want bool
	}{
		{"종료일 당일 KST 23:59", time.Date(2026, 11, 28, 14, 59, 0, 0, time.UTC), false},
		{"다음 날 KST 00:00", time.Date(2026, 11, 28, 15, 0, 0, 0, time.UTC), true},
		{"종료일 전날", time.Date(2026, 11, 27, 3, 0, 0, 0, time.UTC), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isEnded(n, tc.now); got != tc.want {
				t.Errorf("isEnded = %v, want %v", got, tc.want)
			}
		})
	}
}
