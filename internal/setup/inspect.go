package setup

import (
	"context"
	"fmt"
	"strings"

	"github.com/jmoiron/sqlx"

	"harbinger/migrations"
)

// DatabaseState 는 Setup 시 대상 메타DB 가 어떤 상태인지를 나타냅니다.
//
// finalize 는 empty 면 내장 스키마(migrations/0001_init.sql)를 설치 계정으로 생성하고,
// populated 면 그대로 사용하며(system_settings 만 없으면 만들어 줌),
// foreign 은 다른 시스템의 DB 를 가리킨 것으로 보고 거부합니다.
type DatabaseState string

const (
	// DatabaseStateEmpty 는 대상 DB 에 어떤 테이블도 없는 상태입니다. finalize 가 스키마를 생성합니다.
	DatabaseStateEmpty DatabaseState = "empty"

	// DatabaseStatePopulated 는 Harbinger 스키마(notice_schedules)가 이미 있는 상태입니다.
	DatabaseStatePopulated DatabaseState = "populated"

	// DatabaseStateForeign 은 Harbinger 기준 테이블 없이 다른 테이블만 있는 상태입니다. 거부합니다.
	DatabaseStateForeign DatabaseState = "foreign"

	// DatabaseStateMissing 은 Database 자체가 없는 상태입니다(연결 테스트에서만 사용).
	// 설치 계정이 있으면 finalize 가 DB 를 만들고 스키마를 생성합니다.
	DatabaseStateMissing DatabaseState = "missing"
)

// DatabaseInspection 은 InspectDatabase 결과입니다.
type DatabaseInspection struct {
	State DatabaseState
	// HasSettings 는 system_settings 테이블 존재 여부입니다.
	// 설치 표준 이전에 만든 Harbinger DB(populated)에는 없을 수 있어, finalize 가 만들어 줍니다.
	HasSettings bool
}

// settingsTable 은 마스터 키를 보관하는 테이블입니다.
const settingsTable = "system_settings"

// InspectDatabase 는 주어진 sqlx.DB 의 현재 상태를 분류합니다.
//
//  1. 모든 테이블 목록을 SHOW TABLES 로 조회
//  2. notice_schedules(migrations.SentinelTable) 가 있으면 → populated
//  3. 한 개도 없으면 → empty
//  4. 그 외(다른 테이블만 존재) → foreign
func InspectDatabase(ctx context.Context, database *sqlx.DB) (DatabaseInspection, error) {
	rows, err := database.QueryxContext(ctx, "SHOW TABLES")
	if err != nil {
		return DatabaseInspection{}, fmt.Errorf("setup: show tables: %w", err)
	}
	defer rows.Close()

	var result DatabaseInspection
	hasSentinel := false
	tableCount := 0
	for rows.Next() {
		var tableName string
		if err := rows.Scan(&tableName); err != nil {
			return DatabaseInspection{}, fmt.Errorf("setup: scan table name: %w", err)
		}
		tableCount++
		if strings.EqualFold(tableName, migrations.SentinelTable) {
			hasSentinel = true
		}
		if strings.EqualFold(tableName, settingsTable) {
			result.HasSettings = true
		}
	}
	if err := rows.Err(); err != nil {
		return DatabaseInspection{}, err
	}

	switch {
	case hasSentinel:
		result.State = DatabaseStatePopulated
	case tableCount == 0:
		result.State = DatabaseStateEmpty
	default:
		result.State = DatabaseStateForeign
	}
	return result, nil
}
