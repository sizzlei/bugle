package auth

import (
	"database/sql"
	"fmt"
	"log"
	"strings"

	"github.com/jmoiron/sqlx"
	_ "github.com/go-sql-driver/mysql"

	"harbinger/internal/secret"
)

// Store 는 'users' 테이블 입출력을 담당합니다 (DB 액세스 계층).
//
// otp_code(TOTP 비밀키)는 마스터 키로 암호화해 저장하고(secret.Seal), 읽을 때 복호화합니다(secret.Open).
type Store struct {
	db *sqlx.DB
}

// NewStore 는 Store 의 생성자입니다.
func NewStore(db *sqlx.DB) *Store {
	return &Store{db: db}
}

// CreateUser 는 신규 사용자 row 를 INSERT 합니다.
func (s *Store) CreateUser(user *User) error {
	query := `
		INSERT INTO users (
			user_name, email, organization, 
			privileges_type, verify_yn, otp_code 
		) VALUES (
			:user_name, :email, :organization, 
			:privileges_type, :verify_yn, :otp_code
		)`
	row := *user
	sealed, err := secret.SealPtr(user.OtpCode)
	if err != nil {
		log.Printf("[ERROR] CreateUser OTP 암호화 실패: %v", err)
		return err
	}
	row.OtpCode = sealed
	_, err = s.db.NamedExec(query, &row)
	if err != nil {
		log.Printf("[ERROR] CreateUser DB 에러: %v", err)
		return err
	}
	log.Printf("[INFO] 신규 사용자 DB 저장 성공: %s", user.Email)
	return nil
}

// userSelectColumns 는 사용자 1행 조회(단건) 시 공통으로 쓰이는 컬럼 셋입니다.
const userSelectColumns = `
		id, user_name, email, organization,
		otp_code, privileges_type, last_login_dt,
		verify_yn, use_yn, delete_yn, theme_pref,
		created_at, updated_by, updated_at`

// GetUserByEmail 은 이메일로 사용자 1행을 조회합니다.
// 존재하지 않으면 (nil, nil) 을 반환 — 호출자에서 nil 체크로 분기.
func (s *Store) GetUserByEmail(email string) (*User, error) {
	var user User
	query := `SELECT ` + userSelectColumns + ` FROM users WHERE email = ?`
	err := s.db.Get(&user, query, email)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		log.Printf("[ERROR] GetUserByEmail DB 에러: %v", err)
		return nil, err
	}
	if err := openOTP(&user); err != nil {
		log.Printf("[ERROR] GetUserByEmail OTP 복호화 실패 (id=%d): %v", user.ID, err)
		return nil, err
	}
	return &user, nil
}

// GetUserByID 는 ID 로 사용자 1행을 조회합니다.
// 존재하지 않으면 (nil, nil) 을 반환 — 권한 변경 / 비활성화 / 삭제가 대상 확인용으로 공유합니다.
func (s *Store) GetUserByID(userID uint64) (*User, error) {
	var user User
	query := `SELECT ` + userSelectColumns + ` FROM users WHERE id = ?`
	err := s.db.Get(&user, query, userID)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		log.Printf("[ERROR] GetUserByID DB 에러: %v", err)
		return nil, err
	}
	if err := openOTP(&user); err != nil {
		log.Printf("[ERROR] GetUserByID OTP 복호화 실패 (id=%d): %v", user.ID, err)
		return nil, err
	}
	return &user, nil
}

// IsUserActive 는 사용자가 존재하고 활성(use_yn=TRUE) 상태인지 반환합니다.
// AuthMiddleware 의 세션 재검증에서 매 요청이 아닌 주기적으로만 호출됩니다.
func (s *Store) IsUserActive(userID uint64) (bool, error) {
	var active bool
	err := s.db.Get(&active,
		`SELECT (use_yn = TRUE AND delete_yn = FALSE) FROM users WHERE id = ?`, userID)
	if err != nil {
		if err == sql.ErrNoRows {
			// row 자체가 사라진 경우(과거 수동 DML 등) — 비활성과 동일하게 취급.
			return false, nil
		}
		log.Printf("[ERROR] IsUserActive DB 에러: %v", err)
		return false, err
	}
	return active, nil
}

