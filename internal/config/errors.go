package config

import "errors"

// 본 패키지가 호출자에게 노출하는 표준 에러들입니다.
// 호출자(주로 internal/bootstrap)는 이 에러들을 errors.Is 로 식별하여
// Setup 모드 진입 / 운영 가이드 메시지 출력 / 부팅 거부를 분기합니다.
var (
	// ErrFileNotFound 는 설정 파일이 존재하지 않을 때 발생합니다.
	// 호출자는 이 에러를 본 즉시 Setup 모드로 진입합니다.
	ErrFileNotFound = errors.New("config: file not found")

	// ErrFilePermission 은 파일 권한 비트가 0077 마스크에 걸린 경우 발생합니다.
	// 즉 그룹/타 사용자에게 read/write 권한이 노출되어 있는 상태입니다.
	ErrFilePermission = errors.New("config: file permission too open (require chmod 0600)")

	// ErrDirPermission 은 설정 파일이 있는 데이터 디렉터리 권한이 0700 보다 넓을 때 발생합니다.
	ErrDirPermission = errors.New("config: data directory permission too open (require chmod 0700)")

	// ErrPassphraseMissing 은 HARBINGER_CONFIG_PASSPHRASE 환경변수가 비어있을 때 발생합니다.
	ErrPassphraseMissing = errors.New("config: HARBINGER_CONFIG_PASSPHRASE is required")

	// ErrInvalidTLSMode 는 Repository.TLS 가 허용 값이 아닐 때 발생합니다.
	ErrInvalidTLSMode = errors.New("config: repository tls must be one of: (empty), true, skip-verify, preferred")

	// ErrInvalidPassphrase 는 KDF 로 유도된 키가 GCM 인증 태그를 통과하지 못한 경우 발생합니다.
	// 패스프레이즈 불일치 또는 파일 변조 두 가지 원인이 있습니다.
	ErrInvalidPassphrase = errors.New("config: invalid passphrase or file tampered")

	// ErrInvalidSchema 는 헤더의 매직 / 버전 / instance_id 가 비정상일 때 발생합니다.
	ErrInvalidSchema = errors.New("config: invalid schema header")

	// ErrSchemaTooNew 는 파일의 스키마 버전이 현재 바이너리가 처리할 수 있는 버전보다 클 때 발생합니다.
	// 다운그레이드 공격 / 미래 버전 파일을 구버전 바이너리에서 읽으려는 시도를 막습니다.
	ErrSchemaTooNew = errors.New("config: schema version is newer than this binary supports")

	// ErrSetupIncomplete 는 SetupCompletedYN=false 인 파일에서 발생합니다.
	// 호출자는 이 에러를 본 즉시 Setup 모드로 진입합니다.
	ErrSetupIncomplete = errors.New("config: setup is not completed")

	// ErrIncompleteRepository 는 DB 접속 정보 5요소 중 누락된 항목이 있을 때 발생합니다.
	ErrIncompleteRepository = errors.New("config: repository configuration is incomplete")

	// ErrUnknownProvider 는 EncryptionProvider 가 정의되지 않은 값일 때 발생합니다.
	ErrUnknownProvider = errors.New("config: unknown encryption_provider (allowed: local)")
)
