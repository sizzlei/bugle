package dashboard

import (
	"io"
	"strings"
	"testing"

	log "github.com/sirupsen/logrus"
)

// 병렬 조회 고루틴 안에서 패닉이 나도 프로세스가 죽지 않고 에러로 돌아와야 합니다.
// (errgroup 은 고루틴 패닉을 Wait 로 넘기지 않아, 예전에는 어떤 패닉 복구로도 잡히지 않고 서버가 종료됐습니다)
func TestGetDashboardData_GoroutinePanicBecomesError(t *testing.T) {
	prev := log.StandardLogger().Out
	log.SetOutput(io.Discard)
	t.Cleanup(func() { log.SetOutput(prev) })

	// 저장소가 없는 서비스 — 세 고루틴 모두 Store 호출에서 nil 포인터 패닉이 납니다.
	data, err := (&Service{}).GetDashboardData(1, "ADMIN")
	if err == nil {
		t.Fatalf("에러가 없습니다(data=%+v), want 패닉에서 바뀐 에러", data)
	}
	if !strings.Contains(err.Error(), "패닉") {
		t.Errorf("에러 = %q, want 패닉 내용", err)
	}
}