// UpdateUserThemePref 는 사용자의 테마 선호를 'light' / 'dark' 로 갱신합니다.
//
// (주의) MySQL 은 CLIENT_FOUND_ROWS 없이는 UPDATE 에서 '변경된' 행 수를 반환합니다.
// 즉 같은 값으로 UPDATE 하면 RowsAffected()==0 이 되므로 이를 "대상 없음" 으로
// 해석하면 안 됩니다. 대상 존재 확인은 호출자(서비스)가 GetUserByID 로 선행합니다.
func (s *Store) UpdateUserThemePref(userID uint64, theme string) error {
	if theme != "light" && theme != "dark" {
		return fmt.Errorf("유효하지 않은 테마 값입니다: %s", theme)
	}
	query := `UPDATE users SET theme_pref = ? WHERE id = ?`
	if _, err := s.db.Exec(query, theme, userID); err != nil {
		log.Printf("[ERROR] UpdateUserThemePref DB 에러: %v", err)
		return err
	}
	return nil
}

// UpdateUserOTP 는 OTP 비밀키와 마지막 로그인 시각을 갱신합니다.
// (OTP 등록 단계 마지막에만 호출 — 평소 로그인은 UpdateLastLogin)
// 시각은 DB NOW()(세션 time_zone = HARBINGER_TIMEZONE) — Go time.Now() 를 넘기면 드라이버가 DSN loc(UTC)로 바꿔 저장합니다.
func (s *Store) UpdateUserOTP(email string, otpSecret string) error {
	query := `
		UPDATE users
		SET
			otp_code = ?,
			last_login_dt = NOW()
		WHERE
			email = ?`
	sealed, err := secret.Seal(otpSecret)
	if err != nil {
		log.Printf("[ERROR] UpdateUserOTP OTP 암호화 실패: %v", err)
		return err
	}
	_, err = s.db.Exec(query, sealed, email)
	if err != nil {
		log.Printf("[ERROR] UpdateUserOTP DB 에러: %v", err)
		return err
	}
	log.Printf("[INFO] 사용자 OTP 코드 저장 성공: %s", email)
	return nil
}

// UpdateLastLogin 은 평소 로그인(OTP 인증 통과) 때 마지막 로그인 시각을 DB NOW()(HARBINGER_TIMEZONE) 로 갱신합니다.
// updated_at 은 updated_by 와 짝인 관리자 변경 시각이라 로그인으로 바뀌지 않게 그대로 둡니다
// (컬럼에 ON UPDATE CURRENT_TIMESTAMP 가 있어도 유지되도록 명시).
func (s *Store) UpdateLastLogin(userID uint64) error {
	query := `UPDATE users SET last_login_dt = NOW(), updated_at = updated_at WHERE id = ?`
	if _, err := s.db.Exec(query, userID); err != nil {
		log.Printf("[ERROR] UpdateLastLogin DB 에러: %v", err)
		return err
	}
	return nil
}

// --- 관리자 기능 ---

// GetPendingUsers 는 verify_yn=false 인 사용자 목록을 신청일 오름차순으로 반환합니다.
// 삭제(익명화)된 계정은 제외합니다 — 익명화 시 verify_yn 이 FALSE 가 되므로
// 걸러내지 않으면 삭제한 계정이 '승인 대기' 목록에 승인 버튼과 함께 되살아납니다.
func (s *Store) GetPendingUsers() ([]User, error) {
	var users []User
	query := `
		SELECT id, user_name, email, organization, created_at, verify_yn, use_yn, delete_yn
		FROM users
		WHERE verify_yn = FALSE AND delete_yn = FALSE
		ORDER BY created_at ASC
	`
	err := s.db.Select(&users, query)
	if err != nil {
		log.Printf("[ERROR] GetPendingUsers DB 에러: %v", err)
		return nil, err
	}
	return users, nil
}

// GetAllVerifiedUsers 는 verify_yn=true 인 사용자 목록을 반환합니다.
// 비활성(use_yn=false) 계정은 목록 아래로 내려가고, 삭제(익명화)된 계정은 제외합니다.
func (s *Store) GetAllVerifiedUsers() ([]User, error) {
	var users []User
	query := `
		SELECT id, user_name, email, organization, privileges_type, last_login_dt, verify_yn, use_yn, delete_yn
		FROM users
		WHERE verify_yn = TRUE AND delete_yn = FALSE
		ORDER BY use_yn DESC, last_login_dt DESC
	`
	err := s.db.Select(&users, query)
	if err != nil {
		log.Printf("[ERROR] GetAllVerifiedUsers DB 에러: %v", err)
		return nil, err
	}
	return users, nil
}

