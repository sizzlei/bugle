package notice

import (
    "log"
    // "time"

    "github.com/jmoiron/sqlx"
    _ "github.com/go-sql-driver/mysql"
)

// Store 는 notice 도메인의 DB 액세스 (notice_schedules, notice_history) 를 담당합니다.
type Store struct {
    db *sqlx.DB
}

// NewStore 는 Store 의 생성자입니다.
func NewStore(db *sqlx.DB) *Store {
    return &Store{db: db}
}

// GetActiveNotices는 활성화된 공지 목록을 반환합니다.
// func (s *Store) GetActiveNotices(userID uint64, userRole string) ([]NoticeSchedule, error) {
//     var notices []NoticeSchedule
//     var args []interface{} // (동적 쿼리를 위한 인자)

//     // (수정) 기본 쿼리 (JOIN users)
//     query := `
//         SELECT 
//             ns.id, ns.notice_title, ns.template_id, ns.message_type, ns.channel_group_id, 
//             ns.notice_start_de, ns.notice_end_de, ns.notice_time, 
//             ns.notice_interval, ns.here_yn, ns.channel_yn, 
//             ns.notice_contents, ns.slackbot_id, 
//             ns.created_id, ns.created_at, ns.updated_at,
//             u.user_name
//         FROM 
//             notice_schedules AS ns
//         JOIN 
//             users AS u ON ns.created_id = u.id
//         WHERE 
//             ns.notice_end_de >= CURDATE()
//     `

//     // (수정) 권한 부여 로직: USERS일 경우, created_id 조건 추가
//     if userRole != "ADMIN" {
//         query += " AND ns.created_id = ? "
//         args = append(args, userID)
//     }

//     query += " ORDER BY ns.notice_end_de ASC "
    
//     // (수정) sqlx.Select는 동적 인자를 받음
//     err := s.db.Select(&notices, query, args...)
//     if err != nil {
//         log.Printf("[ERROR] GetActiveNotices DB 에러: %v", err)
//         return nil, err
//     }
    
//     return notices, nil
// }

// noticeSelectColumns 는 모든 notice 조회 쿼리에서 공통으로 쓰이는 컬럼 셋입니다.
const noticeSelectColumns = `
    ns.id, ns.notice_title, ns.template_id, ns.message_type, ns.channel_group_id,
    ns.notice_start_de, ns.notice_end_de, ns.notice_time,
    ns.notice_interval, ns.here_yn, ns.channel_yn,
    ns.notice_contents, ns.slackbot_id,
    ns.created_id, ns.created_at, ns.updated_at,
    COALESCE(u.user_name, '(삭제된 사용자)') AS user_name,
    cg.channel_group_name`

// users 는 LEFT JOIN 입니다. 작성자 계정이 완전 삭제되어도 공지가 목록에서
// 조용히 사라지지 않게 하기 위함입니다 (INNER JOIN 이면 화면에선 안 보이는데
// 스케줄러는 계속 발송하는 '유령 공지' 가 됩니다).
const noticeFromJoin = `
    FROM notice_schedules AS ns
    LEFT JOIN users     AS u  ON ns.created_id = u.id
    JOIN channel_groups AS cg ON ns.channel_group_id = cg.id`

// NoticeFilter 는 공지 목록 조회용 검색·필터 조건입니다.
//   Query     — 공지 제목 LIKE 검색 (빈 문자열이면 무시)
//   GroupID   — 채널 그룹 일치 (0이면 무시)
//   OnlyMine  — true 면 본인이 만든 것만 (ADMIN 도 적용)
type NoticeFilter struct {
    Query    string
    GroupID  uint64
    OnlyMine bool
}

func (s *Store) GetAllNotices(userID uint64, userRole string, f NoticeFilter) ([]NoticeSchedule, error) {
    var notices []NoticeSchedule
    args := []interface{}{}

    query := "SELECT " + noticeSelectColumns + noticeFromJoin + " WHERE 1=1 "
    // 권한: USERS 는 자신 것만
    if userRole != "ADMIN" {
        query += " AND ns.created_id = ? "
        args = append(args, userID)
    }
    // 필터: '내 공지만'
    if f.OnlyMine && userRole == "ADMIN" {
        query += " AND ns.created_id = ? "
        args = append(args, userID)
    }
    // 필터: 채널 그룹
    if f.GroupID > 0 {
        query += " AND ns.channel_group_id = ? "
        args = append(args, f.GroupID)
    }
    // 필터: 제목 LIKE
    if f.Query != "" {
        query += " AND ns.notice_title LIKE ? "
        args = append(args, "%"+f.Query+"%")
    }
    query += " ORDER BY ns.notice_end_de DESC, ns.notice_time ASC "

    if err := s.db.Select(&notices, query, args...); err != nil {
        log.Printf("[ERROR] GetAllNotices DB 에러: %v", err)
        return nil, err
    }
    return notices, nil
}

