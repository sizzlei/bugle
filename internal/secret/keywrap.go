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

	"golang.org/x/crypto/scrypt"
)

// 패스프레이즈 보호 마스터 키 저장 형식(공통 설치 표준, Harpoon 과 동일).
//
//	lpp:v1:<salt base64>:<nonce+ciphertext base64>
//
// 감싸는 키는 scrypt(패스프레이즈, salt) 로 유도합니다. salt 를 값 안에 두므로
// 메타DB + 패스프레이즈만 있으면 config 파일을 잃어도(Setup 재실행) 키를 되살릴 수 있고,
// 메타DB 덤프만으로는 키를 풀 수 없습니다.
const passphraseKeyPrefix = "lpp:v1:"

// scrypt 파라미터 — config 파일 키 유도(config.DeriveFileKey)와 같은 강도.
const (
	wrapScryptN = 1 << 15
	wrapScryptR = 8
	wrapScryptP = 1
	wrapSaltLen = 16
)

// ErrMasterKeyPassphrase 는 패스프레이즈로 마스터 키를 풀지 못했을 때 반환합니다.
var ErrMasterKeyPassphrase = errors.New("패스프레이즈로 마스터 키를 풀 수 없습니다 — 처음 설치할 때 쓴 패스프레이즈인지 확인하세요")

// IsPassphraseProtectedKey 는 저장된 키 값이 패스프레이즈로 보호된 형식인지 반환합니다.
func IsPassphraseProtectedKey(stored string) bool {
	return strings.HasPrefix(stored, passphraseKeyPrefix)
}

// WrapKey 는 rawKey 를 패스프레이즈 유도 키로 AES-256-GCM 암호화해 저장 형식으로 돌려줍니다.
func WrapKey(rawKey []byte, passphrase string) (string, error) {
	if passphrase == "" {
		return "", errors.New("마스터 키 보호용 패스프레이즈가 비어 있습니다")
	}
	salt := make([]byte, wrapSaltLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return "", fmt.Errorf("salt 생성 실패: %w", err)
	}
	gcm, err := passphraseGCM(passphrase, salt)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("nonce 생성 실패: %w", err)
	}
	sealed := gcm.Seal(nonce, nonce, rawKey, []byte(passphraseKeyPrefix))
	return passphraseKeyPrefix +
		base64.StdEncoding.EncodeToString(salt) + ":" +
		base64.StdEncoding.EncodeToString(sealed), nil
}

// UnwrapKey 는 WrapKey 결과를 풉니다.
func UnwrapKey(stored, passphrase string) ([]byte, error) {
	if !IsPassphraseProtectedKey(stored) {
		return nil, errors.New("패스프레이즈 보호 형식이 아닙니다")
	}
	if passphrase == "" {
		return nil, errors.New("마스터 키를 풀 패스프레이즈가 비어 있습니다")
	}
	parts := strings.SplitN(strings.TrimPrefix(stored, passphraseKeyPrefix), ":", 2)
	if len(parts) != 2 {
		return nil, errors.New("패스프레이즈 보호 키 형식이 올바르지 않습니다")
	}
	salt, err := base64.StdEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, fmt.Errorf("salt 디코딩 실패: %w", err)
	}
	sealed, err := base64.StdEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, fmt.Errorf("암호문 디코딩 실패: %w", err)
	}
	gcm, err := passphraseGCM(passphrase, salt)
	if err != nil {
		return nil, err
	}
	if len(sealed) < gcm.NonceSize() {
		return nil, errors.New("암호문이 너무 짧습니다")
	}
	nonce, ciphertext := sealed[:gcm.NonceSize()], sealed[gcm.NonceSize():]
	raw, err := gcm.Open(nil, nonce, ciphertext, []byte(passphraseKeyPrefix))
	if err != nil {
		return nil, ErrMasterKeyPassphrase
	}
	return raw, nil
}

func passphraseGCM(passphrase string, salt []byte) (cipher.AEAD, error) {
	key, err := scrypt.Key([]byte(passphrase), salt, wrapScryptN, wrapScryptR, wrapScryptP, 32)
	if err != nil {
		return nil, fmt.Errorf("scrypt 실패: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("AES 블록 생성 실패: %w", err)
	}
	return cipher.NewGCM(block)
}

// VerifyMasterKeyPassphrase 는 저장된 마스터 키가 있을 때 주어진 패스프레이즈로 풀리는지 확인합니다.
// 키가 없으면(신규 설치) nil. Setup 이 기존 데이터가 있는 DB 에 다른 패스프레이즈로 설치하는 것을 막을 때 씁니다.
func VerifyMasterKeyPassphrase(stored, passphrase string) error {
	if stored == "" {
		return nil
	}
	_, err := UnwrapKey(stored, passphrase)
	return err
}