// ApproveUser 는 verify_yn 을 TRUE 로 변경합니다.
// (RowsAffected 를 "대상 없음" 판정에 쓰지 않는 이유는 UpdateUserThemePref 주석 참고)
func (s *Store) ApproveUser(userID uint64) error {
	query := `UPDATE users SET verify_yn = TRUE WHERE id = ?`
	if _, err := s.db.Exec(query, userID); err != nil {
		log.Printf("[ERROR] ApproveUser DB 에러: %v", err)
		return err
	}
	return nil
}

// UpdateUserPrivilege 는 사용자 권한을 'ADMIN' 또는 'USERS' 로 갱신합니다.
// (RowsAffected 를 "대상 없음" 판정에 쓰지 않는 이유는 UpdateUserThemePref 주석 참고)
func (s *Store) UpdateUserPrivilege(userID uint64, newRole string, actorID uint64) error {
	query := `UPDATE users SET privileges_type = ?, updated_by = ?, updated_at = NOW() WHERE id = ?`
	if _, err := s.db.Exec(query, newRole, actorID, userID); err != nil {
		log.Printf("[ERROR] UpdateUserPrivilege DB 에러: %v", err)
		return err
	}
	return nil
}

// SetUserActive 는 계정을 활성(use_yn=TRUE) / 비활성(use_yn=FALSE) 으로 전환합니다.
// 비활성 계정은 로그인이 차단되지만 row 와 소유 리소스는 그대로 보존됩니다.
func (s *Store) SetUserActive(userID uint64, active bool, actorID uint64) error {
	query := `UPDATE users SET use_yn = ?, updated_by = ?, updated_at = NOW() WHERE id = ?`
	if _, err := s.db.Exec(query, active, actorID, userID); err != nil {
		log.Printf("[ERROR] SetUserActive DB 에러: %v", err)
		return err
	}
	return nil
}

// AnonymizedUserName 은 익명화된 계정의 표시 이름입니다.
// 조회 쿼리의 COALESCE 폴백 문구와 동일하게 맞춰, 계정 row 가 남아있든 없든
// 화면에 같은 형태로 보이게 합니다.
const AnonymizedUserName = "(삭제된 사용자)"

// AnonymizeUser 는 사용자 계정을 '삭제' 처리합니다.
//
// row 를 DELETE 하지 않고 개인정보 컬럼을 NULL / 임의값으로 덮어씁니다.
//   - NULL 허용 컬럼(organization, otp_code, last_login_dt) → NULL
//   - NOT NULL 컬럼 → 개인정보가 아닌 임의값 (이름은 '(삭제된 사용자)',
//     이메일은 UNIQUE 제약을 지키면서 회수 불가한 예약 도메인 값)
//   - verify_yn / use_yn = FALSE, delete_yn = TRUE 로 재로그인·재승인 경로를 모두 차단
//
// row 를 남기는 이유: 공지/템플릿/봇/채널의 created_id 가 이 id 를 참조하므로,
// row 를 지우면 참조가 끊기고(물리 FK 가 있으면 1451 로 삭제 자체가 거부됨)
// 이력의 작성자 추적이 불가능해집니다. id 만 남기면 참조 무결성은 유지되고
// 개인정보는 실제로 사라집니다.
//
// 원래 이메일이 해제되므로 같은 사람이 나중에 다시 가입하는 것도 가능합니다.
// delete_yn = FALSE 조건으로 이미 익명화된 계정을 다시 덮어쓰지 않습니다.
func (s *Store) AnonymizeUser(userID uint64, actorID uint64) error {
	query := `
		UPDATE users
		SET
			user_name       = ?,
			email           = CONCAT('deleted_', id, '@harbinger.invalid'),
			organization    = NULL,
			otp_code        = NULL,
			last_login_dt   = NULL,
			privileges_type = 'USERS',
			theme_pref      = 'light',
			verify_yn       = FALSE,
			use_yn          = FALSE,
			delete_yn       = TRUE,
			updated_by      = ?,
			updated_at      = NOW()
		WHERE id = ? AND delete_yn = FALSE`
	if _, err := s.db.Exec(query, AnonymizedUserName, actorID, userID); err != nil {
		log.Printf("[ERROR] AnonymizeUser DB 에러: %v", err)
		return err
	}
	return nil
}

