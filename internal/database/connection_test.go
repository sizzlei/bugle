package database

import (
	"database/sql"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
)

// 드라이버가 실제로 읽는 값인지 확인하려고 DSN 을 드라이버 파서로 다시 읽습니다.
func TestBuildDSN_DriverReadsTimeouts(t *testing.T) {
	dsn := buildDSN(DBI{User: "harbinger", Password: "pw", Endpoint: "db.example.internal", Port: 3306, Database: "harbinger"})

	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("ParseDSN 실패: %v", err)
	}

	if cfg.Timeout != 5*time.Second {
		t.Errorf("Timeout = %v, want 5s", cfg.Timeout)
	}
	if cfg.ReadTimeout != 30*time.Second {
		t.Errorf("ReadTimeout = %v, want 30s", cfg.ReadTimeout)
	}
	if cfg.WriteTimeout != 30*time.Second {
		t.Errorf("WriteTimeout = %v, want 30s", cfg.WriteTimeout)
	}
	if got := cfg.Params["time_zone"]; got != "'+09:00'" {
		t.Errorf("time_zone = %q, want '+09:00' (기본 Asia/Seoul)", got)
	}
	if !cfg.ParseTime {
		t.Error("ParseTime = false, want true")
	}
	if cfg.User != "harbinger" || cfg.Passwd != "pw" || cfg.Addr != "db.example.internal:3306" || cfg.DBName != "harbinger" {
		t.Errorf("접속 정보가 다름: user=%q addr=%q db=%q", cfg.User, cfg.Addr, cfg.DBName)
	}
}

func TestConfigurePool_SetsMaxOpenConns(t *testing.T) {
	// sql.Open 은 연결을 맺지 않으므로 DB 없이 설정만 확인합니다.
	db, err := sql.Open("mysql", buildDSN(DBI{User: "u", Password: "p", Endpoint: "127.0.0.1", Port: 3306, Database: "d"}))
	if err != nil {
		t.Fatalf("sql.Open 실패: %v", err)
	}
	defer db.Close()

	configurePool(db)

	if got := db.Stats().MaxOpenConnections; got != maxOpenConns {
		t.Errorf("MaxOpenConnections = %d, want %d", got, maxOpenConns)
	}
}

func TestBuildDSN_TLS(t *testing.T) {
	cfg, err := mysql.ParseDSN(buildDSN(DBI{User: "u", Password: "p", Endpoint: "h", Port: 3306, Database: "d", TLS: "skip-verify"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TLSConfig != "skip-verify" {
		t.Fatalf("TLSConfig = %q", cfg.TLSConfig)
	}
	cfg, _ = mysql.ParseDSN(buildDSN(DBI{User: "u", Password: "p", Endpoint: "h", Port: 3306, Database: "d"}))
	if cfg.TLSConfig != "" {
		t.Fatalf("TLS 미사용인데 TLSConfig = %q", cfg.TLSConfig)
	}
}
