package settings

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"
	log "github.com/sirupsen/logrus"

	"bugle/internal/runtimeenv"
)

// Store 는 system_settings 입출력입니다(설정 화면 항목만).
type Store struct {
	db *sqlx.DB
}

// NewStore 는 Store 생성자입니다.
func NewStore(db *sqlx.DB) *Store { return &Store{db: db} }

// LoadAll 은 Defs 에 있는 키의 저장값을 읽습니다(없는 키는 map 에 없음).
func (s *Store) LoadAll() (map[string]string, error) {
	type row struct {
		Key   string  `db:"config_key"`
		Value *string `db:"config_value"`
	}
	keys := make([]string, 0, len(Defs))
	for _, d := range Defs {
		keys = append(keys, d.Key)
	}
	query, args, err := sqlx.In("SELECT config_key, config_value FROM system_settings WHERE config_key IN (?)", keys)
	if err != nil {
		return nil, err
	}
	var rows []row
	if err := s.db.Select(&rows, s.db.Rebind(query), args...); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		if r.Value != nil {
			out[r.Key] = *r.Value
		}
	}
	return out, nil
}

// Upsert 는 값을 저장합니다. userID 가 0 이면 시스템(설치 위저드)입니다.
func Upsert(db sqlx.Execer, key, value string, userID uint64) error {
	def, ok := Find(key)
	if !ok {
		return fmt.Errorf("알 수 없는 설정 항목입니다: %s", key)
	}
	var actor interface{}
	if userID != 0 {
		actor = userID
	}
	_, err := db.Exec(`
		INSERT INTO system_settings (config_key, config_value, config_desc, created_id, updated_by)
		VALUES (?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE config_value = VALUES(config_value), updated_by = VALUES(updated_by)`,
		key, value, def.Label, actor, actor)
	return err
}

// Service 는 설정값 캐시 · 변경 · 적용을 담당합니다.
type Service struct {
	store  *Store
	mu     sync.RWMutex
	values map[string]string
	// boot 는 기동 시점 값입니다 — 재기동 항목의 「적용 중」 값 표시용.
	boot map[string]string
}

// NewService 는 Service 생성자입니다.
func NewService(store *Store) *Service {
	return &Service{store: store, values: map[string]string{}, boot: map[string]string{}}
}

// Load 는 DB 값을 읽어 캐시하고 runtimeenv 에 반영합니다(기동 시 1회).
func (s *Service) Load() error {
	stored, err := s.store.LoadAll()
	if err != nil {
		return fmt.Errorf("설정 조회 실패: %w", err)
	}
	values := make(map[string]string, len(Defs))
	for _, d := range Defs {
		v, ok := stored[d.Key]
		if !ok {
			v = d.Default
		} else if nv, err := Normalize(d.Key, v); err != nil {
			log.Warnf("[Settings] %s 저장값이 올바르지 않아 기본값(%q)을 씁니다: %v", d.Key, d.Default, err)
			v = d.Default
		} else {
			v = nv
		}
		values[d.Key] = v
	}
	s.mu.Lock()
	s.values = values
	s.boot = copyMap(values)
	s.mu.Unlock()
	s.apply()
	return nil
}

// Get 은 현재 값을 돌려줍니다.
func (s *Service) Get(key string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if v, ok := s.values[key]; ok {
		return v
	}
	if d, ok := Find(key); ok {
		return d.Default
	}
	return ""
}

// Bool 은 bool 항목 값입니다.
func (s *Service) Bool(key string) bool {
	b, _ := strconv.ParseBool(s.Get(key))
	return b
}

// Int 는 int 항목 값입니다.
func (s *Service) Int(key string) int {
	n, _ := strconv.Atoi(s.Get(key))
	return n
}

// List 는 쉼표 구분 항목 값입니다.
func (s *Service) List(key string) []string {
	v := s.Get(key)
	if v == "" {
		return nil
	}
	return strings.Split(v, ",")
}

// Item 은 설정 화면 표시용 값입니다.
type Item struct {
	Def
	Value       string
	BootValue   string
	PendingBoot bool // 재기동 항목인데 저장값이 기동 시 값과 다름
}

// Items 는 설정 화면에 그릴 항목 목록입니다.
func (s *Service) Items() []Item {
	s.mu.RLock()
	defer s.mu.RUnlock()
	items := make([]Item, 0, len(Defs))
	for _, d := range Defs {
		it := Item{Def: d, Value: s.values[d.Key], BootValue: s.boot[d.Key]}
		it.PendingBoot = d.Restart && it.Value != it.BootValue
		items = append(items, it)
	}
	return items
}

// Change 는 바뀐 항목 하나입니다(감사 로그용 — 설정 화면 항목에는 비밀값이 없음).
type Change struct {
	Key, Old, New string
	Restart       bool
}

// Update 는 입력값을 검증해 바뀐 항목만 저장하고, 즉시 적용 항목은 바로 반영합니다.
func (s *Service) Update(input map[string]string, userID uint64) ([]Change, error) {
	normalized := make(map[string]string, len(input))
	for key, raw := range input {
		v, err := Normalize(key, raw)
		if err != nil {
			return nil, err
		}
		normalized[key] = v
	}
	var changes []Change
	for _, d := range Defs {
		v, ok := normalized[d.Key]
		if !ok || v == s.Get(d.Key) {
			continue
		}
		if err := Upsert(s.store.db, d.Key, v, userID); err != nil {
			return changes, fmt.Errorf("%s 저장 실패: %w", d.Label, err)
		}
		changes = append(changes, Change{Key: d.Key, Old: s.Get(d.Key), New: v, Restart: d.Restart})
		s.mu.Lock()
		s.values[d.Key] = v
		s.mu.Unlock()
	}
	s.apply()
	return changes, nil
}

// apply 는 즉시 적용 항목을 반영합니다. 타임존은 기동 시 값만 씁니다(재기동 항목).
func (s *Service) apply() {
	s.mu.RLock()
	tz := s.boot[KeyServerTimezone]
	s.mu.RUnlock()
	runtimeenv.Configure(runtimeenv.Values{
		Timezone:         tz,
		SlackVerify:      s.Bool(KeySlackVerify),
		LoginMaxFailures: s.Int(KeyLoginMaxFailures),
		EnrollCodeTTL:    time.Duration(s.Int(KeyEnrollCodeTTL)) * time.Hour,
		SessionIdle:      time.Duration(s.Int(KeySessionIdle)) * time.Minute,
		InactiveLockDays: s.Int(KeyInactiveLockDays),
		PendingExpire:    s.Int(KeyPendingExpire),
	})
	if s.Bool(KeyDebugLog) {
		log.SetLevel(log.DebugLevel)
	} else {
		log.SetLevel(log.InfoLevel)
	}
}

func copyMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
