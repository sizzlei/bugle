package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors" // (errors.Is / ErrNoChange 정의를 위해 임포트)
	"fmt"
	"image/png"
	"log"
	"math/big"
	"strings"
	"sync/atomic"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
	"github.com/slack-go/slack" // (가입 시 Slack 이메일 검증)

	"bugle/internal/audit"
	"bugle/internal/policy"
	"bugle/internal/runtimeenv"
	"bugle/internal/safegroup" // (병렬 조회 — 고루틴 패닉을 에러로)
	"bugle/internal/slackbot"
)

// LoginStatus 는 CheckLoginStatus 가 반환하는 로그인 분기 상태입니다.
// 핸들러는 이 값에 따라 폼 에러 / OTP 등록 / OTP 인증 페이지로 분기합니다.
type LoginStatus int

const (
	StatusUserNotFound        LoginStatus = iota // 등록되지 않은 이메일
	StatusPendingVerification                    // 관리자 승인 대기 (자동승인 도입 후엔 거의 발생 X)
	StatusRequiresOtpSetup                       // 최초 로그인 — OTP 등록 화면으로
	StatusRequiresOtp                            // 일반 로그인 — OTP 인증 화면으로
	StatusDeactivated                            // 관리자가 비활성화한 계정 — 로그인 차단
	StatusLocked                                 // 연속 OTP 실패로 잠긴 계정 — 관리자 해제 전까지 차단
)

// errRegisterFailed 는 내부 오류 상세를 숨긴 가입 실패 문구입니다.
var errRegisterFailed = errors.New("가입 처리 중 오류가 발생했습니다. 잠시 후 다시 시도해 주세요.")

// ErrNoChange 는 요청한 상태가 이미 적용되어 있어 바꿀 것이 없음을 뜻합니다.
// 실패가 아니므로 핸들러는 에러가 아닌 안내 메시지로 처리합니다.
var ErrNoChange = errors.New("변경할 내용이 없습니다")

// SystemBotID 는 가입 시 Slack 워크스페이스 이메일 검증에 쓰는 시스템 봇의 ID 입니다.
// slackbot_config(id=1) 행이 항상 존재한다고 가정합니다.
const SystemBotID uint64 = 1

// slackLookupTimeout 은 가입 시 Slack 이메일 조회의 대기 상한입니다.
// slack.New 의 HTTP 클라이언트에는 타임아웃이 없어, 없으면 Slack 이 응답하지 않을 때 가입 요청이 끝없이 멈춥니다.
const slackLookupTimeout = 8 * time.Second

// errSlackUserNotFound 는 Slack 워크스페이스에 그 이메일의 사용자가 없음을 뜻합니다.
// 타임아웃 · 토큰 오류 같은 조회 실패와 구분하려고 둡니다.
var errSlackUserNotFound = errors.New("slack 워크스페이스에 없는 이메일")

// lookupSlackMemberID 는 이메일로 Slack 회원 ID 를 조회합니다.
// 사용자가 없으면 errSlackUserNotFound, 그 밖의 실패(타임아웃 · 토큰 · rate limit · 네트워크)는 원래 에러를 돌려줍니다.
func lookupSlackMemberID(ctx context.Context, client *slack.Client, email string) (string, error) {
	user, err := client.GetUserByEmailContext(ctx, email)
	if err != nil {
		var slackErr slack.SlackErrorResponse
		if errors.As(err, &slackErr) && slackErr.Err == "users_not_found" {
			return "", errSlackUserNotFound
		}
		return "", err
	}
	if user == nil || user.ID == "" {
		return "", errSlackUserNotFound
	}
	return user.ID, nil
}

// Service 는 인증 비즈니스 로직 (가입/로그인/OTP/관리자) 을 담당합니다.
// 가입 시 Slack 워크스페이스 이메일 검증을 위해 slackbotStore 도 의존합니다.
type Service struct {
	store         *Store
	slackbotStore *slackbot.Store
	// superAdminID 는 미사용 잠금에서 제외할 초기 관리자 ID 입니다(0 이면 제외 없음).
	superAdminID atomic.Uint64
	// audit 는 자동 조치(미사용 잠금 · 승인 대기 만료)를 남길 감사 로그입니다(없으면 남기지 않음).
	audit *audit.Store
}

