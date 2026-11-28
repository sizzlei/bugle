// Package migrations 는 Harbinger 메타DB 스키마 DDL 을 바이너리에 포함합니다.
//
// Setup 위저드가 빈 메타DB 에 스키마를 만들 때 InitSQL 을 실행합니다.
// 같은 파일을 DBA 가 수동으로 반영해도 됩니다(CREATE TABLE IF NOT EXISTS).
package migrations

import _ "embed"

// InitSQL 은 신규 메타DB 1회 설치용 통합 스키마(0001_init.sql)입니다.
//
//go:embed 0001_init.sql
var InitSQL string

// SentinelTable 은 Harbinger 스키마가 적용됐는지 판별하는 기준 테이블입니다.
// notice_schedules 는 Harbinger 고유 이름이라 다른 서비스 DB 와 헷갈릴 일이 적습니다.
const SentinelTable = "notice_schedules"
