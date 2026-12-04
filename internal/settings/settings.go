// Package settings 는 관리자 설정 화면에서 바꾸는 운영 설정값(system_settings)을 다룹니다.
//
// 공통 지침 「설정값을 받는 위치」: 환경 변수로 받던 값을 설치 위저드 초기값 + 설정 화면으로 옮겼습니다.
// 값은 문자열로 저장하고, 각 항목은 Def 에 기본값 · 검증 · 재기동 필요 여부를 둡니다.
// system_settings 의 encryption_key(마스터 키)는 이 패키지가 다루지 않습니다(internal/bootstrap).
package settings

import (
	"fmt"
	"net"
	"net/textproto"
	"strconv"
	"strings"
	"time"
)

// 설정 키 — system_settings.config_key
const (
	KeyServerTimezone   = "server_timezone"
	KeyCookieSecure     = "cookie_secure"
	KeyTrustedProxies   = "trusted_proxies"
	KeyProxyHeader      = "proxy_header"
	KeyDebugLog         = "debug_log"
	KeySlackVerify      = "slack_verify"
	KeyLoginMaxFailures = "login_max_failures"
	KeyEnrollCodeTTL    = "enroll_code_ttl_hours"
	KeySessionIdle      = "session_idle_minutes"
	KeyInactiveLockDays = "inactive_lock_days"
	KeyPendingExpire    = "pending_expire_days"
)

// Kind 는 설정 화면 입력 종류입니다.
type Kind string

const (
	KindText Kind = "text"
	KindBool Kind = "bool"
	KindInt  Kind = "int"
)

// Def 는 설정 항목 하나의 정의입니다.
type Def struct {
	Key     string
	Label   string
	Desc    string
	Kind    Kind
	Default string
	// Restart 가 true 면 값을 바꾼 뒤 재기동해야 적용됩니다(설정 화면에 표시).
	Restart  bool
	Validate func(string) error
}

// Defs 는 설정 화면에 보이는 순서대로 나열한 항목입니다.
var Defs = []Def{
	{
		Key: KeyServerTimezone, Label: "서비스 타임존", Kind: KindText, Default: "Asia/Seoul", Restart: true,
		Desc:     "IANA 이름(예: Asia/Seoul, UTC). 발송 시각 · 오늘 판단 · 메타DB 세션 time_zone 기준",
		Validate: validateTimezone,
	},
	{
		Key: KeyCookieSecure, Label: "HTTPS 사용(쿠키 Secure · HSTS)", Kind: KindBool, Default: "false", Restart: true,
		Desc:     "HTTPS 로 접속하는 운영 환경이면 켭니다. 켜면 http:// 로는 로그인이 유지되지 않습니다",
		Validate: validateBool,
	},
	{
		Key: KeyTrustedProxies, Label: "신뢰 프록시 대역", Kind: KindText, Default: "", Restart: true,
		Desc:     "앞단 LB · 프록시의 IP 또는 CIDR(쉼표 구분). 비우면 접속 주소를 그대로 클라이언트 IP 로 씁니다",
		Validate: validateProxies,
	},
	{
		Key: KeyProxyHeader, Label: "클라이언트 IP 헤더", Kind: KindText, Default: "X-Forwarded-For", Restart: true,
		Desc:     "신뢰 프록시가 실제 클라이언트 IP 를 넣는 헤더",
		Validate: validateHeader,
	},
	{
		Key: KeySlackVerify, Label: "Slack 본인 확인", Kind: KindBool, Default: "true",
		Desc:     "켜면 가입 시 Slack 워크스페이스 이메일을 확인해 바로 승인하고, OTP 등록 전 본인 확인으로 Slack DM 인증 코드를 쓸 수 있습니다. 끄면 가입은 관리자 승인 대기, OTP 재등록은 관리자 발급 등록 코드로만",
		Validate: validateBool,
	},
	{
		Key: KeyLoginMaxFailures, Label: "로그인 연속 실패 허용 횟수", Kind: KindInt, Default: "5",
		Desc:     "OTP 를 연속으로 이 횟수만큼 틀리면 계정을 잠급니다(관리자가 해제). OTP 등록 코드도 이 횟수만큼 틀리면 무효. 3~20",
		Validate: validateRange(3, 20),
	},
	{
		Key: KeyEnrollCodeTTL, Label: "OTP 등록 코드 유효 시간(시간)", Kind: KindInt, Default: "24",
		Desc:     "관리자가 발급한 1회용 등록 코드의 유효 시간. 1~168",
		Validate: validateRange(1, 168),
	},
	{
		Key: KeySessionIdle, Label: "세션 유휴 만료(분)", Kind: KindInt, Default: "60",
		Desc:     "이 시간 동안 아무 요청이 없으면 로그아웃합니다. 화면을 쓰는 동안에는 자동으로 연장되고, 만료 5분 전에 [세션 연장]을 묻습니다. 10~480",
		Validate: validateRange(10, 480),
	},
	{
		Key: KeyInactiveLockDays, Label: "미사용 계정 잠금(일)", Kind: KindInt, Default: "90",
		Desc:     "마지막 로그인(또는 승인 · 잠금 해제 · 재활성) 뒤 이 기간 동안 로그인하지 않은 계정을 잠급니다(관리자가 해제). 초기 관리자는 제외. 0 = 사용 안 함, 7~365",
		Validate: validateZeroOrRange(7, 365),
	},
	{
		Key: KeyPendingExpire, Label: "승인 대기 자동 만료(일)", Kind: KindInt, Default: "30",
		Desc:     "가입 신청 후 이 기간 동안 승인되지 않은 신청을 비활성화합니다. 0 = 사용 안 함, 1~365",
		Validate: validateZeroOrRange(1, 365),
	},
	{
		Key: KeyDebugLog, Label: "디버그 로그", Kind: KindBool, Default: "false",
		Desc:     "문제 확인용 상세 로그",
		Validate: validateBool,
	},
}

