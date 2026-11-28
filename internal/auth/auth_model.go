package auth

import (
	"time"
)

// User는 'users' 테이블의 스키마를 Go 코드로 표현합니다.
// (DBA 님이 작성하신 DDL을 기반으로 작성되었습니다 ㅋ ㅋ)
type User struct {
	ID             uint64     `json:"id" db:"id"`                           // bigint UNSIGNED
	UserName       string     `json:"user_name" db:"user_name"`             // varchar(100)
	Email          string     `json:"email" db:"email"`                     // varchar(150)
	Organization   *string    `json:"organization" db:"organization"`       // varchar(50) NULL
	OtpCode        *string    `json:"otp_code" db:"otp_code"`               // varchar(255) NULL — Store 가 복호화한 평문 비밀키
	PrivilegesType string     `json:"privileges_type" db:"privileges_type"` // char(5)
	LastLoginDt    *time.Time `json:"last_login_dt" db:"last_login_dt"`     // datetime(0) NULL
	VerifyYn       bool       `json:"verify_yn" db:"verify_yn"`             // tinyint(1) (0 or 1)
	UseYn          bool       `json:"use_yn" db:"use_yn"`                   // tinyint(1) — false = 비활성 계정(로그인 차단)
	DeleteYn       bool       `json:"delete_yn" db:"delete_yn"`             // tinyint(1) — true = 삭제(익명화) 완료. 관리 목록에서 숨김
	ThemePref      string     `json:"theme_pref" db:"theme_pref"`           // varchar(10) — 'light' | 'dark'
	CreatedAt      time.Time  `json:"created_at" db:"created_at"`           // datetime(0)
	UpdatedBy      *uint64    `json:"updated_by" db:"updated_by"`           // bigint UNSIGNED NULL — 논리상 users.id 참조
	UpdatedAt      time.Time  `json:"updated_at" db:"updated_at"`           // datetime(0)
}

// UserResourceCount 는 특정 사용자가 등록한(소유한) 리소스 건수입니다.
// 계정 삭제 시 무엇이 남는지 관리자에게 안내하기 위해 사용됩니다 (차단 조건 아님).
type UserResourceCount struct {
	NoticeCnt       int `db:"notice_cnt"`
	TemplateCnt     int `db:"template_cnt"`
	SlackbotCnt     int `db:"slackbot_cnt"`
	ChannelGroupCnt int `db:"channel_group_cnt"`
	ChannelCnt      int `db:"channel_cnt"`
	GroupMappingCnt int `db:"group_mapping_cnt"`
}

// Total 은 전체 리소스 건수 합계입니다. 0 이면 안내 문구를 생략합니다.
func (c UserResourceCount) Total() int {
	return c.NoticeCnt + c.TemplateCnt + c.SlackbotCnt +
		c.ChannelGroupCnt + c.ChannelCnt + c.GroupMappingCnt
}