// GetActiveNotices 는 종료일이 오늘 이후(>=)인 공지만 SQL WHERE 절로 필터링해 반환합니다.
// (대시보드/목록의 '진행 중' 패널 전용)
func (s *Store) GetActiveNotices(userID uint64, userRole string) ([]NoticeSchedule, error) {
    var notices []NoticeSchedule
    args := []interface{}{}

    query := "SELECT " + noticeSelectColumns + noticeFromJoin +
        " WHERE ns.notice_end_de >= CURDATE() "
    if userRole != "ADMIN" {
        query += " AND ns.created_id = ? "
        args = append(args, userID)
    }
    query += " ORDER BY ns.notice_end_de ASC, ns.notice_time ASC "

    if err := s.db.Select(&notices, query, args...); err != nil {
        log.Printf("[ERROR] GetActiveNotices DB 에러: %v", err)
        return nil, err
    }
    return notices, nil
}

// GetNoticeScheduleByID 는 ID 로 공지 스케줄 1행을 조회합니다 (notice_contents JSON 포함).
func (s *Store) GetNoticeScheduleByID(id uint64) (*NoticeSchedule, error) {
    var ns NoticeSchedule
    query := `
        SELECT 
            id, notice_title, template_id, message_type, channel_group_id, 
            notice_start_de, notice_end_de, notice_time, 
            notice_interval, here_yn, channel_yn, 
            notice_contents, slackbot_id, 
            created_id, created_at, updated_at
        FROM notice_schedules
        WHERE id = ?
    `
    err := s.db.Get(&ns, query, id)
    if err != nil {
        log.Printf("[ERROR] GetNoticeScheduleByID DB 에러: %v", err)
        return nil, err // (ErrNoRows 포함)
    }
    return &ns, nil
}

// CreateNoticeSchedule 은 새 공지 스케줄 row 를 INSERT 합니다.
func (s *Store) CreateNoticeSchedule(ns *NoticeSchedule) error {
    query := `
        INSERT INTO notice_schedules (
            notice_title, template_id, message_type, channel_group_id, 
            notice_start_de, notice_end_de, notice_time, 
            notice_interval, here_yn, channel_yn, 
            notice_contents, slackbot_id, created_id
        ) VALUES (
            :notice_title, :template_id, :message_type, :channel_group_id, 
            :notice_start_de, :notice_end_de, :notice_time, 
            :notice_interval, :here_yn, :channel_yn, 
            :notice_contents, :slackbot_id, :created_id
        )
    `
    _, err := s.db.NamedExec(query, ns)
    if err != nil {
        log.Printf("[ERROR] CreateNoticeSchedule DB 에러: %v", err)
        return err
    }
    return nil
}

// UpdateNoticeSchedule 은 ID 기준으로 공지 스케줄 전체 컬럼을 UPDATE 합니다.
func (s *Store) UpdateNoticeSchedule(ns *NoticeSchedule) error {
    query := `
        UPDATE notice_schedules
        SET
            notice_title = :notice_title,
            template_id = :template_id,
            message_type = :message_type, 
            channel_group_id = :channel_group_id,
            notice_start_de = :notice_start_de,
            notice_end_de = :notice_end_de,
            notice_time = :notice_time,
            notice_interval = :notice_interval,
            here_yn = :here_yn,
            channel_yn = :channel_yn,
            notice_contents = :notice_contents,
            slackbot_id = :slackbot_id
        WHERE
            id = :id
    `
    _, err := s.db.NamedExec(query, ns)
    if err != nil {
        log.Printf("[ERROR] UpdateNoticeSchedule DB 에러: %v", err)
        return err
    }
    return nil
}

// DeleteNoticeSchedule 은 ID 로 공지 스케줄을 DELETE 합니다.
func (s *Store) DeleteNoticeSchedule(id uint64) error {
    query := "DELETE FROM notice_schedules WHERE id = ?"
    _, err := s.db.Exec(query, id)
    if err != nil {
        log.Printf("[ERROR] DeleteNoticeSchedule DB 에러: %v", err)
        return err
    }
    return nil
}

