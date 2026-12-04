package bootstrap

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"github.com/jmoiron/sqlx"
	log "github.com/sirupsen/logrus"
)

// SuperAdminKey 는 설치 위저드에서 등록한 초기 관리자(슈퍼관리자)의 users.id 를 담는 system_settings 키입니다.
// 미사용 계정 잠금에서 이 계정만 제외합니다 — 관리자가 모두 잠겨 시스템에 들어갈 수 없게 되는 일을 막습니다.
const SuperAdminKey = "super_admin_user_id"

// SaveSuperAdmin 은 초기 관리자 ID 를 저장합니다(설치 위저드).
func SaveSuperAdmin(db sqlx.Execer, userID uint64) error {
	_, err := db.Exec(`
		INSERT INTO system_settings (config_key, config_value, config_desc, created_id, updated_by)
		VALUES (?, ?, '초기 관리자(슈퍼관리자) users.id — 미사용 계정 잠금 제외', ?, ?)
		ON DUPLICATE KEY UPDATE config_value = VALUES(config_value), updated_by = VALUES(updated_by)`,
		SuperAdminKey, strconv.FormatUint(userID, 10), userID, userID)
	return err
}

// EnsureSuperAdmin 은 초기 관리자 ID 를 읽습니다. 이 키가 없던 이전 버전으로 설치한 DB 면
// 가장 먼저 만든 관리자(승인 · 미삭제 ADMIN 중 가장 작은 id)를 초기 관리자로 정해 저장합니다.
// 관리자가 없으면 0 을 돌려줍니다(제외 대상 없음).
func EnsureSuperAdmin(db *sqlx.DB) (uint64, error) {
	var raw string
	err := db.Get(&raw, `SELECT COALESCE(config_value, '') FROM system_settings WHERE config_key = ?`, SuperAdminKey)
	if err == nil {
		if id, perr := strconv.ParseUint(raw, 10, 64); perr == nil && id > 0 {
			return id, nil
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("초기 관리자 조회 실패: %w", err)
	}

	var id sql.NullInt64
	if err := db.Get(&id, `SELECT MIN(id) FROM users WHERE privileges_type = 'ADMIN' AND verify_yn = TRUE AND delete_yn = FALSE`); err != nil {
		return 0, fmt.Errorf("초기 관리자 후보 조회 실패: %w", err)
	}
	if !id.Valid || id.Int64 <= 0 {
		return 0, nil
	}
	uid := uint64(id.Int64) // #nosec G115 -- 바로 위에서 0 이하를 걸렀습니다.
	if err := SaveSuperAdmin(db, uid); err != nil {
		return 0, fmt.Errorf("초기 관리자 저장 실패: %w", err)
	}
	log.Warnf("초기 관리자 기록이 없어 가장 먼저 만든 관리자(id=%d)를 초기 관리자로 정했습니다(미사용 잠금 제외).", uid)
	return uid, nil
}
