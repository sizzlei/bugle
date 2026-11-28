package notice

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"time"
)

// sendLockQuery 는 이번 분(DB 시각)의 발송 잠금을 시도하고 잠금 이름과 결과(1 = 잡음, 0 = 다른 세션이 잡고 있음)를 돌려줍니다.
//   - 이름이 분마다 다름(harbinger:send:YYYYMMDDHHMM) → 한 분의 발송이 1분을 넘겨도 다음 분 발송을 막지 않음
//   - 발송 대상 조회(GetNoticesToRunNow)와 같은 DB NOW() 기준 → 파드 시계가 조금 달라도 같은 이름
//   - 대기 0초 → 다른 파드가 잡았으면 기다리지 않고 바로 0
const sendLockQuery = `
	SELECT name, GET_LOCK(name, 0)
	FROM (SELECT CONCAT('harbinger:send:', DATE_FORMAT(NOW(), '%Y%m%d%H%i')) AS name) t`

// TryAcquireSendLock 은 이번 분 발송을 이 인스턴스가 맡을 수 있는지 MySQL GET_LOCK 으로 정합니다.
//
// 파드가 여럿이면(롤링 배포 중 · 레플리카 2 이상) 모두 같은 0초에 발송 대상을 조회하는데,
// 발송 이력은 발송 뒤에 기록되므로 이력 조건만으로는 같은 공지를 함께 보내게 됩니다.
// 잠금을 잡은 인스턴스만 발송하고, 다 끝나면 release 를 호출해 풉니다.
//
// GET_LOCK 은 세션(커넥션) 단위라 풀에서 전용 커넥션 1개를 잡아 release 까지 쥐고 있습니다.
// 인스턴스가 죽어 커넥션이 끊기면 MySQL 이 잠금을 자동으로 풉니다.
// 잡지 못하면 (nil, false, nil) 입니다.
func (s *Store) TryAcquireSendLock(ctx context.Context) (release func(), acquired bool, err error) {
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, false, err
	}

	var name string
	var got sql.NullInt64
	if err := conn.QueryRowContext(ctx, sendLockQuery).Scan(&name, &got); err != nil {
		_ = conn.Close()
		return nil, false, err
	}
	if !got.Valid {
		_ = conn.Close()
		return nil, false, fmt.Errorf("GET_LOCK(%s) 이 NULL 을 반환했습니다", name)
	}
	if got.Int64 != 1 {
		_ = conn.Close()
		return nil, false, nil
	}

	release = func() {
		// 해제에 실패해도 이름이 분 단위라 이미 지난 분의 잠금일 뿐 — 다음 발송에는 영향 없음
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var released sql.NullInt64
		if err := conn.QueryRowContext(ctx, "SELECT RELEASE_LOCK(?)", name).Scan(&released); err != nil {
			log.Printf("[WARN] 발송 잠금 해제 실패 (%s): %v", name, err)
		}
		_ = conn.Close()
	}
	return release, true, nil
}
