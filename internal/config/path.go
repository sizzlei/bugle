package config

import "os"

// EnvOverride 는 설정 파일 경로를 외부에서 주입할 수 있는 환경 변수입니다.
const EnvOverride = "HARBINGER_CONFIG_FILE"

// DefaultPath 는 -config-file 플래그와 HARBINGER_CONFIG_FILE 환경 변수가
// 모두 지정되지 않은 경우 사용되는 기본 경로입니다.
//
// 컨테이너에서는 /var/lib/harbinger/config.enc.json 같은 위치에 마운트하기
// 좋도록 작업 디렉터리 기준의 ./data 를 기본으로 둡니다.
const DefaultPath = "./data/config.enc.json"

// ResolvePath 는 다음 우선순위로 설정 파일 경로를 결정합니다.
//  1. CLI 플래그 (호출자가 인자로 넘김)
//  2. 환경변수 HARBINGER_CONFIG_FILE
//  3. DefaultPath
func ResolvePath(flagValue string) string {
	if flagValue != "" {
		return flagValue
	}
	if env := os.Getenv(EnvOverride); env != "" {
		return env
	}
	return DefaultPath
}
