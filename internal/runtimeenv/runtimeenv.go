// Package runtimeenv 는 배포 환경(조직)마다 달라지는 런타임 값을
// 환경 변수에서 읽어 한 곳에서 제공합니다.
//
//   - HARBINGER_TIMEZONE            : 서비스 기준 타임존(IANA 이름). 기본 Asia/Seoul.
//     공지 발송 시각 · 오늘 날짜 판단 · 메타DB 세션 time_zone 이 모두 이 값을 따릅니다.
//   - HARBINGER_SIGNUP_SLACK_VERIFY : 회원가입 시 Slack 워크스페이스 이메일 검증 여부. 기본 true.
//     false 면 Slack 조회 없이 가입되고 관리자 승인 대기(verify_yn=0)로 들어갑니다(로컬 개발 · Slack 미연동 환경).
//
// 값은 프로세스 기동 시 1회 읽어 캐시합니다.
package runtimeenv

import (
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultTimezone 은 HARBINGER_TIMEZONE 미설정 시 사용하는 타임존입니다.
	DefaultTimezone = "Asia/Seoul"

	envTimezone          = "HARBINGER_TIMEZONE"
	envSignupSlackVerify = "HARBINGER_SIGNUP_SLACK_VERIFY"
)

var (
	once              sync.Once
	tzName            string
	location          *time.Location
	signupSlackVerify bool
)

func load() {
	once.Do(func() {
		tzName = strings.TrimSpace(os.Getenv(envTimezone))
		if tzName == "" {
			tzName = DefaultTimezone
		}
		loc, err := time.LoadLocation(tzName)
		if err != nil {
			// tzdata 가 없거나 이름이 틀리면 기본값으로. 기본값마저 못 읽으면 KST 고정 오프셋.
			tzName = DefaultTimezone
			if loc, err = time.LoadLocation(DefaultTimezone); err != nil {
				loc = time.FixedZone("KST", 9*60*60)
			}
		}
		location = loc

		signupSlackVerify = parseBool(os.Getenv(envSignupSlackVerify), true)
	})
}

// parseBool 은 빈 값이면 def, 해석할 수 없는 값도 def 를 돌려줍니다.
func parseBool(raw string, def bool) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return def
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return def
	}
	return v
}

// TimezoneName 은 서비스 기준 타임존의 IANA 이름을 반환합니다.
func TimezoneName() string {
	load()
	return tzName
}

// Location 은 서비스 기준 타임존을 반환합니다.
func Location() *time.Location {
	load()
	return location
}

// MySQLOffset 은 t 시점의 기준 타임존 오프셋을 MySQL time_zone 형식("+09:00")으로 반환합니다.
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

// SignupSlackVerify 는 회원가입 시 Slack 이메일 검증을 할지 반환합니다.
func SignupSlackVerify() bool {
	load()
	return signupSlackVerify
}
