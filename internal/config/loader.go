package config

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"

	"golang.org/x/crypto/scrypt"
)

// PassphraseEnv 는 파일 암복호화 패스프레이즈를 받는 환경 변수 이름입니다.
const PassphraseEnv = "HARBINGER_CONFIG_PASSPHRASE"

// fileEnvelope 는 디스크에 저장되는 JSON 본문 형태입니다.
//
// 평문(magic / schema_version / instance_id)과 암호 본문(nonce / ciphertext)을
// 한 JSON 안에 함께 둡니다. instance_id 가 평문에 노출되어도 안전하며 (UUID),
// scrypt KDF 의 솔트로 사용되므로 패스프레이즈 없이도 재현 가능해야 하는
// 값이기에 의도적으로 평문에 둡니다.
type fileEnvelope struct {
	Magic         string `json:"magic"`
	SchemaVersion int    `json:"schema_version"`
	InstanceID    string `json:"instance_id"`
	NonceB64      string `json:"nonce_b64"`
	CiphertextB64 string `json:"ciphertext_b64"`
}

// LoadFromFile 은 주어진 경로의 암호화된 설정 파일을 읽어 Config 로 디코딩합니다.
//
// 호출자(internal/bootstrap)는 다음 에러들을 별도로 분기 처리해야 합니다.
//   - ErrFileNotFound        → Setup 모드로 진입
//   - ErrSetupIncomplete     → Setup 모드로 진입
//   - ErrPassphraseMissing   → 운영자 가이드 출력 후 부팅 거부
//   - ErrInvalidPassphrase   → 운영자 가이드 출력 후 부팅 거부 (자동 재셋업 금지)
//   - ErrFilePermission      → chmod 0600 안내 후 부팅 거부
//   - 그 외                  → fatal
func LoadFromFile(path string) (*Config, error) {
	return LoadFromFileWith(path, "")
}

// LoadFromFileWith 는 명시한 패스프레이즈로 설정 파일을 읽습니다.
// passphrase 가 비면 환경 변수 HARBINGER_CONFIG_PASSPHRASE 를 씁니다.
// 설치 위저드가 끝난 직후(재시작 없이 정상 모드로 넘어갈 때)는 폼에서 받은 값을 넘깁니다.
func LoadFromFileWith(path, passphrase string) (*Config, error) {
	stat, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, ErrFileNotFound
		}
		return nil, fmt.Errorf("config: stat: %w", err)
	}
	if err := assertSecurePermission(stat); err != nil {
		return nil, err
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: read: %w", err)
	}

	var envelope fileEnvelope
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, ErrInvalidSchema
	}
	if envelope.Magic != FileMagic || envelope.InstanceID == "" {
		return nil, ErrInvalidSchema
	}
	if envelope.SchemaVersion == 0 {
		return nil, ErrInvalidSchema
	}
	if envelope.SchemaVersion > CurrentSchemaVersion {
		return nil, ErrSchemaTooNew
	}

	if err := assertSecureDir(filepath.Dir(path)); err != nil {
		return nil, err
	}

	if passphrase == "" {
		passphrase = os.Getenv(PassphraseEnv)
	}
	if passphrase == "" {
		return nil, ErrPassphraseMissing
	}

	plaintext, err := decryptPayload(envelope, passphrase)
	if err != nil {
		return nil, err
	}

	var configuration Config
	if err := json.Unmarshal(plaintext, &configuration); err != nil {
		return nil, ErrInvalidSchema
	}

	// 봉투의 메타데이터를 진실 소스로 삼습니다 — JSON 본문은 신뢰할 수 있지만
	// 봉투 평문이 변조됐을 가능성을 봉투 메타와 본문 메타 일치 검사로 잡습니다.
	if configuration.SchemaVersion != envelope.SchemaVersion || configuration.InstanceID != envelope.InstanceID {
		return nil, ErrInvalidPassphrase
	}

	if err := configuration.Validate(); err != nil {
		// SetupIncomplete 는 호출자가 분기에 사용하므로 그대로 전파합니다.
		return &configuration, err
	}
	return &configuration, nil
}

// decryptPayload 는 envelope 의 nonce / ciphertext 와 패스프레이즈로
// JSON 평문을 복원합니다.
func decryptPayload(envelope fileEnvelope, passphrase string) ([]byte, error) {
	key, err := DeriveFileKey(passphrase, envelope.InstanceID)
	if err != nil {
		return nil, fmt.Errorf("config: scrypt: %w", err)
	}
	nonce, err := base64.StdEncoding.DecodeString(envelope.NonceB64)
	if err != nil {
		return nil, ErrInvalidSchema
	}
	ciphertext, err := base64.StdEncoding.DecodeString(envelope.CiphertextB64)
	if err != nil {
		return nil, ErrInvalidSchema
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("config: aes: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("config: gcm: %w", err)
	}
	if len(nonce) != gcm.NonceSize() {
		return nil, ErrInvalidSchema
	}

	additionalData := []byte(envelope.InstanceID)
	plaintext, err := gcm.Open(nil, nonce, ciphertext, additionalData)
	if err != nil {
		return nil, ErrInvalidPassphrase
	}
	return plaintext, nil
}

// DeriveFileKey 는 패스프레이즈와 instance_id 를 입력받아 32바이트의
// AES-256 키를 scrypt 로 유도합니다.
//
// 파라미터(N=2^15, r=8, p=1)는 저성능 서버에서도 1초 이내에 끝나는 균형값입니다.
// 부팅 시 1회만 수행되므로 컨테이너 헬스체크 타임아웃을 침범하지 않도록 보수적으로 둡니다.
func DeriveFileKey(passphrase, instanceID string) ([]byte, error) {
	const (
		scryptN   = 1 << 15
		scryptR   = 8
		scryptP   = 1
		keyLength = 32
	)
	return scrypt.Key([]byte(passphrase), []byte(instanceID), scryptN, scryptR, scryptP, keyLength)
}

// assertSecurePermission 은 설정 파일의 권한 비트를 검사합니다.
//
// Linux/macOS 에서는 0077 마스크에 걸리는 비트가 있으면 거부합니다 — 즉
// owner 외에는 read/write/execute 모두 금지(0600 또는 0400).
// Windows 는 권한 모델이 다르므로 검사를 건너뜁니다.
func assertSecurePermission(stat fs.FileInfo) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	if stat.Mode().Perm()&0o077 != 0 {
		return ErrFilePermission
	}
	return nil
}

// assertSecureDir 는 설정 파일이 있는 데이터 디렉터리 권한을 검사합니다(0700 — owner 외 접근 금지).
// 공통 지침 「비밀값 · 로그」: 설정 파일 0600, 데이터 디렉터리 0700, 넓으면 기동 거부.
func assertSecureDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	stat, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("config: stat dir: %w", err)
	}
	if stat.Mode().Perm()&0o077 != 0 {
		return ErrDirPermission
	}
	return nil
}
