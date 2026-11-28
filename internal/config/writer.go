package config

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// WriteToFile 은 환경 변수 HARBINGER_CONFIG_PASSPHRASE 를 사용해 Config 를
// 암호화 파일로 저장합니다. 환경변수가 비어있으면 ErrPassphraseMissing 을 반환합니다.
//
// Setup 페이지처럼 운영자가 입력한 패스프레이즈를 직접 사용해야 하는 경우
// WriteToFileWith 를 사용합니다.
func WriteToFile(path string, configuration *Config) error {
	return WriteToFileWith(path, configuration, "")
}

// WriteToFileWith 는 명시적 패스프레이즈로 Config 를 암호화하여 파일로 저장합니다.
//
// explicitPassphrase 가 빈 문자열이면 환경 변수 HARBINGER_CONFIG_PASSPHRASE 로 폴백합니다.
//
// 안전성을 위해 atomic 쓰기를 수행합니다 — 같은 디렉터리에 임시 파일을
// 생성하고 내용을 쓴 뒤 rename 으로 원자적으로 교체합니다. 부분 쓰기로
// 손상된 파일이 디스크에 남는 상황을 방지합니다.
//
// 호출 전제:
//   - configuration.InstanceID 와 SchemaVersion 이 채워져 있어야 합니다.
//   - 디렉터리는 이미 존재하거나, 본 함수가 0700 으로 생성합니다.
func WriteToFileWith(path string, configuration *Config, explicitPassphrase string) error {
	if configuration.SchemaVersion == 0 {
		configuration.SchemaVersion = CurrentSchemaVersion
	}
	if configuration.InstanceID == "" {
		return ErrInvalidSchema
	}
	if configuration.CreatedAtUnix == 0 {
		configuration.CreatedAtUnix = time.Now().Unix()
	}

	passphrase := explicitPassphrase
	if passphrase == "" {
		passphrase = os.Getenv(PassphraseEnv)
	}
	if passphrase == "" {
		return ErrPassphraseMissing
	}

	plaintext, err := json.Marshal(configuration)
	if err != nil {
		return fmt.Errorf("config: marshal: %w", err)
	}

	envelope, err := encryptPayload(plaintext, passphrase, configuration.InstanceID, configuration.SchemaVersion)
	if err != nil {
		return err
	}

	// 디렉터리 보장 — owner 만 접근 가능하게.
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("config: mkdir: %w", err)
	}

	body, err := json.MarshalIndent(envelope, "", "  ")
	if err != nil {
		return fmt.Errorf("config: marshal envelope: %w", err)
	}

	tmpPath := path + ".tmp"
	// 0600 으로 생성하여 작성 즉시 권한 안전성 확보.
	temporaryFile, err := os.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("config: open tmp: %w", err)
	}
	if _, err := temporaryFile.Write(body); err != nil {
		_ = temporaryFile.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("config: write tmp: %w", err)
	}
	if err := temporaryFile.Sync(); err != nil {
		_ = temporaryFile.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("config: sync tmp: %w", err)
	}
	if err := temporaryFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("config: close tmp: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("config: rename: %w", err)
	}
	return nil
}

// encryptPayload 는 평문 JSON 을 envelope 형태로 암호화합니다.
func encryptPayload(plaintext []byte, passphrase, instanceID string, schemaVersion int) (fileEnvelope, error) {
	key, err := DeriveFileKey(passphrase, instanceID)
	if err != nil {
		return fileEnvelope{}, fmt.Errorf("config: scrypt: %w", err)
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return fileEnvelope{}, fmt.Errorf("config: aes: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return fileEnvelope{}, fmt.Errorf("config: gcm: %w", err)
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return fileEnvelope{}, fmt.Errorf("config: rand: %w", err)
	}

	additionalData := []byte(instanceID)
	ciphertext := gcm.Seal(nil, nonce, plaintext, additionalData)

	return fileEnvelope{
		Magic:         FileMagic,
		SchemaVersion: schemaVersion,
		InstanceID:    instanceID,
		NonceB64:      base64.StdEncoding.EncodeToString(nonce),
		CiphertextB64: base64.StdEncoding.EncodeToString(ciphertext),
	}, nil
}