// NewService 는 Service 의 생성자입니다.
func NewService(store *Store, slackbotStore *slackbot.Store) *Service {
	return &Service{
		store:         store,
		slackbotStore: slackbotStore,
	}
}

// RegisterRequest 는 핸들러가 폼에서 받아 서비스로 넘기는 회원가입 입력입니다.
type RegisterRequest struct {
	UserName     string
	Email        string
	Organization string
}

// RegisterUser 는 회원가입을 처리하고, 가입 즉시 활성화(자동 승인)됐는지 돌려줍니다.
//
// Slack 본인 확인 설정(slack_verify)이 켜져 있으면(기본):
//  1. 시스템 봇 토큰으로 Slack 워크스페이스에 해당 이메일이 있는지 검증
//  2. verify_yn=true (자동승인) 로 users INSERT
//     정책: Slack 이메일 검증 통과 = 신원 보장 → 별도 관리자 승인 단계 없음.
//
// 꺼져 있으면 (로컬 개발 · Slack 미연동 환경):
//   - Slack 조회 없이 verify_yn=false 로 INSERT → 관리자가 /admin/users 에서 승인해야 로그인 가능.
func (s *Service) RegisterUser(req RegisterRequest) (approved bool, err error) {
	approved = runtimeenv.SlackVerify()

	if n, err := s.store.CountActiveByEmail(req.Email); err != nil {
		log.Printf("[ERROR] RegisterUser 이메일 중복 확인 실패: %v", err)
		return false, errRegisterFailed
	} else if n > 0 {
		return false, fmt.Errorf("이미 가입된 이메일입니다. 로그인하거나 관리자에게 문의하세요.")
	}

	if approved {
		if err := s.verifySlackMember(req.Email); err != nil {
			return false, err
		}
	} else {
		log.Printf("[INFO] RegisterUser: Slack 본인 확인 꺼짐 — 관리자 승인 대기로 가입: %s", req.Email)
	}

	newUser := &User{
		UserName:       req.UserName,
		Email:          req.Email,
		PrivilegesType: "USERS",
		VerifyYn:       approved,
	}
	if req.Organization != "" {
		newUser.Organization = &req.Organization
	}

	if err := s.store.CreateUser(newUser); err != nil {
		log.Printf("[ERROR] RegisterUser 서비스 에러: %v", err)
		return false, errRegisterFailed // DB 오류 문구를 화면에 내보내지 않습니다
	}
	return approved, nil
}

// verifySlackMember 는 시스템 봇(id=1) 토큰으로 Slack 워크스페이스에 이메일이 있는지 확인합니다.
// (핸들러가 "가입 실패: " 를 앞에 붙이므로 여기 문구에는 넣지 않습니다)
func (s *Service) verifySlackMember(email string) error {
	botToken, err := s.slackbotStore.GetBotTokenByID(SystemBotID)
	if err != nil {
		log.Printf("[ERROR] RegisterUser: 시스템 봇(ID: %d) 토큰 조회 실패: %v", SystemBotID, err)
		return fmt.Errorf("시스템 봇 설정 오류로 가입을 진행할 수 없습니다.")
	}

	ctx, cancel := context.WithTimeout(context.Background(), slackLookupTimeout)
	defer cancel()
	memberID, err := lookupSlackMemberID(ctx, slack.New(botToken), email)

	if errors.Is(err, errSlackUserNotFound) {
		log.Printf("[INFO] RegisterUser: Slack 이메일 검증 실패 (존재하지 않는 사용자): %s", email)
		return fmt.Errorf("해당 이메일(%s)은 Slack 워크스페이스에 존재하지 않습니다.", email)
	}
	if err != nil {
		log.Printf("[ERROR] RegisterUser: Slack 이메일 조회 실패 (%s): %v", email, err)
		return fmt.Errorf("Slack 이메일 확인에 실패했습니다. 잠시 후 다시 시도해 주세요.")
	}

	log.Printf("[INFO] RegisterUser: Slack 이메일 검증 성공: %s (Slack ID: %s)", email, memberID)
	return nil
}