// GetNoticesToRunNow는 스케줄러가 '지금' 발송해야 할 공지 목록을 반환합니다.
// 멱등성: 같은 schedule이 같은 분(HH:MM)에 이미 이력이 있으면 제외합니다.
func (s *Store) GetNoticesToRunNow() ([]NoticeSchedule, error) {
    var notices []NoticeSchedule

    // (DBA 님) 이 쿼리가 스케줄러의 핵심입니다.
    // 1. 날짜가 유효하고 (시작일 <= 오늘 <= 종료일)
    // 2. 시간이 유효하고 (공지 시간(HH:MM) == 현재 시간(HH:MM))
    // 3. 간격(daily/N-day) 조건이 맞고
    // 4. 같은 분(HH:MM)에 이미 발송한 이력이 없을 것 (중복 발송 방지)
    query := `
        SELECT
            ns.id, ns.notice_title, ns.template_id, ns.message_type, ns.channel_group_id,
            ns.notice_start_de, ns.notice_end_de, ns.notice_time,
            ns.notice_interval, ns.here_yn, ns.channel_yn,
            ns.notice_contents, ns.slackbot_id,
            ns.created_id, ns.created_at, ns.updated_at
        FROM
            notice_schedules AS ns
        WHERE
            -- 1. 날짜 범위 확인 (인덱스 'idx_notice_schedules_01' 활용)
            (CURDATE() BETWEEN ns.notice_start_de AND ns.notice_end_de)
        AND
            -- 2. 시간(분) 확인 (예: "09:30" == "09:30")
            (TIME_FORMAT(ns.notice_time, '%H:%i') = TIME_FORMAT(NOW(), '%H:%i'))
        AND
            -- 3. (수정) 간격 확인: (오늘 - 시작일) % 간격 == 0
            -- (CAST로 varchar '3'을 숫자 3으로 변환. 0이나 문자로 인한 오류 방지)
            (
                CAST(ns.notice_interval AS UNSIGNED) > 0
            AND
                DATEDIFF(CURDATE(), ns.notice_start_de) % CAST(ns.notice_interval AS UNSIGNED) = 0
            )
        AND
            -- 4. 멱등성: 동일 분(HH:MM) 이력이 이미 있으면 제외
            NOT EXISTS (
                SELECT 1 FROM notice_history nh
                WHERE nh.notice_schedule_id = ns.id
                  AND DATE(nh.created_at) = CURDATE()
                  AND TIME_FORMAT(nh.created_at, '%H:%i') = TIME_FORMAT(NOW(), '%H:%i')
            )
    `
    
    err := s.db.Select(&notices, query)
    if err != nil {
        // (참고: 'sql.ErrNoRows'는 Select에서 에러가 아님. 빈 슬라이스 반환)
        log.Printf("[ERROR] [Scheduler] GetNoticesToRunNow DB 에러: %v", err)
        return nil, err
    }
    
    return notices, nil
}

// CreateNoticeHistoryChannel 은 채널 단위로 1행씩 발송 이력을 기록합니다.
// status 는 'SUCCESS' 또는 'FAILED', errorMsg 는 실패 시에만 비-NULL.
func (s *Store) CreateNoticeHistoryChannel(
    scheduleID uint64,
    channelID, channelName, contents, status string,
    errorMsg *string,
) error {
    query := `
        INSERT INTO notice_history (
            notice_schedule_id, channel_id, channel_name,
            hist_status, error_message, send_contents
        ) VALUES (?, ?, ?, ?, ?, ?)
    `
    _, err := s.db.Exec(query, scheduleID, channelID, channelName, status, errorMsg, contents)
    if err != nil {
        log.Printf("[ERROR] CreateNoticeHistoryChannel DB 에러 (ScheduleID: %d, channel: %s): %v",
            scheduleID, channelID, err)
        return err
    }
    return nil
}

// --- [!!] 신규 함수 추가 (이력 조회를 위함) [!!] ---

// GetNoticeHistories 는 특정 공지 스케줄의 발송 이력을 (기간 필터 포함) 조회합니다.
// 채널 단위 row 모델로 마이그레이션됨. 기존 row(channel_id NULL) 도 함께 반환.
func (s *Store) GetNoticeHistories(noticeID uint64, startDate string, endDate string) ([]NoticeHistory, error) {
    var histories []NoticeHistory

    query := `
        SELECT
            id, notice_schedule_id,
            channel_id, channel_name, hist_status, error_message,
            send_contents, send_channel_ids, created_at
        FROM notice_history
        WHERE notice_schedule_id = ?
    `
    args := []interface{}{noticeID}

    if startDate != "" {
        query += " AND created_at >= ? "
        args = append(args, startDate)
    }
    if endDate != "" {
        query += " AND created_at <= ? "
        args = append(args, endDate+" 23:59:59")
    }
    query += " ORDER BY created_at DESC, id DESC "

    if err := s.db.Select(&histories, query, args...); err != nil {
        log.Printf("[ERROR] GetNoticeHistories DB 에러 (ScheduleID: %d): %v", noticeID, err)
        return nil, err
    }
    return histories, nil
}