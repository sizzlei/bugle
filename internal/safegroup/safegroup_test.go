package safegroup

import (
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"

	log "github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
)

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

func TestGo_PanicBecomesError(t *testing.T) {
	hook := captureLogs(t)
	var ran atomic.Int32

	var eg Group
	eg.Go(func() error { ran.Add(1); return nil })
	eg.Go(func() error {
		ran.Add(1)
		var m map[string]int
		m["x"] = 1 // nil map 쓰기 → 패닉
		return nil
	})
	eg.Go(func() error { ran.Add(1); return nil })

	err := eg.Wait()
	if err == nil || !strings.Contains(err.Error(), "패닉") || !strings.Contains(err.Error(), "nil map") {
		t.Fatalf("Wait 에러 = %v, want 패닉 내용이 담긴 에러", err)
	}
	if ran.Load() != 3 {
		t.Errorf("실행된 고루틴 %d개, want 3", ran.Load())
	}

	entries := hook.AllEntries()
	if len(entries) != 1 {
		t.Fatalf("로그 %d줄, want 1줄", len(entries))
	}
	if entries[0].Level != log.ErrorLevel {
		t.Errorf("로그 레벨 = %s, want error", entries[0].Level)
	}
	if s, _ := entries[0].Data["stack"].(string); !strings.Contains(s, "safegroup_test.go") {
		t.Error("stack 필드에 패닉 위치(safegroup_test.go)가 없습니다")
	}
}

func TestGo_ErrorsUnchanged(t *testing.T) {
	hook := captureLogs(t)

	want := errors.New("DB 조회 실패")
	var failing Group
	failing.Go(func() error { return nil })
	failing.Go(func() error { return want })
	if err := failing.Wait(); !errors.Is(err, want) {
		t.Errorf("Wait 에러 = %v, want %v", err, want)
	}

	var ok Group
	ok.Go(func() error { return nil })
	ok.Go(func() error { return nil })
	if err := ok.Wait(); err != nil {
		t.Errorf("Wait 에러 = %v, want nil", err)
	}

	if n := len(hook.AllEntries()); n != 0 {
		t.Errorf("패닉이 없는데 로그 %d줄", n)
	}
}
