package auth

import (
	"database/sql"
	"fmt"
	"log"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/jmoiron/sqlx"

	"bugle/internal/secret"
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
		verify_yn, use_yn, delete_yn, login_fail_count, locked_yn, lock_reason, inactive_base_dt, theme_pref,
		enroll_code, enroll_code_fail_count,
		(enroll_code IS NOT NULL AND enroll_code_expire_dt > NOW()) AS enroll_code_active,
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
// 시각은 DB NOW()(세션 time_zone = 서비스 시간대 설정) — Go time.Now() 를 넘기면 드라이버가 DSN loc(UTC)로 바꿔 저장합니다.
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

// UpdateLastLogin 은 평소 로그인(OTP 인증 통과) 때 마지막 로그인 시각을 DB NOW()(서비스 시간대) 로 갱신합니다.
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
		SELECT id, user_name, email, organization, privileges_type, last_login_dt, verify_yn, use_yn, delete_yn,
		       login_fail_count, locked_yn, lock_reason, (otp_code IS NOT NULL) AS otp_registered,
		       (enroll_code IS NOT NULL AND enroll_code_expire_dt > NOW()) AS enroll_code_active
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
	// 승인 시각부터 미사용 기간을 셉니다(가입만 하고 오래 기다린 신청이 승인 직후 잠기지 않게).
	query := `UPDATE users SET verify_yn = TRUE, inactive_base_dt = NOW() WHERE id = ?`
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
	// 다시 활성화하면 그 시각부터 미사용 기간을 셉니다.
	query := `UPDATE users SET use_yn = ?, inactive_base_dt = IF(?, NOW(), inactive_base_dt), updated_by = ?, updated_at = NOW() WHERE id = ?`
	if _, err := s.db.Exec(query, active, active, actorID, userID); err != nil {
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
			email           = CONCAT('deleted_', id, '@bugle.invalid'),
			organization    = NULL,
			otp_code        = NULL,
			last_login_dt   = NULL,
			login_fail_count = 0,
			locked_yn       = FALSE,
			enroll_code     = NULL,
			enroll_code_expire_dt = NULL,
			enroll_code_fail_count = 0,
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
// (컨벤션상 created_by 가 표준이지만 bugle 는 created_id 를 사용 중입니다)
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

// openOTP 는 조회한 사용자의 otp_code 를 복호화합니다(평문으로 저장된 값은 그대로).
func openOTP(user *User) error {
	plain, err := secret.OpenPtr(user.OtpCode)
	if err != nil {
		return err
	}
	user.OtpCode = plain
	return nil
}

// CountActiveByEmail 은 삭제되지 않은 같은 이메일 계정 수입니다(users.email 에 UNIQUE 가 없어 가입 시 확인).
func (s *Store) CountActiveByEmail(email string) (int, error) {
	var n int
	err := s.db.Get(&n, `SELECT COUNT(*) FROM users WHERE email = ? AND delete_yn = FALSE`, email)
	return n, err
}

// RecordLoginFailure 는 연속 실패 횟수를 1 올리고, maxFailures 에 닿으면 잠급니다.
// 잠겼는지(이번에 잠겼거나 이미 잠긴 상태)를 돌려줍니다.
// MySQL UPDATE 는 SET 을 왼쪽부터 평가하므로 locked_yn 을 먼저 계산합니다.
func (s *Store) RecordLoginFailure(userID uint64, maxFailures int) (bool, error) {
	_, err := s.db.Exec(`
		UPDATE users
		SET locked_yn = IF(login_fail_count + 1 >= ?, TRUE, locked_yn),
		    lock_reason = IF(login_fail_count + 1 >= ?, 'FAILURES', lock_reason),
		    login_fail_count = login_fail_count + 1,
		    updated_at = updated_at
		WHERE id = ?`, maxFailures, maxFailures, userID)
	if err != nil {
		log.Printf("[ERROR] RecordLoginFailure DB 에러: %v", err)
		return false, err
	}
	var locked bool
	if err := s.db.Get(&locked, `SELECT locked_yn FROM users WHERE id = ?`, userID); err != nil {
		return false, err
	}
	return locked, nil
}

// ResetLoginFailures 는 로그인 성공 시 연속 실패 횟수를 0 으로 되돌립니다.
func (s *Store) ResetLoginFailures(userID uint64) error {
	_, err := s.db.Exec(`UPDATE users SET login_fail_count = 0, updated_at = updated_at WHERE id = ? AND login_fail_count <> 0`, userID)
	return err
}

// UnlockUser 는 잠금을 풀고 실패 횟수를 0 으로 되돌립니다(관리자).
func (s *Store) UnlockUser(userID, actorID uint64) error {
	// 해제 시각부터 미사용 기간을 다시 셉니다(미사용으로 잠긴 계정이 다음 점검에서 바로 다시 잠기지 않게).
	_, err := s.db.Exec(`UPDATE users SET locked_yn = FALSE, lock_reason = NULL, login_fail_count = 0, inactive_base_dt = NOW(),
		updated_by = ?, updated_at = NOW() WHERE id = ?`, actorID, userID)
	return err
}

// ResetUserOTP 는 OTP 를 지우고 잠금을 풀며 새 등록 코드(해시)를 넣습니다(관리자).
// 다음 로그인에 등록 코드(또는 Slack 인증 코드)로 본인 확인 후 OTP 를 다시 등록합니다.
func (s *Store) ResetUserOTP(userID, actorID uint64, codeHash string, ttl time.Duration) error {
	_, err := s.db.Exec(`UPDATE users SET otp_code = NULL, locked_yn = FALSE, lock_reason = NULL, login_fail_count = 0, inactive_base_dt = NOW(),
		enroll_code = ?, enroll_code_expire_dt = DATE_ADD(NOW(), INTERVAL ? SECOND), enroll_code_fail_count = 0,
		updated_by = ?, updated_at = NOW() WHERE id = ?`, codeHash, int64(ttl.Seconds()), actorID, userID)
	return err
}

// SetEnrollCode 는 OTP 미등록 계정에 등록 코드(해시)를 발급 · 재발급합니다. 이전 코드는 덮어써 무효가 됩니다.
func (s *Store) SetEnrollCode(userID, actorID uint64, codeHash string, ttl time.Duration) error {
	_, err := s.db.Exec(`UPDATE users SET enroll_code = ?, enroll_code_expire_dt = DATE_ADD(NOW(), INTERVAL ? SECOND),
		enroll_code_fail_count = 0, updated_by = ?, updated_at = NOW() WHERE id = ? AND otp_code IS NULL`,
		codeHash, int64(ttl.Seconds()), actorID, userID)
	return err
}

// ConsumeEnrollCode 는 본인 확인이 끝난 등록 코드를 지웁니다(1회용).
func (s *Store) ConsumeEnrollCode(userID uint64) error {
	_, err := s.db.Exec(`UPDATE users SET enroll_code = NULL, enroll_code_expire_dt = NULL, enroll_code_fail_count = 0,
		updated_at = updated_at WHERE id = ?`, userID)
	return err
}

// RecordEnrollCodeFailure 는 등록 코드 실패를 1 올리고, max 에 닿으면 코드를 즉시 만료시킵니다(해시는 남겨 재발급 전까지 등록 불가).
func (s *Store) RecordEnrollCodeFailure(userID uint64, max int) (invalidated bool, err error) {
	if _, err = s.db.Exec(`UPDATE users SET
		enroll_code_expire_dt = IF(enroll_code_fail_count + 1 >= ?, NOW(), enroll_code_expire_dt),
		enroll_code_fail_count = enroll_code_fail_count + 1, updated_at = updated_at
		WHERE id = ? AND enroll_code IS NOT NULL`, max, userID); err != nil {
		return false, err
	}
	var n int
	if err = s.db.Get(&n, `SELECT enroll_code_fail_count FROM users WHERE id = ?`, userID); err != nil {
		return false, err
	}
	return n >= max, nil
}

// --- 미사용 계정 잠금 · 승인 대기 자동 만료 ---

// LockReasonFailures · LockReasonInactive 는 users.lock_reason 값입니다.
const (
	LockReasonFailures = "FAILURES"
	LockReasonInactive = "INACTIVE"
)

// inactiveBaseExpr 는 미사용 기간을 세는 기준 시각입니다 — 마지막 로그인 · 승인 · 잠금 해제 · 재활성 중 가장 늦은 것.
// 한 번도 로그인하지 않은 계정은 가입(생성) 시각부터 셉니다.
const inactiveBaseExpr = `GREATEST(created_at, COALESCE(last_login_dt, created_at), COALESCE(inactive_base_dt, created_at))`

// inactiveTarget 은 미사용 잠금 대상 조건입니다(승인 · 활성 · 미삭제 · 미잠김, 제외 ID 아님).
const inactiveTarget = `verify_yn = TRUE AND use_yn = TRUE AND delete_yn = FALSE AND locked_yn = FALSE AND id <> ?
	AND ` + inactiveBaseExpr + ` < DATE_SUB(NOW(), INTERVAL ? DAY)`

// AccountRef 는 자동 조치 대상 계정의 ID · 이메일입니다(감사 로그용).
type AccountRef struct {
	ID    uint64 `db:"id"`
	Email string `db:"email"`
}

// LockIfInactive 는 계정이 days 일 넘게 쓰이지 않았으면 잠그고, 이번에 잠갔는지 돌려줍니다.
// excludeID(초기 관리자)는 잠그지 않습니다. 조건을 UPDATE 안에서 다시 확인하므로 여러 인스턴스가 동시에 불러도 한 번만 잠급니다.
func (s *Store) LockIfInactive(userID uint64, days int, excludeID uint64) (bool, error) {
	res, err := s.db.Exec(`UPDATE users SET locked_yn = TRUE, lock_reason = ?, updated_at = updated_at
		WHERE id = ? AND `+inactiveTarget, LockReasonInactive, userID, excludeID, days)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// InactiveAccounts 는 미사용 잠금 대상 계정 목록입니다.
func (s *Store) InactiveAccounts(days int, excludeID uint64) ([]AccountRef, error) {
	var out []AccountRef
	err := s.db.Select(&out, `SELECT id, email FROM users WHERE `+inactiveTarget+` ORDER BY id`, excludeID, days)
	return out, err
}

// pendingTarget 은 승인 대기 자동 만료 대상 조건입니다(미승인 · 활성 · 미삭제, 가입 후 days 일 경과).
const pendingTarget = `verify_yn = FALSE AND use_yn = TRUE AND delete_yn = FALSE AND created_at < DATE_SUB(NOW(), INTERVAL ? DAY)`

// ExpiredPendingAccounts 는 승인 대기 자동 만료 대상 목록입니다.
func (s *Store) ExpiredPendingAccounts(days int) ([]AccountRef, error) {
	var out []AccountRef
	err := s.db.Select(&out, `SELECT id, email FROM users WHERE `+pendingTarget+` ORDER BY id`, days)
	return out, err
}

// ExpirePending 은 승인 대기 신청을 비활성화하고, 이번에 바꿨는지 돌려줍니다.
func (s *Store) ExpirePending(userID uint64, days int) (bool, error) {
	res, err := s.db.Exec(`UPDATE users SET use_yn = FALSE, updated_at = updated_at WHERE id = ? AND `+pendingTarget, userID, days)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}