// CheckLoginStatus 는 이메일로 사용자를 조회해 로그인 분기 상태(LoginStatus)를 결정합니다.
// 핸들러는 이 함수의 반환값에 따라 다음 단계 화면을 결정합니다.
func (s *Service) CheckLoginStatus(email string) (LoginStatus, *User, error) {
	// 1. Store를 통해 이메일로 사용자 조회
	user, err := s.store.GetUserByEmail(email)
	if err != nil {
		// (DB 자체 에러)
		log.Printf("[ERROR] CheckLoginStatus에서 DB 조회 실패: %v", err)
		return StatusUserNotFound, nil, err
	}

	// 2. (분기 1) 사용자가 존재하지 않음
	if user == nil {
		log.Printf("[INFO] 로그인 실패: 존재하지 않는 이메일 (%s)", email)
		return StatusUserNotFound, nil, nil
	}

	// 3. (분기 2) 삭제(익명화)된 계정 — 계정이 없는 것과 동일하게 취급.
	// 익명화 시 이메일이 예약 도메인 값으로 바뀌므로 실제로는 도달하지 않지만,
	// 존재 여부를 노출하지 않기 위한 명시적 가드입니다.
	if user.DeleteYn {
		log.Printf("[INFO] 로그인 실패: 삭제된 계정 (%s)", email)
		return StatusUserNotFound, nil, nil
	}

	// 4. (분기 3) 관리자가 비활성화한 계정 — 승인 여부보다 우선해 차단
	if !user.UseYn {
		log.Printf("[INFO] 로그인 거부: 비활성 계정 (%s)", email)
		return StatusDeactivated, user, nil
	}

	// 4-1. 연속 실패로 잠긴 계정
	if user.LockedYn {
		log.Printf("[INFO] 로그인 거부: 잠긴 계정 (%s)", email)
		return StatusLocked, user, nil
	}

	// 5. (분기 4) 사용자는 있으나, 관리자 승인 대기 중
	if !user.VerifyYn { // (VerifyYn == false)
		log.Printf("[INFO] 로그인 거부: 승인 대기 (%s)", email)
		return StatusPendingVerification, user, nil
	}

	// 5-1. 오래 쓰지 않은 계정 — 이번 로그인 시도에서 잠급니다(정기 점검보다 먼저 왔을 때)
	if s.lockIfInactive(user) {
		log.Printf("[INFO] 로그인 거부: 미사용 기간 초과로 잠금 (%s)", email)
		return StatusLocked, user, nil
	}

	// 6. (분기 5) 승인됨 & 최초 로그인 (OTP 등록 필요)
	if user.OtpCode == nil {
		log.Printf("[INFO] 로그인 시도: 최초 로그인 (OTP 등록 필요) (%s)", email)
		return StatusRequiresOtpSetup, user, nil
	}

	// 7. (분기 6) 승인됨 & 일반 로그인 (OTP 인증 필요)
	log.Printf("[INFO] 로그인 시도: 일반 로그인 (OTP 인증 필요) (%s)", email)
	return StatusRequiresOtp, user, nil
}

// GenerateOTP 는 OTP 등록 화면용으로 (1) Base32 비밀키, (2) Base64 PNG QR 이미지를 생성합니다.
// 비밀키는 검증 단계 통과 시까지 세션에 임시 보관됩니다.
func (s *Service) GenerateOTP(email string) (string, string, error) {
	key, err := totp.Generate(totp.GenerateOpts{
		Issuer:      "Bugle",
		AccountName: email,
	})
	if err != nil {
		log.Printf("[ERROR] TOTP Key 생성 실패: %v", err)
		return "", "", err
	}

	// 1. Base32 비밀 키 (DB/세션 저장용)
	secretKey := key.Secret() // 예: "JBSWY3DPEHPK3PXP"

	// 2. Base64 QR 이미지 (HTML <img> 태그용)
	var buf bytes.Buffer
	img, err := key.Image(200, 200)
	if err != nil {
		log.Printf("[ERROR] TOTP QR 이미지 생성 실패: %v", err)
		return "", "", err
	}
	png.Encode(&buf, img)
	qrImageBase64 := base64.StdEncoding.EncodeToString(buf.Bytes()) // 예: "iVBORw0KGgo..."

	// (반환 순서: 1. 비밀 키, 2. 이미지)
	return secretKey, qrImageBase64, nil
}