// ownerResourceTables 는 created_id 로 users.id 를 참조하는 테이블 목록입니다.
// (컨벤션상 created_by 가 표준이지만 harbinger 는 created_id 를 사용 중입니다)
//
// 사용자 삭제 가능 여부 판정을 위해 auth 패키지에서 타 도메인 테이블을 읽습니다.
// notice/template/slackbot/channel 패키지를 import 하면 순환 의존이 생기고,
// 각 패키지에 카운트 함수를 추가하면 5개 스토어에 같은 코드가 흩어지므로
// 읽기 전용 집계에 한해 이곳에 모아 둡니다.
// (사람이 읽는 라벨은 auth_service.go 의 describeResourceCount 가 담당합니다)
var ownerResourceTables = []string{
	"notice_schedules",
	"templates",
	"slackbot_config",
	"channel_groups",
	"channel_details",
	"channel_group_mapping",
}

// CountUserResources 는 특정 사용자가 소유한 리소스 건수를 테이블별로 집계합니다.
// 스칼라 서브쿼리 1회 왕복으로 처리합니다.
func (s *Store) CountUserResources(userID uint64) (UserResourceCount, error) {
	var cnt UserResourceCount
	query := `
		SELECT
			(SELECT COUNT(*) FROM notice_schedules      WHERE created_id = ?) AS notice_cnt,
			(SELECT COUNT(*) FROM templates             WHERE created_id = ?) AS template_cnt,
			(SELECT COUNT(*) FROM slackbot_config       WHERE created_id = ?) AS slackbot_cnt,
			(SELECT COUNT(*) FROM channel_groups        WHERE created_id = ?) AS channel_group_cnt,
			(SELECT COUNT(*) FROM channel_details       WHERE created_id = ?) AS channel_cnt,
			(SELECT COUNT(*) FROM channel_group_mapping WHERE created_id = ?) AS group_mapping_cnt
	`
	err := s.db.Get(&cnt, query, userID, userID, userID, userID, userID, userID)
	if err != nil {
		log.Printf("[ERROR] CountUserResources DB 에러: %v", err)
		return cnt, err
	}
	return cnt, nil
}

// CountResourcesByOwner 는 모든 사용자의 소유 리소스 건수를 한 번의 쿼리로 집계합니다.
// 관리자 화면에서 사용자별 건수 표시 / 삭제 버튼 활성 판정에 쓰이며 N+1 을 피합니다.
func (s *Store) CountResourcesByOwner() (map[uint64]int, error) {
	unions := make([]string, 0, len(ownerResourceTables))
	for _, table := range ownerResourceTables {
		unions = append(unions, "SELECT created_id, COUNT(*) AS cnt FROM "+table+" GROUP BY created_id")
	}
	query := `
		SELECT created_id, SUM(cnt) AS cnt
		FROM (` + strings.Join(unions, " UNION ALL ") + `) AS t
		GROUP BY created_id`

	rows, err := s.db.Query(query)
	if err != nil {
		log.Printf("[ERROR] CountResourcesByOwner DB 에러: %v", err)
		return nil, err
	}
	defer rows.Close()

	counts := make(map[uint64]int)
	for rows.Next() {
		var ownerID uint64
		var cnt int
		if err := rows.Scan(&ownerID, &cnt); err != nil {
			log.Printf("[ERROR] CountResourcesByOwner 스캔 에러: %v", err)
			return nil, err
		}
		counts[ownerID] = cnt
	}
	if err := rows.Err(); err != nil {
		log.Printf("[ERROR] CountResourcesByOwner rows 에러: %v", err)
		return nil, err
	}
	return counts, nil
}


// openOTP 는 조회한 사용자의 otp_code 를 복호화합니다(이관 전 평문은 그대로).
func openOTP(user *User) error {
	plain, err := secret.OpenPtr(user.OtpCode)
	if err != nil {
		return err
	}
	user.OtpCode = plain
	return nil
}
