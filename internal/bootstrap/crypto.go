package bootstrap

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/jmoiron/sqlx"
	log "github.com/sirupsen/logrus"

	"harbinger/internal/secret"
)

// EncryptionKeyName 은 system_settings 에서 마스터 키를 담는 config_key 입니다.
const EncryptionKeyName = "encryption_key"

const encryptionKeyDesc = "데이터 암호화 마스터 키 (config 패스프레이즈로 보호, lpp:v1)"

// ReadEncryptionKey 는 system_settings 의 마스터 키(감싼 값)를 읽습니다. 없으면 "".
func ReadEncryptionKey(db sqlx.Queryer) (string, error) {
	var stored string
	err := sqlx.Get(db, &stored,
		"SELECT COALESCE(config_value, '') FROM system_settings WHERE config_key = ?", EncryptionKeyName)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return stored, err
}

// InitCrypto 는 마스터 키를 보장하고 secret 패키지에 등록합니다.
//
// encryption_key 가 없으면 새로 만들어 패스프레이즈로 감싸 저장하고,
// 있으면 패스프레이즈로 풀어 씁니다. 패스프레이즈가 다르면 실패합니다
// (다른 패스프레이즈로 새 키를 만들면 기존 암호문을 영영 풀 수 없게 되므로).
// 설치 위저드(마지막 단계 OTP 등록 전)와 정상 기동이 같이 씁니다.
func InitCrypto(db *sqlx.DB, passphrase string) error {
	if passphrase == "" {
		return errors.New("패스프레이즈가 비어 있습니다")
	}
	stored, err := ReadEncryptionKey(db)
	if err != nil {
		return fmt.Errorf("encryption_key 조회 실패: %w", err)
	}

	if stored == "" {
		log.Warn("[Crypto] encryption_key 가 없습니다. 새 마스터 키를 생성합니다.")
		key, err := secret.GenerateKey()
		if err != nil {
			return err
		}
		wrapped, err := secret.WrapKey(key, passphrase)
		if err != nil {
			return fmt.Errorf("마스터 키 보호 실패: %w", err)
		}
		// 동시에 두 인스턴스가 처음 기동해도 먼저 들어간 키 하나만 남도록 INSERT IGNORE 후 다시 읽습니다.
		if _, err := db.Exec(
			`INSERT IGNORE INTO system_settings (config_key, config_value, config_desc) VALUES (?, ?, ?)`,
			EncryptionKeyName, wrapped, encryptionKeyDesc); err != nil {
			return fmt.Errorf("마스터 키 저장 실패: %w", err)
		}
		if stored, err = ReadEncryptionKey(db); err != nil {
			return fmt.Errorf("encryption_key 재조회 실패: %w", err)
		}
	}

	key, err := secret.UnwrapKey(stored, passphrase)
	if err != nil {
		return fmt.Errorf("마스터 키 복호화 실패: %w", err)
	}
	if err := secret.Init(key); err != nil {
		return err
	}
	log.Info("[Crypto] 마스터 키 초기화 완료 (provider: local, 패스프레이즈 보호)")
	return nil
}

// sensitiveColumn 은 암호화 대상 컬럼입니다.
type sensitiveColumn struct {
	table  string
	column string
}

// sensitiveColumns 는 마스터 키로 암호화해 저장하는 컬럼 목록입니다.
// 테이블 · 컬럼 이름은 코드 상수라 SQL 에 그대로 넣어도 안전합니다.
var sensitiveColumns = []sensitiveColumn{
	{table: "slackbot_config", column: "bot_token"},
	{table: "users", column: "otp_code"},
}

// EncryptLegacyColumns 는 평문으로 남아 있는 민감 값(이관 전 데이터 · dev 샘플 SQL)을
// 찾아 암호화해 다시 저장합니다. 멱등 — 이미 암호문이면 건너뜁니다.
// updated_at 은 사용자 변경 시각이므로 그대로 둡니다.
func EncryptLegacyColumns(db *sqlx.DB) (int, error) {
	total := 0
	for _, target := range sensitiveColumns {
		type row struct {
			ID    uint64 `db:"id"`
			Value string `db:"value"`
		}
		var rows []row
		query := fmt.Sprintf(
			"SELECT id, %[2]s AS value FROM %[1]s WHERE %[2]s IS NOT NULL AND %[2]s <> '' AND %[2]s NOT LIKE 'enc:v1:%%'",
			target.table, target.column)
		if err := db.Select(&rows, query); err != nil {
			return total, fmt.Errorf("%s.%s 조회 실패: %w", target.table, target.column, err)
		}
		update := fmt.Sprintf("UPDATE %[1]s SET %[2]s = ?, updated_at = updated_at WHERE id = ? AND %[2]s = ?",
			target.table, target.column)
		for _, r := range rows {
			sealed, err := secret.Seal(r.Value)
			if err != nil {
				return total, err
			}
			if _, err := db.Exec(update, sealed, r.ID, r.Value); err != nil {
				return total, fmt.Errorf("%s.%s(id=%d) 암호화 저장 실패: %w", target.table, target.column, r.ID, err)
			}
			total++
		}
	}
	return total, nil
}
