// Package secret 은 Harbinger 의 데이터 암호화(AES-256-GCM)와 마스터 키 보호를 담당합니다.
//
// 마스터 키로 보호되는 값: slackbot_config.bot_token, users.otp_code.
//
// 마스터 키(32바이트)는 메타DB system_settings.encryption_key 에 config 패스프레이즈
// (HARBINGER_CONFIG_PASSPHRASE)로 감싸(lpp:v1) 저장합니다 — keywrap.go.
// 부팅 시 internal/bootstrap.InitCrypto 가 키를 풀어 Init 으로 등록합니다.
//
// 암호문 저장 형식: "enc:v1:" + base64(nonce + ciphertext).
// 접두어가 없는 값은 이관 전 평문으로 보고 Open 이 그대로 돌려줍니다(평문 호환).
// 부팅 시 EncryptLegacyColumns 가 평문을 찾아 암호화해 다시 저장합니다.
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
)

// cipherPrefix 는 Harbinger 가 암호화한 값의 접두어입니다.
const cipherPrefix = "enc:v1:"

// KeySize 는 마스터 키 길이(AES-256)입니다.
const KeySize = 32

// ErrNotInitialized 는 마스터 키가 등록되기 전에 암복호화를 시도했을 때 반환합니다.
var ErrNotInitialized = errors.New("암호화 키가 초기화되지 않았습니다")

var (
	mu        sync.RWMutex
	masterKey []byte
)

// Init 은 마스터 키를 등록합니다(부팅 시 1회).
func Init(key []byte) error {
	if len(key) != KeySize {
		return fmt.Errorf("마스터 키 길이가 %d 바이트가 아닙니다(%d)", KeySize, len(key))
	}
	mu.Lock()
	defer mu.Unlock()
	masterKey = append([]byte(nil), key...)
	return nil
}

// GenerateKey 는 32바이트 랜덤 마스터 키를 만듭니다.
func GenerateKey() ([]byte, error) {
	key := make([]byte, KeySize)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, fmt.Errorf("마스터 키 생성 실패: %w", err)
	}
	return key, nil
}

// IsEncrypted 는 값이 Harbinger 암호문 형식인지 반환합니다.
func IsEncrypted(value string) bool {
	return strings.HasPrefix(value, cipherPrefix)
}

// Seal 은 평문을 암호화합니다. 이미 암호문이면 그대로 돌려줍니다(이중 암호화 방지).
func Seal(plaintext string) (string, error) {
	if IsEncrypted(plaintext) {
		return plaintext, nil
	}
	gcm, err := currentGCM()
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("nonce 생성 실패: %w", err)
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return cipherPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}

// Open 은 암호문을 복호화합니다. 접두어가 없는 값(이관 전 평문)은 그대로 돌려줍니다.
func Open(stored string) (string, error) {
	if !IsEncrypted(stored) {
		return stored, nil
	}
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(stored, cipherPrefix))
	if err != nil {
		return "", fmt.Errorf("암호문 디코딩 실패: %w", err)
	}
	gcm, err := currentGCM()
	if err != nil {
		return "", err
	}
	if len(data) < gcm.NonceSize() {
		return "", errors.New("암호문이 너무 짧습니다")
	}
	nonce, ciphertext := data[:gcm.NonceSize()], data[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", fmt.Errorf("복호화 실패(마스터 키 불일치 또는 변조): %w", err)
	}
	return string(plain), nil
}

// SealPtr / OpenPtr 는 NULL 허용 컬럼(*string)용 도우미입니다. nil 은 nil 그대로.
func SealPtr(value *string) (*string, error) {
	if value == nil {
		return nil, nil
	}
	sealed, err := Seal(*value)
	if err != nil {
		return nil, err
	}
	return &sealed, nil
}

// OpenPtr 는 SealPtr 의 반대입니다.
func OpenPtr(value *string) (*string, error) {
	if value == nil {
		return nil, nil
	}
	plain, err := Open(*value)
	if err != nil {
		return nil, err
	}
	return &plain, nil
}

func currentGCM() (cipher.AEAD, error) {
	mu.RLock()
	key := masterKey
	mu.RUnlock()
	if len(key) == 0 {
		return nil, ErrNotInitialized
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("AES 블록 생성 실패: %w", err)
	}
	return cipher.NewGCM(block)
}