// ValidateOTP 는 6자리 TOTP 코드를 검증합니다.
// 서버-클라이언트 시간 불일치를 허용하기 위해 ±30초 (Skew=1) 의 오차를 인정합니다.
func (s *Service) ValidateOTP(passcode string, secretKey string) bool {
	// 'Skew: 1' 옵션은 1 * 30초 = 총 90초(과거 30, 현재 30, 미래 30)의
	// 시간 오차를 허용하여, 서버-클라이언트 간의 시간 불일치 문제를 해결합니다.
	opts := totp.ValidateOpts{
		Period:    30,                // 30초 주기
		Skew:      1,                 // 1 주기(30초)의 오차 허용
		Digits:    otp.DigitsSix,     // 6자리
		Algorithm: otp.AlgorithmSHA1, // 표준 알고리즘
	}

	valid, err := totp.ValidateCustom(passcode, secretKey, time.Now(), opts)
	if err != nil {
		// (중요) Base32 디코딩 실패 시 이 에러가 발생합니다.
		log.Printf("[WARN] OTP 검증 중 에러: %v", err)
		return false
	}

	return valid
}

// FinalizeOTPSetup 은 OTP 등록 단계의 마지막 — 검증 통과한 비밀키를 users.otp_code 에 영구 저장.
// 안전장치: pquerna/otp 의 기본 비밀키 길이(Base32 32자) 가 DB 컬럼에 들어가는지 길이를 점검.
// 컬럼이 짧으면 잘려서 저장되어 다음 로그인이 무한 실패하므로 사전에 명시적 에러로 알림.
func (s *Service) FinalizeOTPSetup(email string, secretKey string) error {
	if len(secretKey) > 64 {
		return fmt.Errorf("OTP 비밀키 길이가 비정상입니다 (%d자)", len(secretKey))
	}
	err := s.store.UpdateUserOTP(email, secretKey)
	if err != nil {
		return err
	}
	return nil
}

// AdminPageData 는 /admin/users 화면에 전달되는 데이터 묶음입니다.
type AdminPageData struct {
	PendingUsers   []User         // 승인 대기 사용자
	VerifiedUsers  []User         // 승인된 사용자
	ResourceCounts map[uint64]int // 사용자 ID → 소유 리소스 건수 (삭제 시 무엇이 남는지 안내용)
}

// GetAdminPageData 는 관리자 페이지의 두 목록(승인 대기 / 승인됨) 을 errgroup 으로 병렬 조회합니다.
// 호출자가 ADMIN 이 아니면 에러 반환.
func (s *Service) GetAdminPageData(adminRole string) (*AdminPageData, error) {
	// 1. (권한 확인)
	if adminRole != policy.RoleAdmin {
		return nil, fmt.Errorf("권한 없음: 관리자만 이 데이터를 조회할 수 있습니다.")
	}

	var data AdminPageData
	var eg safegroup.Group

	// 고루틴 1: 승인 대기 사용자 조회
	eg.Go(func() error {
		users, err := s.store.GetPendingUsers()
		if err != nil {
			log.Printf("[ERROR] GetPendingUsers 서비스 에러: %v", err)
			return err
		}
		data.PendingUsers = users
		return nil
	})

	// 고루틴 2: 승인된 사용자 조회
	eg.Go(func() error {
		users, err := s.store.GetAllVerifiedUsers()
		if err != nil {
			log.Printf("[ERROR] GetAllVerifiedUsers 서비스 에러: %v", err)
			return err
		}
		data.VerifiedUsers = users
		return nil
	})

	// 고루틴 3: 사용자별 소유 리소스 건수 집계 (삭제 시 무엇이 남는지 안내용)
	eg.Go(func() error {
		counts, err := s.store.CountResourcesByOwner()
		if err != nil {
			log.Printf("[ERROR] CountResourcesByOwner 서비스 에러: %v", err)
			return err
		}
		data.ResourceCounts = counts
		return nil
	})

	// 모든 쿼리가 완료될 때까지 대기
	if err := eg.Wait(); err != nil {
		return nil, err
	}

	return &data, nil
}

