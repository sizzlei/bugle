package config

import (
	"os"
	"sync"
)

// 정상 기동 중 패스프레이즈를 메모리에만 보관합니다.
// 설정 화면에서 메타DB TLS 처럼 설정 파일 값을 바꿀 때 다시 암호화하는 데 씁니다.
// 설치 위저드에서 받은 경우(재시작 없이 정상 모드)는 환경 변수 없이 이 값만 있습니다.
var (
	passMu     sync.RWMutex
	passphrase string
)

// SetPassphrase 는 기동에 쓴 패스프레이즈를 보관합니다.
func SetPassphrase(p string) {
	passMu.Lock()
	passphrase = p
	passMu.Unlock()
}

// Passphrase 는 보관한 패스프레이즈, 없으면 환경 변수 값을 돌려줍니다.
func Passphrase() string {
	passMu.RLock()
	p := passphrase
	passMu.RUnlock()
	if p == "" {
		p = os.Getenv(PassphraseEnv)
	}
	return p
}
