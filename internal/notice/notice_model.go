package notice

import (
	"time"
)

// NoticeSchedule은 'notice_schedules' 테이블의 스키마입니다.
type NoticeSchedule struct {
	ID               uint64    `json:"id" db:"id"`
	NoticeTitle      string    `json:"notice_title" db:"notice_title"`
	TemplateID       uint64    `json:"template_id" db:"template_id"`
	MessageType      string    `json:"message_type" db:"message_type"` // (신규 필드)
	ChannelGroupID   uint64    `json:"channel_group_id" db:"channel_group_id"`
	ChannelGroupName string    `json:"channel_group_name" db:"channel_group_name"`
	NoticeStartDe    time.Time `json:"notice_start_de" db:"notice_start_de"`
	NoticeEndDe      time.Time `json:"notice_end_de" db:"notice_end_de"`
	NoticeTime       string    `json:"notice_time" db:"notice_time"`
	NoticeInterval   string    `json:"notice_interval" db:"notice_interval"`
	HereYn           bool      `json:"here_yn" db:"here_yn"`
	ChannelYn        bool      `json:"channel_yn" db:"channel_yn"`
	NoticeContents   string    `json:"notice_contents" db:"notice_contents"` // JSON
	SlackbotID       uint64    `json:"slackbot_id" db:"slackbot_id"`
	CreatedID        uint64    `json:"created_id" db:"created_id"`
	CreatedByName    string    `json:"created_by_name" db:"user_name"`
	CreatedAt        time.Time `json:"created_at" db:"created_at"`
	UpdatedAt        time.Time `json:"updated_at" db:"updated_at"`
}

// NoticeHistory 공지사항 발송 이력 모델 (채널 단위 row)
//
// (마이그레이션) 기존 row 는 channel_id/channel_name 이 NULL 이고 send_channel_ids 에
// CSV 가 들어있을 수 있습니다. 화면에선 LegacyChannelIDs 로 폴백 렌더합니다.
type NoticeHistory struct {
	ID               int64     `db:"id"                   json:"id"`
	NoticeScheduleID int64     `db:"notice_schedule_id"   json:"notice_schedule_id"`
	ChannelID        *string   `db:"channel_id"           json:"channel_id"`
	ChannelName      *string   `db:"channel_name"         json:"channel_name"`
	HistStatus       string    `db:"hist_status"          json:"hist_status"` // SUCCESS / FAILED
	ErrorMessage     *string   `db:"error_message"        json:"error_message"`
	SendContents     string    `db:"send_contents"        json:"send_contents"`
	LegacyChannelIDs *string   `db:"send_channel_ids"     json:"send_channel_ids"` // (deprecated) 기존 row 호환
	CreatedAt        time.Time `db:"created_at"           json:"created_at"`
}

// 이력 상태 상수
const (
	HistStatusSuccess = "SUCCESS"
	HistStatusFailed  = "FAILED"
)