// requireAdminTarget 은 관리자 사용자 조작(승인/권한변경/비활성화/삭제)의 공통 가드입니다.
//   - 호출자가 ADMIN 인지
//   - 대상 사용자가 실제로 존재하는지
//   - 대상이 본인이 아닌지 — 본인 조작을 막아 마지막 ADMIN 이 스스로 잠기는 사고를 방지
//
// 통과하면 대상 사용자를 반환합니다.
func (s *Service) requireAdminTarget(adminRole string, actorID, targetID uint64, action string) (*User, error) {
	if adminRole != policy.RoleAdmin {
		return nil, fmt.Errorf("권한 없음: %s는 관리자(ADMIN)만 가능합니다.", action)
	}
	if actorID == targetID {
		return nil, fmt.Errorf("본인 계정은 %s할 수 없습니다. 다른 관리자에게 요청하세요.", action)
	}

	target, err := s.store.GetUserByID(targetID)
	if err != nil {
		return nil, err
	}
	if target == nil {
		return nil, fmt.Errorf("사용자(ID: %d)를 찾을 수 없습니다.", targetID)
	}
	// 삭제(익명화)된 계정은 목록에서 숨겨지지만, 직접 만든 요청으로 재승인·재활성화되는
	// 것을 막기 위해 여기서도 차단합니다.
	if target.DeleteYn {
		return nil, fmt.Errorf("사용자(ID: %d)는 이미 삭제된 계정입니다.", targetID)
	}
	return target, nil
}

// ApproveUser 는 관리자가 특정 사용자(verify_yn=false)를 활성화하는 함수.
// 자동승인 정책 도입 후엔 거의 호출되지 않지만 레거시 사용자 처리용.
func (s *Service) ApproveUser(adminRole string, actorID, userIDToApprove uint64) error {
	target, err := s.requireAdminTarget(adminRole, actorID, userIDToApprove, "사용자 승인")
	if err != nil {
		return err
	}
	if target.VerifyYn {
		return fmt.Errorf("사용자(%s)는 이미 승인된 상태입니다: %w", target.Email, ErrNoChange)
	}
	return s.store.ApproveUser(userIDToApprove)
}

// ChangeUserPrivilege 는 관리자가 다른 사용자의 권한을 ADMIN/USERS 로 변경합니다.
//
// 이미 같은 권한이면 UPDATE 없이 ErrNoChange 를 반환합니다.
// (MySQL 은 같은 값 UPDATE 시 RowsAffected()==0 을 주므로, 예전처럼 이를
// "대상 없음" 으로 해석하면 정상 조작에서도 "사용자를 찾을 수 없습니다" 가 떴습니다)
func (s *Service) ChangeUserPrivilege(adminRole string, actorID, userIDToChange uint64, newRole string) error {
	if newRole != policy.RoleAdmin && newRole != policy.RoleUser {
		return fmt.Errorf("유효하지 않은 권한입니다: %s", newRole)
	}

	target, err := s.requireAdminTarget(adminRole, actorID, userIDToChange, "권한 변경")
	if err != nil {
		return err
	}
	if target.PrivilegesType == newRole {
		return fmt.Errorf("사용자(%s)는 이미 %s 권한입니다: %w", target.Email, newRole, ErrNoChange)
	}

	return s.store.UpdateUserPrivilege(userIDToChange, newRole, actorID)
}

// SetUserActive 는 계정을 비활성화(active=false) 또는 재활성화(active=true) 합니다.
//
// 비활성화는 로그인만 차단하며 사용자 row 와 소유 리소스(공지/템플릿/봇/채널)는
// 그대로 보존됩니다. 등록된 공지는 스케줄에 따라 계속 발송됩니다 (정책상 의도된 동작).
func (s *Service) SetUserActive(adminRole string, actorID, targetID uint64, active bool) error {
	action := "비활성화"
	if active {
		action = "활성화"
	}

	target, err := s.requireAdminTarget(adminRole, actorID, targetID, action)
	if err != nil {
		return err
	}
	if target.UseYn == active {
		state := "비활성"
		if active {
			state = "활성"
		}
		return fmt.Errorf("사용자(%s)는 이미 %s 상태입니다: %w", target.Email, state, ErrNoChange)
	}

	return s.store.SetUserActive(targetID, active, actorID)
}

