package notice

import (
	"time"

	"bugle/internal/runtimeenv"
)

// splitByEndDate 는 공지를 진행 중(종료일이 오늘 이후)과 종료(종료일이 오늘 이전)로 나눕니다.
//
// 오늘은 now 를 서비스 기준 시간대(설정 server_timezone, 기본 Asia/Seoul)로 바꾼 날짜입니다 —
// 대시보드 · 스케줄러가 쓰는 DB CURDATE() 와 같은 기준(DSN 의 세션 time_zone 으로 맞춤).
// 컨테이너 시간대(UTC)의 날짜를 쓰면 KST 00~09시에 어제 끝난 공지가 진행 중으로 보입니다.
// 종료일은 DB DATE 값의 연 · 월 · 일만 씁니다. 두 날짜를 같은 기준(UTC 00:00)으로 만들어 비교합니다.
func splitByEndDate(notices []NoticeSchedule, now time.Time) (active, ended []NoticeSchedule) {
	for _, n := range notices {
		if isEnded(&n, now) {
			ended = append(ended, n)
		} else {
			active = append(active, n)
		}
	}
	return active, ended
}

// isEnded 는 공지의 종료일이 오늘(서비스 시간대) 이전인지 — 발송이 모두 끝났는지 — 를 돌려줍니다.
// 종료된 공지는 수정할 수 없고(UpdateNotice), 화면에서는 읽기 전용 + [재사용하기]로 보여 줍니다.
func isEnded(n *NoticeSchedule, now time.Time) bool {
	t := now.In(runtimeenv.Location())
	today := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	e := n.NoticeEndDe
	endDate := time.Date(e.Year(), e.Month(), e.Day(), 0, 0, 0, 0, time.UTC)
	return endDate.Before(today)
}
