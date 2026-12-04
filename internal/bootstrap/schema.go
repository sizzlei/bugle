package bootstrap

import (
	"fmt"
	"strings"

	"github.com/jmoiron/sqlx"
)

// requiredColumns 는 이 버전 코드가 쓰는 컬럼 중 이전 스키마에 없던 것입니다.
// 서비스 계정은 DDL 을 실행하지 않으므로, 없으면 기동을 멈추고 DBA 반영 파일을 안내합니다.
var requiredColumns = []struct {
	table, column, migration string
}{
	{"system_settings", "config_key", "0001_init.sql"},
	{"users", "login_fail_count", "0001_init.sql"},
	{"users", "locked_yn", "0001_init.sql"},
	{"users", "enroll_code", "0001_init.sql"},
	{"users", "lock_reason", "0001_init.sql"},
	{"users", "inactive_base_dt", "0001_init.sql"},
	{"audit_logs", "action_type", "0001_init.sql"},
}

// CheckSchema 는 메타DB 에 필요한 컬럼 · 테이블이 있는지 확인합니다.
func CheckSchema(db *sqlx.DB) error {
	var missing []string
	files := map[string]bool{}
	for _, rc := range requiredColumns {
		var n int
		err := db.Get(&n, `SELECT COUNT(*) FROM information_schema.COLUMNS
			WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND COLUMN_NAME = ?`, rc.table, rc.column)
		if err != nil {
			return fmt.Errorf("스키마 확인 실패: %w", err)
		}
		if n == 0 {
			missing = append(missing, rc.table+"."+rc.column)
			files[rc.migration] = true
		}
	}
	if len(missing) == 0 {
		return nil
	}
	var list []string
	for f := range files {
		list = append(list, "migrations/"+f)
	}
	return fmt.Errorf("메타DB 스키마가 이 버전과 다릅니다(없음: %s). 서비스 계정은 DDL 을 실행하지 않습니다 — 이 버전의 %s 기준으로 DB 를 다시 설치하거나, DBA 가 없는 컬럼 · 테이블을 같은 정의로 추가한 뒤 다시 기동하세요",
		strings.Join(missing, ", "), strings.Join(list, ", "))
}