// DeleteUser 는 사용자 계정을 삭제합니다. 다음 조건을 만족해야 합니다.
//   - 본인이 아님 (requireAdminTarget)
//   - 이미 비활성(use_yn=false) 상태 — 실수로 활성 계정을 지우는 것을 막는 2단 절차
//
// 구현은 row DELETE 가 아니라 **익명화**(Store.AnonymizeUser)입니다.
// 개인정보(이름/이메일/조직/OTP 비밀키/최근 로그인)는 NULL 또는 임의값으로 덮어써
// 실제로 사라지지만, id row 는 남겨 공지·템플릿·봇·채널의 created_id 참조를
// 유지합니다. 물리 삭제였다면 참조가 끊기고(FK 가 있으면 1451 로 거부) 작성자
// 추적도 불가능해집니다.
//
// 소유 리소스는 삭제를 막지 않습니다 — 그대로 보존되고 작성자만 '(삭제된 사용자)'
// 로 표시됩니다. 건수는 차단 사유가 아니라 관리자 안내용이므로 미리 집계해 반환합니다.
func (s *Service) DeleteUser(adminRole string, actorID, targetID uint64) (UserResourceCount, error) {
	var counts UserResourceCount

	target, err := s.requireAdminTarget(adminRole, actorID, targetID, "삭제")
	if err != nil {
		return counts, err
	}
	if target.UseYn {
		return counts, fmt.Errorf("사용자(%s)를 먼저 비활성화한 뒤 삭제할 수 있습니다.", target.Email)
	}

	// 익명화 후에는 소유자 식별이 어려워지므로 미리 조회합니다 (안내용, 차단용 아님).
	counts, err = s.store.CountUserResources(targetID)
	if err != nil {
		return counts, err
	}

	return counts, s.store.AnonymizeUser(targetID, actorID)
}

// describeResourceCount 는 0건이 아닌 리소스만 "공지 3건, 템플릿 1건" 형태로 나열합니다.
func describeResourceCount(c UserResourceCount) string {
	items := []struct {
		label string
		cnt   int
	}{
		{"공지", c.NoticeCnt},
		{"템플릿", c.TemplateCnt},
		{"슬랙봇", c.SlackbotCnt},
		{"채널 그룹", c.ChannelGroupCnt},
		{"채널", c.ChannelCnt},
		{"그룹-채널 매핑", c.GroupMappingCnt},
	}

	parts := make([]string, 0, len(items))
	for _, it := range items {
		if it.cnt > 0 {
			parts = append(parts, fmt.Sprintf("%s %d건", it.label, it.cnt))
		}
	}
	return strings.Join(parts, ", ")
}

// UpdateThemePref 는 본인 계정의 테마 선호를 갱신합니다.
// (핸들러가 Store 를 직접 호출하던 레이어 우회를 정리하기 위한 경유 메서드)
func (s *Service) UpdateThemePref(userID uint64, theme string) error {
	return s.store.UpdateUserThemePref(userID, theme)
}

// --- 로그인 실패 잠금 ---

// RecordLoginFailure 는 OTP 실패를 기록하고 잠겼는지 돌려줍니다(설정 login_max_failures 기준).
func (s *Service) RecordLoginFailure(userID uint64) (bool, error) {
	return s.store.RecordLoginFailure(userID, runtimeenv.LoginMaxFailures())
}

// RecordLoginSuccess 는 연속 실패 횟수를 0 으로 되돌리고 최근 로그인 시각을 남깁니다.
func (s *Service) RecordLoginSuccess(userID uint64) error {
	if err := s.store.ResetLoginFailures(userID); err != nil {
		return err
	}
	return s.store.UpdateLastLogin(userID)
}

// UnlockUser 는 잠긴 계정을 풉니다(관리자).
func (s *Service) UnlockUser(adminRole string, actorID, targetID uint64) (*User, error) {
	target, err := s.requireAdminTarget(adminRole, actorID, targetID, "잠금 해제")
	if err != nil {
		return nil, err
	}
	if !target.LockedYn && target.LoginFailCount == 0 {
		return target, fmt.Errorf("사용자(%s)는 잠겨 있지 않습니다: %w", target.Email, ErrNoChange)
	}
	return target, s.store.UnlockUser(targetID, actorID)
}

