// Package sessionstore 는 Fiber 세션 저장소(fiber.Storage)를 메타DB fiber_sessions 테이블로 구현합니다.
//
// 원본은 github.com/gofiber/storage/mysql 을 썼는데, 그 패키지는 기동 시 CREATE TABLE IF NOT EXISTS 를
// 실행해 DML 권한만 있는 서비스 계정(공통 설치 표준)으로는 1142(CREATE command denied)로 죽습니다.
// 테이블은 Setup 이 migrations/0001_init.sql 로 만들므로 여기서는 DDL 없이 읽고 쓰기만 합니다.
// 저장 형식(k · v · e = 만료 epoch 초, 0 은 만료 없음)은 gofiber/storage/mysql 과 같아 기존 세션 행과 호환됩니다.
// Fiber v3 세션은 키를 "session:<ID>"(최대 51자, k varchar(64) 안)로 저장하므로 v2 시절 세션 행은 읽히지 않습니다 — 전환 후 한 번 다시 로그인합니다.
package sessionstore

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"
)

// DefaultGCInterval 은 만료 세션 정리 주기입니다.
const DefaultGCInterval = time.Minute

// Storage 는 fiber.Storage 구현입니다.
type Storage struct {
	db       *sql.DB
	done     chan struct{}
	stopOnce sync.Once
}

// New 는 저장소를 만들고 만료 세션 정리(GC) 고루틴을 시작합니다.
// db 는 호출자가 소유합니다 — Close 는 GC 만 멈추고 db 를 닫지 않습니다.
func New(db *sql.DB, gcInterval time.Duration) *Storage {
	if gcInterval <= 0 {
		gcInterval = DefaultGCInterval
	}
	s := &Storage{db: db, done: make(chan struct{})}
	go s.gcLoop(gcInterval)
	return s
}

// Get 은 키의 값을 돌려줍니다. 없거나 만료됐으면 (nil, nil).
func (s *Storage) Get(key string) ([]byte, error) {
	return s.GetWithContext(context.Background(), key)
}

// GetWithContext 는 Get 의 context 버전입니다(Fiber v3 Storage 인터페이스).
func (s *Storage) GetWithContext(ctx context.Context, key string) ([]byte, error) {
	if key == "" {
		return nil, nil
	}
	var (
		value  []byte
		expiry int64
	)
	err := s.db.QueryRowContext(ctx, "SELECT v, e FROM fiber_sessions WHERE k = ?", key).Scan(&value, &expiry)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if expiry != 0 && expiry <= time.Now().Unix() {
		return nil, nil
	}
	return value, nil
}

// Set 은 값을 저장합니다. exp 가 0 이면 만료 없음.
func (s *Storage) Set(key string, value []byte, exp time.Duration) error {
	return s.SetWithContext(context.Background(), key, value, exp)
}

// SetWithContext 는 Set 의 context 버전입니다.
func (s *Storage) SetWithContext(ctx context.Context, key string, value []byte, exp time.Duration) error {
	if key == "" || len(value) == 0 {
		return nil
	}
	var expiry int64
	if exp != 0 {
		expiry = time.Now().Add(exp).Unix()
	}
	_, err := s.db.ExecContext(ctx,
		"INSERT INTO fiber_sessions (k, v, e) VALUES (?, ?, ?) ON DUPLICATE KEY UPDATE v = VALUES(v), e = VALUES(e)",
		key, value, expiry)
	return err
}

// Delete 는 키를 지웁니다.
func (s *Storage) Delete(key string) error {
	return s.DeleteWithContext(context.Background(), key)
}

// DeleteWithContext 는 Delete 의 context 버전입니다.
func (s *Storage) DeleteWithContext(ctx context.Context, key string) error {
	if key == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx, "DELETE FROM fiber_sessions WHERE k = ?", key)
	return err
}

// Reset 은 모든 세션을 지웁니다(TRUNCATE 는 DDL 권한이 필요해 DELETE 사용).
func (s *Storage) Reset() error {
	return s.ResetWithContext(context.Background())
}

// ResetWithContext 는 Reset 의 context 버전입니다.
func (s *Storage) ResetWithContext(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM fiber_sessions")
	return err
}

// Close 는 GC 고루틴을 멈춥니다(db 는 닫지 않음).
func (s *Storage) Close() error {
	s.stopOnce.Do(func() { close(s.done) })
	return nil
}

func (s *Storage) gcLoop(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-s.done:
			return
		case now := <-ticker.C:
			if _, err := s.db.Exec("DELETE FROM fiber_sessions WHERE e <= ? AND e != 0", now.Unix()); err != nil {
				log.Warnf("[Session] 만료 세션 정리 실패: %v", err)
			}
		}
	}
}
