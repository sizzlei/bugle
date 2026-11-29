package config

// DefaultPath 는 -config-file 플래그를 주지 않았을 때의 설정 파일 경로입니다.
//
// 설정 파일 경로는 실행 플래그로만 받습니다(환경변수는 패스프레이즈 하나만 씁니다).
// 컨테이너에서는 볼륨을 마운트하기 좋도록 작업 디렉터리 기준의 ./data 를 기본으로 둡니다.
const DefaultPath = "./data/config.enc.json"

// ResolvePath 는 플래그 값이 있으면 그 값을, 없으면 DefaultPath 를 돌려줍니다.
func ResolvePath(flagValue string) string {
	if flagValue != "" {
		return flagValue
	}
	return DefaultPath
}