// ResetUserOTP 는 OTP 를 초기화하고 1회용 등록 코드를 발급합니다(관리자).
// 돌려주는 code 원문은 발급 화면에 한 번만 보여 주고 어디에도 저장하지 않습니다(DB 에는 해시).
func (s *Service) ResetUserOTP(adminRole string, actorID, targetID uint64) (*User, string, error) {
	target, err := s.requireAdminTarget(adminRole, actorID, targetID, "OTP 초기화")
	if err != nil {
		return nil, "", err
	}
	code, err := NewEnrollCode()
	if err != nil {
		return target, "", err
	}
	if err := s.store.ResetUserOTP(targetID, actorID, HashEnrollCode(target.Email, code), runtimeenv.EnrollCodeTTL()); err != nil {
		return target, "", err
	}
	return target, code, nil
}

// IssueEnrollCode 는 OTP 미등록 계정에 등록 코드를 발급 · 재발급합니다(이전 코드는 무효).
func (s *Service) IssueEnrollCode(adminRole string, actorID, targetID uint64) (*User, string, error) {
	target, err := s.requireAdminTarget(adminRole, actorID, targetID, "등록 코드 발급")
	if err != nil {
		return nil, "", err
	}
	if target.OtpCode != nil {
		return target, "", fmt.Errorf("사용자(%s)는 이미 OTP 를 등록했습니다. OTP 를 초기화하면 등록 코드가 함께 발급됩니다", target.Email)
	}
	if !target.UseYn || !target.VerifyYn {
		return target, "", fmt.Errorf("사용자(%s)는 활성 · 승인 상태가 아닙니다", target.Email)
	}
	code, err := NewEnrollCode()
	if err != nil {
		return target, "", err
	}
	if err := s.store.SetEnrollCode(targetID, actorID, HashEnrollCode(target.Email, code), runtimeenv.EnrollCodeTTL()); err != nil {
		return target, "", err
	}
	return target, code, nil
}

// NeedsIdentityCheck 는 OTP 미등록 계정이 QR 을 받기 전에 본인 확인을 거쳐야 하는지 봅니다.
//   - 관리자가 발급한 등록 코드가 있으면(OTP 초기화 · 재발급) 반드시 확인 — 만료 · 무효여도 확인 화면에서 재발급 안내
//   - Slack 본인 확인이 켜져 있으면 Slack DM 코드로 확인(가입이 Slack 확인으로 자동 승인되므로)
//   - 둘 다 아니면 가입을 관리자가 승인한 것이 본인 확인입니다(셀프 가입 · 최초 등록)
func (s *Service) NeedsIdentityCheck(user *User) bool {
	return user.EnrollCode != nil || runtimeenv.SlackVerify()
}

// VerifyEnrollCode 는 등록 코드를 확인합니다. 맞으면 코드를 지우고(1회용) nil.
// 틀리면 실패 횟수를 올리고, 기준을 넘으면 코드를 무효로 합니다(invalidated=true).
func (s *Service) VerifyEnrollCode(user *User, code string) (ok, invalidated bool, err error) {
	if user.EnrollCode == nil || !user.EnrollCodeActive {
		return false, true, nil
	}
	if subtle.ConstantTimeCompare([]byte(*user.EnrollCode), []byte(HashEnrollCode(user.Email, code))) == 1 {
		return true, false, s.store.ConsumeEnrollCode(user.ID)
	}
	invalidated, err = s.store.RecordEnrollCodeFailure(user.ID, runtimeenv.EnrollCodeMaxFailures())
	return false, invalidated, err
}

// ClearEnrollCode 는 Slack 인증 코드로 본인 확인을 마친 경우 남은 등록 코드를 지웁니다.
func (s *Service) ClearEnrollCode(userID uint64) error {
	return s.store.ConsumeEnrollCode(userID)
}

// enrollCodeAlphabet 은 등록 코드 문자(대문자 · 숫자, 헷갈리는 0 · O · 1 · I 제외)입니다.
const enrollCodeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// EnrollCodeLength 는 등록 코드 길이입니다(32^12 ≈ 2^60).
const EnrollCodeLength = 12

// NewEnrollCode 는 1회용 등록 코드를 만듭니다. 표시는 4자리씩 끊어 XXXX-XXXX-XXXX 입니다.
func NewEnrollCode() (string, error) {
	out := make([]byte, EnrollCodeLength)
	for i := range out {
		v, err := rand.Int(rand.Reader, big.NewInt(int64(len(enrollCodeAlphabet))))
		if err != nil {
			return "", err
		}
		out[i] = enrollCodeAlphabet[v.Int64()]
	}
	return string(out[0:4]) + "-" + string(out[4:8]) + "-" + string(out[8:12]), nil
}

