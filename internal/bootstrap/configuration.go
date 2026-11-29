// Package bootstrap 는 Harbinger 의 부팅 설정 로드 · Setup 모드 분기 · 암호화 초기화를 담당합니다.
package bootstrap

import (
	"errors"
	"fmt"
	"os"

	"harbinger/internal/config"
	"harbinger/internal/database"
)

// ErrSetupRequired 는 LoadConfiguration 이 Setup 미완료 / 파일 부재를
// 호출자에게 알리는 sentinel 입니다. 호출자는 이 에러를 받으면 Setup 모드로 부팅합니다.
var ErrSetupRequired = errors.New("bootstrap: setup required")

// LoadConfiguration 은 운영 부팅 흐름에서 호출되는 통합 헬퍼입니다.
//
// 동작:
//  1. 경로 해석(-config-file 플래그 → DefaultPath)
//  2. config.LoadFromFile 로 복호화 + 검증 (패스프레이즈: config.Passphrase — 메모리 → 환경변수)
//  3. Setup 미완료(또는 파일 부재)인 경우 ErrSetupRequired 반환 — 호출자는 Setup 모드로 분기
//  4. 패스프레이즈 / 권한 / 스키마 등 결정적 오류는 그대로 반환 — 호출자가 fatal 종료
func LoadConfiguration(flagPath string) (*config.Config, error) {
	resolvedPath := config.ResolvePath(flagPath)

	loaded, err := config.LoadFromFileWith(resolvedPath, config.Passphrase())
	if err != nil {
		if errors.Is(err, config.ErrFileNotFound) || errors.Is(err, config.ErrSetupIncomplete) {
			fmt.Fprintf(os.Stderr,
				"[bootstrap] Harbinger 설정 파일이 없거나 Setup 이 완료되지 않았습니다 (path=%s).\n"+
					"            Setup 모드로 기동합니다 — 아래에 출력되는 1회용 토큰으로 /setup 에 접속하세요.\n",
				resolvedPath)
			return loaded, ErrSetupRequired
		}
		return nil, err
	}
	return loaded, nil
}

// BuildDatabaseInput 은 *config.Config 의 Repository 섹션을 database.DBI 로 변환합니다.
func BuildDatabaseInput(loaded *config.Config) database.DBI {
	return database.DBI{
		User:     loaded.Repository.User,
		Password: loaded.Repository.Password,
		Endpoint: loaded.Repository.Endpoint,
		Port:     loaded.Repository.Port,
		Database: loaded.Repository.Database,
		TLS:      loaded.Repository.TLS,
	}
}
