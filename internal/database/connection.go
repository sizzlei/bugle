// Package database 는 Harbinger 메타DB(MySQL) 연결 풀을 만듭니다.
// (원본의 internal/aws 패키지 — AWS 의존이 없어 이름을 바꿨습니다)
package database

import (
	"database/sql"
	"fmt"
	"net/url"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/jmoiron/sqlx"

	"harbinger/internal/runtimeenv"
)

// 연결 풀 · 타임아웃 설정입니다. 세션 저장소(fiber_sessions)도 같은 풀을 씁니다.
//
// readTimeout · writeTimeout 이 없으면 드라이버는 패킷 읽기 · 쓰기에 데드라인을 두지 않습니다.
// 페일오버 · 네트워크 단절로 연결이 반쯤 끊기면 쿼리 응답을 OS TCP 재전송 한도(Linux 기본 십수 분)까지 기다리고,
// 그동안 요청이 멈춥니다. 아래 값으로 멈춤을 ioTimeout 안의 에러로 바꿉니다.
const (
	dialTimeout     = 5 * time.Second  // TCP 연결 맺기
	ioTimeout       = 30 * time.Second // 패킷 하나 읽기 · 쓰기 대기 (반쯤 끊긴 연결에서 멈춤 방지)
	maxOpenConns    = 20               // 상한에 닿으면 에러 없이 빈 연결을 기다림
	maxIdleConns    = 10
	connMaxLifetime = 5 * time.Minute // 페일오버 뒤 옛 연결 교체
	connMaxIdleTime = 1 * time.Minute // 오래 쉰 연결 정리 (서버 wait_timeout 보다 짧게)
)

type DBI struct {
	User     string
	Password string
	Endpoint string
	Port     int
	Database string
	// TLS 는 go-sql-driver/mysql tls 파라미터("", "preferred", "skip-verify", "true")입니다.
	TLS string
}

// buildDSN 은 접속 정보로 DSN 을 만듭니다. parseTime · charset 에 타임아웃 3종을 더합니다.
//
// time_zone 은 세션 변수로 서비스 시간대 설정 server_timezone(기본 Asia/Seoul)의 현재 오프셋을 넣습니다.
// 발송 대상 조회 · 대시보드가 DB NOW() / CURDATE() 를 기준으로 삼으므로, DB 서버 시간대(RDS 기본 UTC 등)와
// 무관하게 서비스 기준 시간대로 맞춥니다. (원본은 DB 파라미터 그룹의 KST 설정에 의존했습니다)
func buildDSN(i DBI) string {
	timeZone := url.QueryEscape("'" + runtimeenv.MySQLOffset(time.Now()) + "'")
	dsn := fmt.Sprintf("%s:%s@tcp(%s:%d)/%s?parseTime=true&charset=utf8mb4&timeout=%s&readTimeout=%s&writeTimeout=%s&time_zone=%s",
		i.User, i.Password, i.Endpoint, i.Port, i.Database, dialTimeout, ioTimeout, ioTimeout, timeZone)
	if i.TLS != "" {
		dsn += "&tls=" + url.QueryEscape(i.TLS)
	}
	return dsn
}

// configurePool 은 연결 수 상한 · 수명을 설정합니다.
func configurePool(db *sql.DB) {
	db.SetMaxOpenConns(maxOpenConns)
	db.SetMaxIdleConns(maxIdleConns)
	db.SetConnMaxLifetime(connMaxLifetime)
	db.SetConnMaxIdleTime(connMaxIdleTime)
}

func CreateConnection(i DBI) (*sqlx.DB, error) {
	db, err := sqlx.Connect("mysql", buildDSN(i))
	if err != nil {
		return nil, err
	}
	configurePool(db.DB)

	return db, nil
}
