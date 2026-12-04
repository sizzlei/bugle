package auth

import (
	"fmt"

	log "github.com/sirupsen/logrus"

	"bugle/internal/audit"
	"bugle/internal/runtimeenv"
)

// SetSuperAdminID 는 미사용 잠금에서 제외할 초기 관리자(설치 위저드에서 등록한 관리자) ID 를 정합니다.
func (s *Service) SetSuperAdminID(id uint64) { s.superAdminID.Store(id) }

// SuperAdminID 는 초기 관리자 ID 입니다(0 이면 없음).
func (s *Service) SuperAdminID() uint64 { return s.superAdminID.Load() }

// SetAudit 은 자동 조치를 남길 감사 로그 저장소를 정합니다.
func (s *Service) SetAudit(a *audit.Store) { s.audit = a }

// lockIfInactive 는 로그인하려는 계정이 미사용 기간(설정 inactive_lock_days)을 넘겼으면 잠급니다.
// 조회 실패는 로그만 남기고 로그인을 막지 않습니다(정기 점검이 다시 잠금).
func (s *Service) lockIfInactive(user *User) bool {
	days := runtimeenv.InactiveLockDays()
	if days <= 0 || user == nil || user.LockedYn || !user.VerifyYn || !user.UseYn {
		return false
	}
	locked, err := s.store.LockIfInactive(user.ID, days, s.SuperAdminID())
	if err != nil {
		log.WithError(err).Warnf("[Auth] 미사용 잠금 확인 실패 (id=%d)", user.ID)
		return false
	}
	if locked {
		s.recordAuto(audit.ActionLoginLocked, user.ID, user.Email, fmt.Sprintf("미사용 %d일 초과 — 자동 잠금", days))
	}
	return locked
}

// RunAccountMaintenance 는 미사용 계정 잠금과 승인 대기 자동 만료를 한 번 실행합니다(정기 점검, 기동 시 · 매시).
// 여러 인스턴스가 동시에 돌아도 UPDATE 조건으로 한 번만 바뀌고, 바뀐 계정만 감사 로그를 남깁니다.
func (s *Service) RunAccountMaintenance() {
	if days := runtimeenv.InactiveLockDays(); days > 0 {
		refs, err := s.store.InactiveAccounts(days, s.SuperAdminID())
		if err != nil {
			log.WithError(err).Warn("[Auth] 미사용 계정 조회 실패")
		}
		for _, r := range refs {
			locked, err := s.store.LockIfInactive(r.ID, days, s.SuperAdminID())
			if err != nil {
				log.WithError(err).Warnf("[Auth] 미사용 계정 잠금 실패 (id=%d)", r.ID)
				continue
			}
			if locked {
				log.Infof("[Auth] 미사용 %d일 초과로 계정 잠금: id=%d", days, r.ID)
				s.recordAuto(audit.ActionLoginLocked, r.ID, r.Email, fmt.Sprintf("미사용 %d일 초과 — 자동 잠금", days))
			}
		}
	}
	if days := runtimeenv.PendingExpireDays(); days > 0 {
		refs, err := s.store.ExpiredPendingAccounts(days)
		if err != nil {
			log.WithError(err).Warn("[Auth] 승인 대기 만료 대상 조회 실패")
		}
		for _, r := range refs {
			expired, err := s.store.ExpirePending(r.ID, days)
			if err != nil {
				log.WithError(err).Warnf("[Auth] 승인 대기 만료 실패 (id=%d)", r.ID)
				continue
			}
			if expired {
				log.Infof("[Auth] 승인 대기 %d일 경과로 가입 신청 비활성화: id=%d", days, r.ID)
				s.recordAuto(audit.ActionUserDeactivate, r.ID, r.Email, fmt.Sprintf("승인 대기 %d일 경과 — 자동 비활성화", days))
			}
		}
	}
}

// recordAuto 는 시스템이 한 조치를 감사 로그에 남깁니다(행위자 없음, 대상 = 계정).
func (s *Service) recordAuto(action string, userID uint64, email, detail string) {
	if s.audit == nil {
		return
	}
	s.audit.Record(audit.Event{
		Action: action, TargetType: "USER", TargetID: fmt.Sprintf("%d", userID),
		Detail: detail + " (" + email + ")", ActorEmail: "system",
	})
}
