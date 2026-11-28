// Package setup 는 첫 부팅 시 운영자가 메타DB 접속 정보 / 조직 정보 / 보안
// 설정을 입력해 암호화된 로컬 설정 파일(internal/config 가 다루는 형식)을
// 생성하기 위한 Setup 페이지를 제공합니다.
//
// 보안 다층 방어:
//
//  1. Setup 모드에서는 정상 라우트(인증/세션/도메인 핸들러)를 등록하지 않습니다.
//     `/setup`, `/setup/api/*`, 정적 자산, `/health` 만 노출.
//  2. 부팅 시 1회용 Setup 토큰(32B 랜덤)이 stderr 에 출력되며, 모든
//     Setup 라우트는 이 토큰의 일치를 요구합니다.
//  3. 운영자가 Listen 주소를 명시적으로 변경하지 않는 한, 컨테이너의
//     루프백(127.0.0.1) 으로만 바인딩하길 권장합니다.
//  4. finalize 성공 직후 토큰을 메모리에서 zeroize 합니다.
package setup

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"os"
)

// TokenLength 는 1회용 Setup 토큰의 바이트 길이입니다.
const TokenLength = 32

// GenerateToken 은 부팅 시 1회 호출되어 32B 랜덤 토큰을 반환하고,
// 운영자가 즉시 복사할 수 있도록 stderr 로 출력합니다.
func GenerateToken() (string, error) {
	buffer := make([]byte, TokenLength)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("setup: rand: %w", err)
	}
	tokenHex := hex.EncodeToString(buffer)

	fmt.Fprintln(os.Stderr, "")
	fmt.Fprintln(os.Stderr, "  ┌──────────────────────────────────────────────────────────────────────")
	fmt.Fprintln(os.Stderr, "  │ Harbinger Setup 모드")
	fmt.Fprintln(os.Stderr, "  │")
	fmt.Fprintln(os.Stderr, "  │ Setup 토큰 (1회용):")
	fmt.Fprintln(os.Stderr, "  │   "+tokenHex)
	fmt.Fprintln(os.Stderr, "  │")
	fmt.Fprintln(os.Stderr, "  │ 브라우저에서 다음 URL 로 접속하세요:")
	fmt.Fprintln(os.Stderr, "  │   http://127.0.0.1:<port>/setup?setup_token=<token>")
	fmt.Fprintln(os.Stderr, "  │")
	fmt.Fprintln(os.Stderr, "  │ 원격 서버라면 SSH 로컬 포워딩을 사용하세요:")
	fmt.Fprintln(os.Stderr, "  │   ssh -L 4000:127.0.0.1:4000 <user>@<host>")
	fmt.Fprintln(os.Stderr, "  └──────────────────────────────────────────────────────────────────────")
	fmt.Fprintln(os.Stderr, "")
	return tokenHex, nil
}

// CompareToken 은 상수시간 비교로 토큰 일치 여부를 검사합니다.
//
// 일반 문자열 비교(==)는 일치하지 않는 첫 바이트에서 즉시 반환되어
// 타이밍 공격에 노출될 수 있으므로 subtle.ConstantTimeCompare 를 사용합니다.
func CompareToken(expected, provided string) bool {
	if len(expected) == 0 || len(provided) == 0 {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(provided)) == 1
}
