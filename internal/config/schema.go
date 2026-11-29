// Package config 는 Harbinger 의 부팅 설정을 담는 암호화된 로컬 파일을 읽고 씁니다.
//
// 이 패키지가 다루는 항목은 "DB 가 살아 있어야만 읽을 수 있는 값을 제외한
// 부팅 필수 항목"으로 한정됩니다.
//   - 메타DB 서비스 계정 접속 정보 (Repository.*)
//   - 마스터 키 보호 방식 (EncryptionProvider — Harbinger 는 local 만 지원)
//   - Setup 완료 여부 (SetupCompletedYN)
//
// 데이터 암호화 마스터 키는 이 파일이 아니라 메타DB system_settings.encryption_key 에
// 같은 패스프레이즈로 감싸(lpp:v1) 저장합니다 — internal/secret 참조.
//
// 설계는 Harpoon(sizzlei/harpoon) 의 동일 패키지를 따르며, 공통 설치 표준을 지킵니다.
// Harbinger 는 AWS 의존이 없어 KMS 모드를 두지 않습니다.
package config

// CurrentSchemaVersion 은 현재 LoadFromFile / WriteToFile 가 처리할 수 있는
// 스키마 버전입니다. 미래의 더 큰 버전이 들어오면 부팅을 거부합니다.
const CurrentSchemaVersion = 1

// FileMagic 은 파일 헤더에 들어가는 매직 바이트열입니다.
// 파일 손상 / 잘못된 파일 지정 / 다른 서비스의 설정 파일 지정을 즉시 식별합니다.
const FileMagic = "HARBINGER"

// Config 는 부팅 시 디스크에서 읽어들이는 전체 설정입니다.
type Config struct {
	// SchemaVersion 은 본 파일의 스키마 버전입니다.
	SchemaVersion int `json:"schema_version"`

	// InstanceID 는 Setup 시 1회 발급되는 UUID 입니다.
	// scrypt KDF 의 솔트로도 사용되므로 복호화 후 변경 금지.
	InstanceID string `json:"instance_id"`

	// CreatedAtUnix 는 Setup 시 시각(epoch)입니다. 감사용.
	CreatedAtUnix int64 `json:"created_at_unix"`

	// SetupCompletedYN 은 Setup 위저드가 모든 단계를 성공적으로 마쳤는지를 나타냅니다.
	// false 인 파일은 부팅을 차단하고 Setup 모드로 진입합니다.
	SetupCompletedYN bool `json:"setup_completed_yn"`

	// Repository 는 Harbinger 메타DB 서비스 계정 접속 정보입니다(설치 계정은 저장하지 않음).
	Repository RepositoryConfig `json:"repository"`

	// EncryptionProvider 는 마스터 키 보호 모드입니다. Harbinger 는 "local"(패스프레이즈 보호)만 지원합니다.
	EncryptionProvider string `json:"encryption_provider"`

	// BootstrapAdminEmail 은 Setup 마법사에서 입력한 초기 관리자 이메일입니다(감사용).
	BootstrapAdminEmail string `json:"bootstrap_admin_email,omitempty"`
}

// RepositoryConfig 는 Harbinger 메타DB 접속에 필요한 5요소입니다.
type RepositoryConfig struct {
	Endpoint string `json:"endpoint"`
	Port     int    `json:"port"`
	User     string `json:"user"`
	Password string `json:"password"`
	Database string `json:"database"`

	// TLS 는 메타DB 연결 TLS 모드입니다(go-sql-driver/mysql tls 파라미터).
	//   ""          : 사용 안 함
	//   "preferred" : 서버가 지원하면 사용(인증서 검증 안 함)
	//   "skip-verify": 사용, 인증서 검증 안 함
	//   "true"      : 사용, 시스템 CA 로 인증서 검증
	TLS string `json:"tls,omitempty"`
}

// ValidTLSMode 는 TLS 모드 값이 허용 값인지 반환합니다.
func ValidTLSMode(mode string) bool {
	switch mode {
	case "", "preferred", "skip-verify", "true":
		return true
	}
	return false
}

// Validate 는 부팅 직전 호출되며, 필수 필드 누락을 점검합니다.
//
// Setup 이 완료되지 않은(`SetupCompletedYN=false`) 파일은 본 함수에서
// ErrSetupIncomplete 를 반환하여 호출자가 Setup 모드로 분기하게 합니다.
func (configuration *Config) Validate() error {
	if configuration.SchemaVersion == 0 {
		return ErrInvalidSchema
	}
	if configuration.SchemaVersion > CurrentSchemaVersion {
		return ErrSchemaTooNew
	}
	if configuration.InstanceID == "" {
		return ErrInvalidSchema
	}
	if !configuration.SetupCompletedYN {
		return ErrSetupIncomplete
	}
	if configuration.Repository.Endpoint == "" || configuration.Repository.Database == "" || configuration.Repository.User == "" {
		return ErrIncompleteRepository
	}
	if configuration.Repository.Port <= 0 || configuration.Repository.Port > 65535 {
		return ErrIncompleteRepository
	}
	if !ValidTLSMode(configuration.Repository.TLS) {
		return ErrInvalidTLSMode
	}
	switch configuration.EncryptionProvider {
	case "local", "":
		// 빈 값은 local 로 해석합니다.
	default:
		return ErrUnknownProvider
	}
	return nil
}
