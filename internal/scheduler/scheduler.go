package scheduler

import (
	"context"
	"fmt"
	"runtime/debug"
	"sync"
	"time"

	"github.com/robfig/cron/v3"
	log "github.com/sirupsen/logrus"

	"bugle/internal/notice" // (notice.Store와 notice.Service가 모두 필요)
)

// (SlackMessageWrapper, SlackMentionBlock 구조체 모두 제거)

// lockAcquireTimeout 은 발송 잠금을 시도하는 쿼리의 제한 시간입니다 (GET_LOCK 자체는 기다리지 않음).
const lockAcquireTimeout = 5 * time.Second

// Scheduler 는 매분 정각마다 발송 대상 공지를 DB 에서 가져와 noticeService 로 위임하는
// 백그라운드 cron 워커입니다. cmd/bugle/server.go 에서 Start/Stop 으로 라이프사이클을 관리합니다.
type Scheduler struct {
	cron          *cron.Cron
	noticeStore   *notice.Store
	noticeService *notice.Service
}

// NewScheduler 는 Scheduler 의 생성자입니다.
func NewScheduler(ns *notice.Store, nSvc *notice.Service) *Scheduler {
	c := cron.New()
	return &Scheduler{
		cron:          c,
		noticeStore:   ns,
		noticeService: nSvc,
	}
}

// Start 는 cron 을 시작합니다 ('* * * * *' — 매분 정각 트리거).
func (s *Scheduler) Start() {
	log.Info("Bugle 스케줄러가 시작됩니다.")
	// 매분 정각에 fire (부팅 시점 기준 1m 간격이 아니라 분 경계 정렬)
	if _, err := s.cron.AddFunc("* * * * *", s.checkAndSendNotices); err != nil {
		log.Errorf("스케줄러 등록 실패: %v", err)
		return
	}
	s.cron.Start()
}

// AddJob 은 발송 외의 정기 작업(계정 점검 등)을 cron 표현식으로 등록합니다. Start 전에 부릅니다.
// 작업 안의 패닉은 로그만 남기고 다음 실행에 영향을 주지 않습니다.
func (s *Scheduler) AddJob(spec, name string, fn func()) {
	if _, err := s.cron.AddFunc(spec, func() {
		defer func() {
			if r := recover(); r != nil {
				log.Errorf("정기 작업(%s) 패닉: %v\n%s", name, r, debug.Stack())
			}
		}()
		fn()
	}); err != nil {
		log.Errorf("정기 작업(%s) 등록 실패: %v", name, err)
	}
}

// Stop 은 우아한 종료 — 진행 중인 작업이 끝날 때까지 대기 후 cron 정지.
func (s *Scheduler) Stop() {
	log.Info("Bugle 스케줄러가 중지됩니다.")
	ctx := s.cron.Stop()
	<-ctx.Done()
}

// checkAndSendNotices 는 매분 cron tick 마다 실행되는 작업 함수.
// notice_store.GetNoticesToRunNow 가 (시각·간격·중복방지 가드) 통과 row 만 반환하므로
// 결과 슬라이스의 모든 row 는 즉시 발송 대상.
func (s *Scheduler) checkAndSendNotices() {
	// cron 은 작업의 패닉을 복구하지 않습니다 — 여기서 잡지 않으면 서버 프로세스가 종료됩니다.
	defer recoverPanic(log.Fields{"stage": "발송 대상 조회"})

	// 이번 분 발송은 한 인스턴스만 — 파드가 여럿이어도(롤링 배포 · 레플리카) 같은 공지를 두 번 보내지 않게
	lockCtx, cancel := context.WithTimeout(context.Background(), lockAcquireTimeout)
	release, acquired, err := s.noticeStore.TryAcquireSendLock(lockCtx)
	cancel()
	if err != nil {
		log.WithError(err).Error("[Scheduler] 발송 잠금 실패 — 이번 분은 건너뜁니다")
		return
	}
	if !acquired {
		log.Debug("[Scheduler] 다른 인스턴스가 이번 분 발송을 맡았습니다")
		return
	}
	defer release() // 발송(dispatch)이 모두 끝난 뒤 해제

	notices, err := s.noticeStore.GetNoticesToRunNow()
	if err != nil {
		log.WithError(err).Error("[Scheduler] 공지 목록 조회 실패")
		return
	}
	if len(notices) == 0 {
		return
	}

	log.WithField("count", len(notices)).Info("[Scheduler] 공지 발송을 시작합니다")
	dispatch(notices, s.noticeService.SendScheduledNotice)
}

// dispatch 는 공지마다 고루틴으로 send 를 호출하고 모두 끝날 때까지 기다립니다.
// 고루틴의 패닉은 다른 고루틴(cron 작업)에서 잡을 수 없으므로 고루틴마다 복구합니다.
// 패닉이 난 공지만 건너뛰고 나머지 공지는 그대로 발송됩니다.
func dispatch(notices []notice.NoticeSchedule, send func(*notice.NoticeSchedule) error) {
	var wg sync.WaitGroup
	for _, ns := range notices {
		wg.Add(1)
		go func(n notice.NoticeSchedule) {
			defer wg.Done()                                   // 패닉이 나도 실행 → Wait 가 멈추지 않음
			defer recoverPanic(log.Fields{"notice_id": n.ID}) // defer 는 역순 — 복구가 먼저
			if err := send(&n); err != nil {
				log.WithFields(log.Fields{"notice_id": n.ID}).
					WithError(err).Error("[Scheduler] 공지 처리 실패")
			}
		}(ns)
	}
	wg.Wait()
}

// recoverPanic 은 스케줄러 작업의 패닉을 잡아 로그 1줄(값 · 스택)로 남깁니다.
// recover 는 defer 된 함수 안에서 직접 불려야 동작하므로 반드시 `defer recoverPanic(...)` 로 겁니다.
func recoverPanic(fields log.Fields) {
	if r := recover(); r != nil {
		log.WithFields(fields).WithFields(log.Fields{
			"panic": fmt.Sprint(r),
			"stack": string(debug.Stack()),
		}).Error("[Scheduler] 패닉 복구 — 이 작업만 건너뛰고 스케줄러는 계속 동작합니다")
	}
}

// (processNotice 함수 제거됨)