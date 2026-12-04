// Package safegroup 은 고루틴 패닉을 에러로 바꿔 주는 errgroup.Group 입니다.
//
// golang.org/x/sync/errgroup 은 고루틴의 패닉을 Wait 로 넘기지 않습니다(의도된 설계).
// 그래서 errgroup 고루틴 안의 패닉은 HTTP 패닉 복구(middleware.Recover)나 스케줄러 복구로 잡히지 않고
// 서버 프로세스를 종료시킵니다. Group.Go 는 패닉을 잡아 스택을 로그로 남기고, 에러로 바꿔 Wait 가 돌려주게 합니다.
//
// errgroup.Group 자리에 그대로 쓰면 됩니다: var eg safegroup.Group
package safegroup

import (
	"fmt"
	"runtime/debug"

	log "github.com/sirupsen/logrus"
	"golang.org/x/sync/errgroup"
)

// Group 은 Go 만 패닉 복구로 감싼 errgroup.Group 입니다. Wait 등은 그대로 물려받습니다.
type Group struct {
	errgroup.Group
}

// Go 는 f 를 새 고루틴에서 실행합니다. f 가 패닉하면 값 · 스택을 Error 로그로 남기고
// 에러로 바꿔 Wait 가 돌려주게 합니다.
func (g *Group) Go(f func() error) {
	g.Group.Go(func() (err error) {
		defer func() {
			if r := recover(); r != nil {
				log.WithFields(log.Fields{
					"panic": fmt.Sprint(r),
					"stack": string(debug.Stack()),
				}).Error("[safegroup] 병렬 조회 고루틴 패닉 복구 — 에러로 바꿔 넘깁니다")
				err = fmt.Errorf("병렬 조회 중 패닉: %v", r)
			}
		}()
		return f()
	})
}