// normalizeEnrollCode 는 입력의 공백 · 하이픈을 지우고 대문자로 바꿉니다.
func normalizeEnrollCode(code string) string {
	r := strings.NewReplacer("-", "", " ", "", "\t", "")
	return strings.ToUpper(r.Replace(strings.TrimSpace(code)))
}

// HashEnrollCode 는 등록 코드를 DB 에 저장할 해시(SHA-256 hex)로 바꿉니다. 이메일을 섞어 다른 계정 코드와 구분합니다.
func HashEnrollCode(email, code string) string {
	sum := sha256.Sum256([]byte("enroll:" + strings.ToLower(email) + ":" + normalizeEnrollCode(code)))
	return hex.EncodeToString(sum[:])
}

// --- OTP 등록 전 Slack 본인 확인 ---

// SlackCodeTTL 은 Slack DM 인증 코드 유효 시간입니다.
const SlackCodeTTL = 10 * time.Minute

// SlackCodeMaxAttempts 는 인증 코드 입력 허용 횟수입니다.
const SlackCodeMaxAttempts = 5

// SendSlackVerificationCode 는 6자리 인증 코드를 만들어 시스템 봇으로 그 이메일의 Slack 사용자에게 DM 을 보냅니다.
// 코드 원문은 돌려주지만 세션에는 해시만 저장합니다(HashCode).
func (s *Service) SendSlackVerificationCode(email string) (string, error) {
	code, err := randomDigits(6)
	if err != nil {
		return "", err
	}
	botToken, err := s.slackbotStore.GetBotTokenByID(SystemBotID)
	if err != nil {
		log.Printf("[ERROR] Slack 인증 코드: 시스템 봇(ID: %d) 토큰 조회 실패: %v", SystemBotID, err)
		return "", fmt.Errorf("시스템 봇이 설정되지 않았습니다")
	}
	ctx, cancel := context.WithTimeout(context.Background(), slackLookupTimeout)
	defer cancel()
	client := slack.New(botToken)
	memberID, err := lookupSlackMemberID(ctx, client, email)
	if err != nil {
		log.Printf("[WARN] Slack 인증 코드: 사용자 조회 실패 (%s): %v", email, err)
		return "", fmt.Errorf("Slack 사용자를 찾지 못했습니다")
	}
	conv, _, _, err := client.OpenConversationContext(ctx, &slack.OpenConversationParameters{Users: []string{memberID}})
	if err != nil {
		log.Printf("[WARN] Slack 인증 코드: DM 열기 실패 (%s): %v", email, err)
		return "", fmt.Errorf("Slack DM 을 열지 못했습니다")
	}
	text := fmt.Sprintf("Bugle OTP 등록 인증 코드: *%s*\n%d분 안에 입력하세요. 직접 요청하지 않았다면 무시하고 관리자에게 알려 주세요.",
		code, int(SlackCodeTTL.Minutes()))
	if _, _, err := client.PostMessageContext(ctx, conv.ID, slack.MsgOptionText(text, false)); err != nil {
		log.Printf("[WARN] Slack 인증 코드: DM 발송 실패 (%s): %v", email, err)
		return "", fmt.Errorf("Slack DM 을 보내지 못했습니다")
	}
	return code, nil
}

// HashCode 는 인증 코드를 세션에 보관할 해시로 바꿉니다(이메일을 섞어 다른 계정 코드와 구분).
func HashCode(email, code string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(email) + ":" + strings.TrimSpace(code)))
	return hex.EncodeToString(sum[:])
}

// CodeMatches 는 입력 코드가 저장된 해시와 같은지 상수 시간으로 비교합니다.
func CodeMatches(storedHash, email, code string) bool {
	if storedHash == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(storedHash), []byte(HashCode(email, code))) == 1
}

func randomDigits(n int) (string, error) {
	const digits = "0123456789"
	out := make([]byte, n)
	for i := range out {
		v, err := rand.Int(rand.Reader, big.NewInt(10))
		if err != nil {
			return "", err
		}
		out[i] = digits[v.Int64()]
	}
	return string(out), nil
}
