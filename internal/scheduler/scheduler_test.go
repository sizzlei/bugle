package scheduler

import (
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	log "github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"

	"harbinger/internal/notice"
)

// captureLogs 는 표준 logrus 로거의 출력을 버리고 기록만 모읍니다.
func captureLogs(t *testing.T) *logtest.Hook {
	t.Helper()
	prev := log.StandardLogger().Out
	log.SetOutput(io.Discard)
	hook := logtest.NewGlobal()
	t.Cleanup(func() {
		log.SetOutput(prev)
		log.StandardLogger().ReplaceHooks(make(log.LevelHooks))
	})
	return hook
}

func panicEntries(hook *logtest.Hook) []*log.Entry {
	var out []*log.Entry
	for _, e := range hook.AllEntries() {
		if e.Data["panic"] != nil {
			out = append(out, e)
		}
	}
	return out
}

// recorder 는 send 가 어떤 공지로 불렸는지 기록합니다(고루틴에서 동시에 불림).
type recorder struct {
	mu     sync.Mutex
	called map[uint64]bool
}

func (r *recorder) mark(id uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.called == nil {
		r.called = map[uint64]bool{}
	}
	r.called[id] = true
}

func notices(ids ...uint64) []notice.NoticeSchedule {
	out := make([]notice.NoticeSchedule, 0, len(ids))
	for _, id := range ids {
		out = append(out, notice.NoticeSchedule{ID: id})
	}
	return out
}

// 공지 하나의 발송에서 패닉이 나도 그 공지만 건너뛰고, 다른 공지는 발송되며 프로세스는 살아 있어야 합니다.
func TestDispatch_PanicSkipsOnlyThatNotice(t *testing.T) {
	hook := captureLogs(t)
	var rec recorder

	dispatch(notices(1, 2, 3), func(n *notice.NoticeSchedule) error {
		rec.mark(n.ID)
		if n.ID == 2 {
			var m map[string]int
			m["x"] = 1 // nil map 쓰기 → 패닉
		}
		return nil
	})

	for _, id := range []uint64{1, 2, 3} {
		if !rec.called[id] {
			t.Errorf("공지 %d 의 발송이 호출되지 않았습니다", id)
		}
	}
	entries := panicEntries(hook)
	if len(entries) != 1 {
		t.Fatalf("패닉 로그 %d줄, want 1줄", len(entries))
	}
	e := entries[0]
	if e.Level != log.ErrorLevel {
		t.Errorf("로그 레벨 = %s, want error", e.Level)
	}
	if e.Data["notice_id"] != uint64(2) {
		t.Errorf("notice_id = %v, want 2", e.Data["notice_id"])
	}
	if p, _ := e.Data["panic"].(string); !strings.Contains(p, "nil map") {
		t.Errorf("panic 필드 = %q", p)
	}
	if s, _ := e.Data["stack"].(string); !strings.Contains(s, "scheduler_test.go") {
		t.Error("stack 필드에 패닉 위치(scheduler_test.go)가 없습니다")
	}
}

// 발송 실패(에러 반환)는 예전처럼 '공지 처리 실패' 로그만 남기고, 패닉 로그는 없어야 합니다.
func TestDispatch_ErrorIsLoggedWithoutPanic(t *testing.T) {
	hook := captureLogs(t)
	var rec recorder

	dispatch(notices(1, 2), func(n *notice.NoticeSchedule) error {
		rec.mark(n.ID)
		if n.ID == 2 {
			return errors.New("Slack 발송 실패")
		}
		return nil
	})

	if !rec.called[1] || !rec.called[2] {
		t.Fatalf("호출된 공지 = %v, want 1 · 2", rec.called)
	}
	if n := len(panicEntries(hook)); n != 0 {
		t.Errorf("패닉 로그 %d줄, want 0", n)
	}
	var failed int
	for _, e := range hook.AllEntries() {
		if e.Message == "[Scheduler] 공지 처리 실패" && e.Data["notice_id"] == uint64(2) {
			failed++
		}
	}
	if failed != 1 {
		t.Errorf("'공지 처리 실패' 로그 %d줄, want 1줄", failed)
	}
}

// 발송 대상 조회 단계의 패닉도 잡혀야 합니다(cron 은 작업 패닉을 복구하지 않음).
func TestCheckAndSendNotices_RecoversLookupPanic(t *testing.T) {
	hook := captureLogs(t)

	// 저장소가 없는 스케줄러 — 조회에서 nil 포인터 패닉이 납니다.
	(&Scheduler{}).checkAndSendNotices()

	entries := panicEntries(hook)
	if len(entries) != 1 {
		t.Fatalf("패닉 로그 %d줄, want 1줄", len(entries))
	}
	if entries[0].Data["stage"] != "발송 대상 조회" {
		t.Errorf("stage = %v", entries[0].Data["stage"])
	}
}