// Find 는 키로 정의를 찾습니다.
func Find(key string) (Def, bool) {
	for _, d := range Defs {
		if d.Key == key {
			return d, true
		}
	}
	return Def{}, false
}

// Normalize 는 입력값을 저장 형태로 다듬고 검증합니다.
func Normalize(key, raw string) (string, error) {
	def, ok := Find(key)
	if !ok {
		return "", fmt.Errorf("알 수 없는 설정 항목입니다: %s", key)
	}
	value := strings.TrimSpace(raw)
	switch def.Kind {
	case KindBool:
		b, err := strconv.ParseBool(value)
		if err != nil {
			value = "false"
		} else {
			value = strconv.FormatBool(b)
		}
	case KindText:
		if key == KeyTrustedProxies {
			value = normalizeList(value)
		}
	}
	if def.Validate != nil {
		if err := def.Validate(value); err != nil {
			return "", fmt.Errorf("%s: %w", def.Label, err)
		}
	}
	return value, nil
}

func normalizeList(v string) string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, ",")
}

func validateTimezone(v string) error {
	if v == "" {
		return fmt.Errorf("비울 수 없습니다")
	}
	if _, err := time.LoadLocation(v); err != nil {
		return fmt.Errorf("알 수 없는 타임존입니다(IANA 이름, 예: Asia/Seoul)")
	}
	return nil
}

func validateBool(v string) error {
	if _, err := strconv.ParseBool(v); err != nil {
		return fmt.Errorf("true 또는 false 여야 합니다")
	}
	return nil
}

func validateRange(min, max int) func(string) error {
	return func(v string) error {
		n, err := strconv.Atoi(v)
		if err != nil || n < min || n > max {
			return fmt.Errorf("%d~%d 사이 정수여야 합니다", min, max)
		}
		return nil
	}
}

// validateZeroOrRange 는 0(사용 안 함) 또는 min~max 를 허용합니다.
func validateZeroOrRange(min, max int) func(string) error {
	return func(v string) error {
		n, err := strconv.Atoi(v)
		if err != nil || (n != 0 && (n < min || n > max)) {
			return fmt.Errorf("0(사용 안 함) 또는 %d~%d 사이 정수여야 합니다", min, max)
		}
		return nil
	}
}

func validateProxies(v string) error {
	if v == "" {
		return nil
	}
	for _, p := range strings.Split(v, ",") {
		if net.ParseIP(p) != nil {
			continue
		}
		if _, _, err := net.ParseCIDR(p); err != nil {
			return fmt.Errorf("%q 는 IP 또는 CIDR 이 아닙니다", p)
		}
	}
	return nil
}

func validateHeader(v string) error {
	if v == "" {
		return fmt.Errorf("비울 수 없습니다")
	}
	if textproto.CanonicalMIMEHeaderKey(v) == "" || strings.ContainsAny(v, " :\r\n") {
		return fmt.Errorf("헤더 이름 형식이 아닙니다")
	}
	return nil
}
