// Package runtimeenv 는 운영 중 참조하는 서비스 설정의 "현재 값"을 한 곳에서 제공합니다.
//
// 값은 환경 변수가 아니라 메타DB system_settings 에서 읽습니다(공통 지침 「설정값을 받는 위치」).
// 기동 시 settings.Service.Load 가 Configure 로 채우고, 관리자 설정 화면에서 즉시 적용 항목을
// 바꾸면 다시 Configure 를 부릅니다. DB 를 읽기 전(설치 모드 · 기동 초기)에는 기본값을 씁니다.
//
//   - 서비스 타임존            : 발송 시각 · 오늘 판단 · 메타DB 세션 time_zone (재기동 후 적용)
//   - Slack 본인 확인          : 가입 시 Slack 이메일 확인 + OTP 등록 전 Slack DM 인증 코드 (즉시)
//   - 로그인 연속 실패 허용 횟수 : 넘으면 계정 잠금 (즉시)
//   - 세션 유휴 만료 · 미사용 계정 잠금 · 승인 대기 자동 만료 (즉시)
package runtimeenv

import (
	"strconv"
	"sync"
	"time"
)

const (
	// DefaultTimezone 은 설정이 없을 때 쓰는 서비스 타임존입니다.
	DefaultTimezone = "Asia/Seoul"
	// DefaultLoginMaxFailures 는 설정이 없을 때 쓰는 연속 실패 허용 횟수입니다.
	DefaultLoginMaxFailures = 5
	// DefaultEnrollCodeTTL 은 OTP 등록 코드 기본 유효 시간입니다.
	DefaultEnrollCodeTTL = 24 * time.Hour
	// DefaultSessionIdle 은 세션 유휴 만료 기본값입니다(활동하면 자동 연장).
	DefaultSessionIdle = 60 * time.Minute
	// DefaultInactiveLockDays 는 미사용 계정 잠금 기본값(일)입니다. 0 = 사용 안 함.
	DefaultInactiveLockDays = 90
	// DefaultPendingExpireDays 는 승인 대기 가입 신청 자동 만료 기본값(일)입니다. 0 = 사용 안 함.
	DefaultPendingExpireDays = 30
)

// Values 는 runtimeenv 가 들고 있는 설정 값 묶음입니다.
type Values struct {
	Timezone         string
	SlackVerify      bool
	LoginMaxFailures int
	// EnrollCodeTTL 은 관리자 발급 OTP 등록 코드의 유효 시간입니다(연속 실패 한도는 LoginMaxFailures 와 같음 — Javelin 과 동일).
	EnrollCodeTTL time.Duration
	// SessionIdle 은 세션 유휴 만료입니다(0 이하면 기존 값 유지).
	SessionIdle time.Duration
	// InactiveLockDays · PendingExpire 는 0 이면 사용 안 함입니다.
	InactiveLockDays int
	PendingExpire    int
}

var (
	mu               sync.RWMutex
	tzName           = DefaultTimezone
	location         = mustLoad(DefaultTimezone)
	slackVerify      = true
	loginMaxFailures = DefaultLoginMaxFailures
	enrollCodeTTL    = DefaultEnrollCodeTTL
	sessionIdle      = DefaultSessionIdle
	inactiveLockDays = DefaultInactiveLockDays
	pendingExpire    = DefaultPendingExpireDays
)

func mustLoad(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		// tzdata 가 없는 환경 — 한국은 서머타임이 없어 고정 오프셋으로 충분합니다.
		return time.FixedZone("KST", 9*60*60)
	}
	return loc
}

// Configure 는 설정 값을 반영합니다. 타임존 이름이 잘못됐으면 기존 값을 유지하고 false 를 돌려줍니다.
func Configure(v Values) (timezoneOK bool) {
	mu.Lock()
	defer mu.Unlock()
	timezoneOK = true
	if v.Timezone != "" {
		if loc, err := time.LoadLocation(v.Timezone); err == nil {
			tzName, location = v.Timezone, loc
		} else {
			timezoneOK = false
		}
	}
	slackVerify = v.SlackVerify
	if v.LoginMaxFailures > 0 {
		loginMaxFailures = v.LoginMaxFailures
	}
	if v.EnrollCodeTTL > 0 {
		enrollCodeTTL = v.EnrollCodeTTL
	}
	if v.SessionIdle > 0 {
		sessionIdle = v.SessionIdle
	}
	if v.InactiveLockDays >= 0 {
		inactiveLockDays = v.InactiveLockDays
	}
	if v.PendingExpire >= 0 {
		pendingExpire = v.PendingExpire
	}
	return timezoneOK
}

// TimezoneName 은 서비스 타임존의 IANA 이름을 반환합니다.
func TimezoneName() string {
	mu.RLock()
	defer mu.RUnlock()
	return tzName
}

// Location 은 서비스 타임존을 반환합니다.
func Location() *time.Location {
	mu.RLock()
	defer mu.RUnlock()
	return location
}

// MySQLOffset 은 t 시점의 서비스 타임존 오프셋을 MySQL time_zone 형식("+09:00")으로 반환합니다.
//
// 이름(Asia/Seoul) 대신 오프셋을 쓰는 이유: MySQL 은 이름형 time_zone 에 타임존 테이블
// (mysql.time_zone_name)이 필요한데, 로컬 설치 MySQL 에는 대개 비어 있습니다.
// 서머타임이 있는 타임존은 연결이 만들어진 시점의 오프셋이 적용되며, 연결 수명(5분) 안에 갱신됩니다.
func MySQLOffset(t time.Time) string {
	_, offset := t.In(Location()).Zone()
	sign := '+'
	if offset < 0 {
		sign = '-'
		offset = -offset
	}
	return string(sign) + twoDigits(offset/3600) + ":" + twoDigits((offset%3600)/60)
}

func twoDigits(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

// SlackVerify 는 Slack 본인 확인(가입 이메일 확인 · OTP 등록 전 DM 인증 코드)을 쓰는지 반환합니다.
func SlackVerify() bool {
	mu.RLock()
	defer mu.RUnlock()
	return slackVerify
}

// LoginMaxFailures 는 계정을 잠그기 전까지 허용하는 연속 로그인 실패 횟수입니다.
func LoginMaxFailures() int {
	mu.RLock()
	defer mu.RUnlock()
	return loginMaxFailures
}

// EnrollCodeTTL 은 관리자 발급 OTP 등록 코드의 유효 시간입니다.
func EnrollCodeTTL() time.Duration {
	mu.RLock()
	defer mu.RUnlock()
	return enrollCodeTTL
}

// EnrollCodeMaxFailures 는 등록 코드를 무효로 만들기 전까지 허용하는 연속 실패 횟수입니다(로그인 연속 실패 허용 횟수와 같음).
func EnrollCodeMaxFailures() int {
	return LoginMaxFailures()
}

// SessionIdle 은 세션 유휴 만료 시간입니다. 활동 중이면 이 시간만큼씩 자동 연장됩니다.
func SessionIdle() time.Duration {
	mu.RLock()
	defer mu.RUnlock()
	return sessionIdle
}

// InactiveLockDays 는 미사용 계정을 잠그는 기준(일)입니다. 0 이면 사용하지 않습니다.
func InactiveLockDays() int {
	mu.RLock()
	defer mu.RUnlock()
	return inactiveLockDays
}

// PendingExpireDays 는 승인 대기 가입 신청을 비활성화하는 기준(일)입니다. 0 이면 사용하지 않습니다.
func PendingExpireDays() int {
	mu.RLock()
	defer mu.RUnlock()
	return pendingExpire
}
