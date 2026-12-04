package notice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/slack-go/slack"

	"bugle/internal/channel"
	"bugle/internal/policy"
	"bugle/internal/safegroup"
	"bugle/internal/slackbot"
	"bugle/internal/template"
)

// Slack API 호출 정책
const (
	slackCallTimeout = 8 * time.Second
	slackMaxAttempts = 3
)

// postMessageWithRetry 는 Slack PostMessage 를 timeout + 지수 백오프로 호출합니다.
// 429(rate-limit) 응답엔 Retry-After 를 존중합니다.
// 봇이 채널에 참여하지 않아 not_in_channel 이 떨어지면 conversations.join 으로
// 자동 입장한 뒤 1회 재시도합니다 (공개 채널 한정, 비공개 채널은 안내 메시지로 감쌈).
//
// 재시도는 "게시되지 않은 게 확실한" 경우(429 · not_in_channel · 연결 자체 실패)만 합니다.
// chat.postMessage 에는 중복 방지 키가 없어, 응답 시간 초과 · 5xx · internal_error 처럼
// Slack 이 이미 게시했을 수 있는 경우에 다시 보내면 같은 공지가 두 번 올라갑니다.
func postMessageWithRetry(parent context.Context, client *slack.Client, channelID string, opts ...slack.MsgOption) error {
	var lastErr error
	delay := 500 * time.Millisecond
	joinAttempted := false
	for attempt := 1; attempt <= slackMaxAttempts; attempt++ {
		ctx, cancel := context.WithTimeout(parent, slackCallTimeout)
		_, _, err := client.PostMessageContext(ctx, channelID, opts...)
		cancel()

		if err == nil {
			return nil
		}
		lastErr = err

		// not_in_channel: 봇이 채널에 없는 상태. 최초 1회 자동 입장 시도.
		if !joinAttempted && strings.Contains(err.Error(), "not_in_channel") {
			joinAttempted = true
			joinErr := joinChannelForBot(parent, client, channelID)
			if joinErr == nil {
				// 입장 성공 — 즉시 재시도 (백오프 없이)
				continue
			}
			// 입장 실패 시 사용자가 식별할 수 있도록 사유를 감싸서 반환
			lastErr = joinErr
			return lastErr
		}

		// rate-limit: Retry-After 만큼 대기 후 재시도
		var rateErr *slack.RateLimitedError
		if errors.As(err, &rateErr) && rateErr.RetryAfter > 0 {
			select {
			case <-time.After(rateErr.RetryAfter):
				continue
			case <-parent.Done():
				return parent.Err()
			}
		}

		// 게시 여부를 알 수 없는 에러는 다시 보내지 않음 (요청이 아예 가지 않은 경우만 아래 백오프 재시도)
		if !requestNeverSent(err) {
			if isTimeoutErr(err) {
				return fmt.Errorf("Slack 응답 시간 초과 — 게시됐을 수 있어 재시도하지 않았습니다. 채널을 확인해 주세요: %w", err)
			}
			return err
		}

		// 마지막 시도면 더 기다리지 않음
		if attempt == slackMaxAttempts {
			break
		}
		select {
		case <-time.After(delay):
		case <-parent.Done():
			return parent.Err()
		}
		delay *= 2
	}
	return lastErr
}

// requestNeverSent 는 요청이 Slack 에 아예 닿지 않은 에러(연결 · DNS 실패)인지 봅니다.
// 이때만 다시 보내도 중복 게시가 생기지 않습니다. (http 클라이언트의 *url.Error 안에 감싸져 있어도 찾음)
func requestNeverSent(err error) bool {
	var opErr *net.OpError
	return errors.As(err, &opErr) && opErr.Op == "dial"
}

// isTimeoutErr 는 응답을 기다리다 시간이 초과된 에러인지 봅니다 (요청은 이미 갔을 수 있음).
func isTimeoutErr(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

// joinChannelForBot 은 conversations.join 을 호출해 봇을 채널에 입장시킵니다.
// 공개 채널만 자동 입장 가능 — 비공개 채널/DM 은 method_not_supported_for_channel_type 으로 실패.
// 호출자가 사용자에게 안내할 수 있도록 케이스별로 명확한 한국어 메시지를 반환합니다.
func joinChannelForBot(parent context.Context, client *slack.Client, channelID string) error {
	ctx, cancel := context.WithTimeout(parent, slackCallTimeout)
	defer cancel()
	_, _, _, err := client.JoinConversationContext(ctx, channelID)
	if err == nil {
		return nil
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "method_not_supported_for_channel_type"):
		return fmt.Errorf("not_in_channel: 비공개 채널은 봇을 수동으로 초대해 주세요 (자동 입장 불가)")
	case strings.Contains(msg, "missing_scope"):
		return fmt.Errorf("not_in_channel: 채널 자동 입장 권한 부족 — Slack 앱에 channels:join 스코프를 추가하고 재인증하세요")
	case strings.Contains(msg, "channel_not_found"):
		return fmt.Errorf("not_in_channel: 채널을 찾을 수 없습니다 (채널 ID 확인 또는 비공개 채널인지 확인)")
	default:
		return fmt.Errorf("not_in_channel: 자동 입장 실패 — %v", err)
	}
}

// MySQL 'Duplicate entry' 에러 코드 (UNIQUE 제약 위반 식별용).
const ErrMySQLDuplicateEntry = 1062

// bulletListRe 는 표준 마크다운 글머리 리스트 라인을 식별합니다.
// 들여쓰기(\s*) + 마커(- / * / +) + 공백 + 내용.
var bulletListRe = regexp.MustCompile(`^(\s*)([-*+])\s+(.*)$`)

// convertMarkdownListsForSlack 은 본문의 표준 마크다운 글머리 리스트를
// Slack mrkdwn 에서 렌더되는 유니코드 글머리표로 치환합니다.
//   - `- 항목` / `* 항목` / `+ 항목`            → `• 항목`
//   - 들여쓰기 2칸 단위로 단계 산출 (level = indent/2)
//     · level 0           → `• 항목`
//     · level 1 (2~3칸)   → `    ◦ 항목`   (4칸 들여쓰기)
//     · level 2 (4~5칸)   → `        ◦ 항목` (8칸 들여쓰기)
//     · 그 이상은 단계당 4칸씩 추가
//   - `1. 항목` 등 숫자 리스트는 변환하지 않음 (Slack 에서 이미 자연스럽게 노출됨)
//
// 입력의 들여쓰기 폭(2칸)을 출력에서는 4칸으로 확장해 Slack 에서 하위 리스트가
// 시각적으로 명확히 구분되도록 합니다.
// 라인 단위 단순 정규식이므로 코드 블록 내부의 `- ` 라인도 변환됩니다.
func convertMarkdownListsForSlack(s string) string {
	if s == "" {
		return s
	}
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		m := bulletListRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		level := len(m[1]) / 2
		bullet := "•"
		if level >= 1 {
			bullet = "◦"
		}
		lines[i] = strings.Repeat(" ", level*4) + bullet + " " + m[3]
	}
	return strings.Join(lines, "\n")
}

// SlackMessageWrapper / SlackMentionBlock — 과거 attachment wrapper 호환을 위해 유지.
// 현재 발송 코드 경로에서는 사용되지 않음.
type SlackMessageWrapper struct {
	Color  string        `json:"Color"`
	Blocks []interface{} `json:"blocks"`
}
type SlackMentionBlock struct {
	Type string `json:"type"`
	Text struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"text"`
}

// parseBlocksFromJSON 은 사용자가 입력한 Block Kit JSON 배열 문자열을
// slack-go 의 []slack.Block 으로 변환합니다 (UnmarshalJSON 우회용 wrapping).
func parseBlocksFromJSON(jsonStr string) ([]slack.Block, error) {
	// 1. 입력된 JSON 배열([...])을 {"blocks": [...]} 형태의 객체로 감쌉니다.
	// 이렇게 하면 slack.Blocks 구조체의 커스텀 UnmarshalJSON 로직을 태울 수 있습니다.
	wrappedJSON := fmt.Sprintf(`{"blocks": %s}`, jsonStr)

	// 2. 파싱을 위한 임시 구조체 정의
	var container struct {
		Blocks slack.Blocks `json:"blocks"`
	}

	// 3. Unmarshal 실행 (slack-go가 내부적으로 type 필드를 보고 알맞은 Block 구조체로 변환해줍니다)
	if err := json.Unmarshal([]byte(wrappedJSON), &container); err != nil {
		return nil, fmt.Errorf("Block 파싱 실패: %v", err)
	}

	return container.Blocks.BlockSet, nil
}

// Service 는 공지 도메인의 비즈니스 로직 (CRUD / 메시지 조립 / Slack 발송 / 이력 기록) 을 담당합니다.
// 다른 패키지의 Store(채널/템플릿/봇) 을 의존성으로 가집니다.
type Service struct {
	store         *Store
	channelStore  *channel.Store
	templateStore *template.Store
	slackbotStore *slackbot.Store
}

// NewService 는 Service 의 생성자입니다.
func NewService(store *Store, cs *channel.Store, ts *template.Store, sbs *slackbot.Store) *Service {
	return &Service{
		store:         store,
		channelStore:  cs,
		templateStore: ts,
		slackbotStore: sbs,
	}
}

// CreatePageData 는 공지 등록/수정 폼 화면이 필요로 하는 보조 데이터 묶음입니다.
// (선택 가능한 채널 그룹·템플릿·봇 목록)
type CreatePageData struct {
	ChannelGroups []channel.ChannelGroup
	Templates     []template.Template
	Slackbots     []slackbot.SlackbotConfig
}

// GetCreatePageData 는 공지 폼 화면용 보조 데이터(채널 그룹/템플릿/봇)를 errgroup 으로 병렬 조회합니다.
// 라이브 미리보기를 위해 템플릿은 본문(template_contents) 포함 버전을 사용.
func (s *Service) GetCreatePageData() (*CreatePageData, error) {
	var data CreatePageData
	var eg safegroup.Group

	eg.Go(func() error {
		groups, err := s.channelStore.GetAllChannelGroups()
		if err != nil {
			return err
		}
		data.ChannelGroups = groups
		return nil
	})
	eg.Go(func() error {
		// 공지 폼은 라이브 미리보기를 위해 각 옵션에 template_contents 를 data-content 로 박아야 한다.
		// 따라서 목록용(GetAllTemplates)이 아닌 본문 포함 쿼리를 사용한다.
		templates, err := s.templateStore.GetAllTemplatesWithContents()
		if err != nil {
			return err
		}
		data.Templates = templates
		return nil
	})
	eg.Go(func() error {
		bots, err := s.slackbotStore.GetAllSlackbots()
		if err != nil {
			return err
		}
		data.Slackbots = bots
		return nil
	})

	if err := eg.Wait(); err != nil {
		log.Printf("[ERROR] GetCreatePageData 조회 실패: %v", err)
		return nil, err
	}
	return &data, nil
}

// NoticeContentForm 은 템플릿의 변수(<title>/<content>/<refer>)에 대응하는 사용자 입력 묶음.
type NoticeContentForm struct {
	ContentTitle string `form:"content_title"`
	ContentBody  string `form:"content_body"`
	ContentRefer string `form:"content_refer"`
}

// CreateNoticeRequest 는 공지 등록·수정 폼이 받는 모든 입력 필드를 모은 구조체입니다.
type CreateNoticeRequest struct {
	NoticeTitle    string `form:"notice_title"`
	TemplateID     uint64 `form:"template_id"`
	MessageType    string `form:"message_type"`
	ChannelGroupID uint64 `form:"channel_group_id"`
	NoticeStartDe  string `form:"notice_start_de"`
	NoticeEndDe    string `form:"notice_end_de"`
	NoticeTime     string `form:"notice_time"`
	NoticeInterval string `form:"notice_interval"`
	HereYn         bool   `form:"here_yn"`
	ChannelYn      bool   `form:"channel_yn"`
	SlackbotID     uint64 `form:"slackbot_id"`
	NoticeContentForm
}

// parseFormToModel 은 폼 입력을 NoticeSchedule DB 모델로 변환합니다.
// title/content/refer 은 JSON 으로 묶어 notice_contents 컬럼에 통째로 저장.
func (s *Service) parseFormToModel(req CreateNoticeRequest) (*NoticeSchedule, error) {
	contentMap := map[string]string{
		"title":   req.ContentTitle,
		"content": req.ContentBody,
		"refer":   req.ContentRefer,
	}
	contentJSON, err := json.Marshal(contentMap)
	if err != nil {
		return nil, fmt.Errorf("컨텐츠 JSON 생성 실패")
	}
	startDate, err1 := time.Parse("2006-01-02", req.NoticeStartDe)
	endDate, err2 := time.Parse("2006-01-02", req.NoticeEndDe)
	noticeTime := req.NoticeTime + ":00"
	if err1 != nil || err2 != nil {
		return nil, fmt.Errorf("날짜 형식이 잘못되었습니다 (YYYY-MM-DD).")
	}
	ns := &NoticeSchedule{
		NoticeTitle:    req.NoticeTitle,
		TemplateID:     req.TemplateID,
		MessageType:    req.MessageType,
		ChannelGroupID: req.ChannelGroupID,
		NoticeStartDe:  startDate,
		NoticeEndDe:    endDate,
		NoticeTime:     noticeTime,
		NoticeInterval: req.NoticeInterval,
		HereYn:         req.HereYn,
		ChannelYn:      req.ChannelYn,
		NoticeContents: string(contentJSON),
		SlackbotID:     req.SlackbotID,
	}
	return ns, nil
}

// CreateNotice 는 새 공지 스케줄을 INSERT 합니다. UNIQUE 제약 위반 시 친화적인 에러 메시지로 변환.
func (s *Service) CreateNotice(req CreateNoticeRequest, createdID uint64) error {
	ns, err := s.parseFormToModel(req)
	if err != nil {
		return err
	}
	ns.CreatedID = createdID
	err = s.store.CreateNoticeSchedule(ns)
	if err != nil {
		if mysqlErr, ok := err.(*mysql.MySQLError); ok {
			if mysqlErr.Number == ErrMySQLDuplicateEntry && strings.Contains(mysqlErr.Message, "udx_notice_schedules_01") {
				return fmt.Errorf("이미 존재하는 공지 제목입니다: %s", req.NoticeTitle)
			}
		}
		log.Printf("[ERROR] CreateNotice 서비스 에러: %v", err)
		return err
	}
	return nil
}

// ErrNoticeForbidden 은 본인 공지가 아닌 일반 사용자가 공지를 보려 할 때 돌려줍니다.
var ErrNoticeForbidden = errors.New("권한 없음: 자신이 등록한 공지만 볼 수 있습니다.")

// ErrNoticeEnded 는 종료일이 지난(발송이 끝난) 공지를 수정하려 할 때 돌려줍니다.
// 같은 내용으로 다시 보내려면 [재사용하기]로 새 공지를 만듭니다(GET /notices/new?from=ID).
var ErrNoticeEnded = errors.New("종료된 공지는 수정할 수 없습니다. [재사용하기]로 같은 내용의 새 공지를 만드세요.")

// canViewNotice 는 공지 목록과 같은 규칙 — 관리자는 모든 공지, 일반 사용자는 본인 공지만 — 으로 판정합니다.
func canViewNotice(ns *NoticeSchedule, userID uint64, userRole string) bool {
	return policy.IsAdmin(userRole) || ns.CreatedID == userID
}

// GetNoticeForViewer 는 공지 1건을 조회하고, 볼 수 있는 사용자일 때만 돌려줍니다 (수정 화면 · 발송 이력 · 테스트 발송).
// 볼 수 없으면 ErrNoticeForbidden. 공지가 없으면 저장 계층 에러(sql.ErrNoRows 포함)를 그대로 돌려줍니다.
func (s *Service) GetNoticeForViewer(id, userID uint64, userRole string) (*NoticeSchedule, error) {
	ns, err := s.store.GetNoticeScheduleByID(id)
	if err != nil {
		return nil, err
	}
	if !canViewNotice(ns, userID, userRole) {
		return nil, ErrNoticeForbidden
	}
	return ns, nil
}

// UpdateNotice 는 공지 스케줄을 UPDATE 하기 전 권한(소유자/ADMIN)을 검증합니다.
func (s *Service) UpdateNotice(req CreateNoticeRequest, noticeID uint64, userID uint64, userRole string) error {
	originalNotice, err := s.store.GetNoticeScheduleByID(noticeID)
	if err != nil {
		return fmt.Errorf("수정할 공지(ID: %d)를 찾을 수 없습니다.", noticeID)
	}
	if err := policy.CanModifyResource(userID, userRole, originalNotice.CreatedID, "공지"); err != nil {
		return err
	}
	if isEnded(originalNotice, time.Now()) {
		return ErrNoticeEnded
	}
	ns, err := s.parseFormToModel(req)
	if err != nil {
		return err
	}
	ns.ID = noticeID
	err = s.store.UpdateNoticeSchedule(ns)
	if err != nil {
		if mysqlErr, ok := err.(*mysql.MySQLError); ok {
			if mysqlErr.Number == ErrMySQLDuplicateEntry && strings.Contains(mysqlErr.Message, "udx_notice_schedules_01") {
				return fmt.Errorf("이미 존재하는 공지 제목입니다: %s", req.NoticeTitle)
			}
		}
		log.Printf("[ERROR] UpdateNotice 서비스 에러: %v", err)
		return err
	}
	return nil
}

// DeleteNotice 는 공지 스케줄을 DELETE 하기 전 권한(소유자/ADMIN)을 검증합니다.
func (s *Service) DeleteNotice(noticeID uint64, userID uint64, userRole string) error {
	originalNotice, err := s.store.GetNoticeScheduleByID(noticeID)
	if err != nil {
		return fmt.Errorf("삭제할 공지(ID: %d)를 찾을 수 없습니다.", noticeID)
	}
	if err := policy.CanModifyResource(userID, userRole, originalNotice.CreatedID, "공지"); err != nil {
		return err
	}
	return s.store.DeleteNoticeSchedule(noticeID)
}

// getAssembledMessage 는 발송용 메시지 3요소를 만들어 반환합니다.
//   - mentionText  : "<!here> " / "<!channel> " 멘션 prefix
//   - contentTitle : 공지 제목 (PLAIN 알림 텍스트로도 사용)
//   - messageBody  : PLAIN 모드면 본문 텍스트, ATTACHMENT 모드면 변수 치환된 Block Kit JSON 문자열
// 호출자(SendScheduledNotice / TestSendNotice) 는 buildMessage 로 이 3요소를 Slack opts 로 변환.
//
// 공지는 호출자가 이미 읽은 것을 넘깁니다(다시 조회하지 않음).
// 템플릿 본문은 ATTACHMENT 에서만 쓰므로 그때만 조회합니다.
func (s *Service) getAssembledMessage(ns *NoticeSchedule) (string, string, string, error) {
	var contentsMap map[string]string
	if err := json.Unmarshal([]byte(ns.NoticeContents), &contentsMap); err != nil {
		return "", "", "", fmt.Errorf("공지 컨텐츠 JSON 파싱 실패: %v", err)
	}

	// 본문의 표준 마크다운 리스트(- / * / +) 를 Slack 글머리표(• / ◦) 로 변환.
	// PLAIN 과 ATTACHMENT 양쪽에서 동일하게 적용되도록 contentsMap 단계에서 처리.
	if body, ok := contentsMap["content"]; ok {
		contentsMap["content"] = convertMarkdownListsForSlack(body)
	}

	contentTitle := contentsMap["title"]
	mentionText := ""
	if ns.HereYn {
		mentionText += "<!here> "
	}
	if ns.ChannelYn {
		mentionText += "<!channel> "
	}

	// PLAIN 타입: 본문 텍스트 바로 반환
	if ns.MessageType == "PLAIN" {
		rawBody := fmt.Sprintf("%s\n%s", contentsMap["content"], contentsMap["refer"])
		return mentionText, contentTitle, rawBody, nil
	}

	// ATTACHMENT (Block Kit) 타입: 템플릿을 읽어 변수 치환 수행
	tmpl, err := s.templateStore.GetTemplateByID(ns.TemplateID)
	if err != nil {
		return "", "", "", fmt.Errorf("템플릿(ID: %d) 조회 실패: %w", ns.TemplateID, err)
	}
	finalJsonString := tmpl.TemplateContents
	for key, value := range contentsMap {
		placeholder := fmt.Sprintf("<%s>", key)
		// 줄바꿈 등 이스케이프 처리
		value = strings.ReplaceAll(value, "\r\n", "\n")
		value = strings.ReplaceAll(value, "\r", "\n")

		escapedValue, err := json.Marshal(value)
		if err != nil {
			continue
		}
		valueString := string(escapedValue)
		if len(valueString) >= 2 {
			valueString = valueString[1 : len(valueString)-1] // 앞뒤 따옴표 제거
		}
		finalJsonString = strings.ReplaceAll(finalJsonString, placeholder, valueString)
	}

	return mentionText, contentTitle, finalJsonString, nil
}

// builtMessage 는 발송에 사용할 옵션과 이력에 남길 본문을 함께 보관합니다.
type builtMessage struct {
	opts           []slack.MsgOption
	historyContent string
}

// buildMessage 는 messageType(PLAIN/ATTACHMENT)에 따라 Slack 발송 옵션을 조립합니다.
// 스케줄 발송과 테스트 발송이 동일 로직을 공유합니다.
func buildMessage(messageType, mentionText, contentTitle, messageBody string) (*builtMessage, error) {
	notificationText := mentionText + contentTitle

	if messageType == "PLAIN" {
		fullText := notificationText + "\n\n" + strings.TrimSpace(messageBody)
		return &builtMessage{
			opts:           []slack.MsgOption{slack.MsgOptionText(fullText, false)},
			historyContent: fullText,
		}, nil
	}

	// ATTACHMENT (Block Kit)
	trimmed := strings.TrimSpace(messageBody)
	if !strings.HasPrefix(trimmed, "[") {
		return nil, fmt.Errorf("템플릿 JSON은 반드시 배열('[ ... ]') 형태로 시작해야 합니다.")
	}
	blocks, err := parseBlocksFromJSON(trimmed)
	if err != nil {
		return nil, fmt.Errorf("Block JSON 파싱 실패: %v", err)
	}
	if mentionText != "" {
		mentionBlock := slack.NewSectionBlock(
			slack.NewTextBlockObject("mrkdwn", mentionText, false, false),
			nil, nil,
		)
		blocks = append([]slack.Block{mentionBlock}, blocks...)
	}
	return &builtMessage{
		opts: []slack.MsgOption{
			slack.MsgOptionText(notificationText, false), // 푸시 알림용
			slack.MsgOptionBlocks(blocks...),
		},
		historyContent: trimmed,
	}, nil
}

// SendScheduledNotice 는 스케줄러가 발송 시각이 도래한 공지를 처리할 때 호출됩니다.
// 채널 그룹의 매핑된 채널마다 postMessageWithRetry (timeout/재시도/429 백오프) 로 발송하고,
// 채널 단위로 SUCCESS/FAILED row 를 notice_history 에 기록 (부분 실패 추적 가능).
func (s *Service) SendScheduledNotice(ns *NoticeSchedule) error {
	log.Printf("[Scheduler] 공지 처리 시작 (ID: %d)", ns.ID)

	var botToken string
	var channels []channel.ChannelDetail
	var eg safegroup.Group
	eg.Go(func() error {
		token, err := s.slackbotStore.GetBotTokenByID(ns.SlackbotID)
		if err != nil {
			return err
		}
		botToken = token
		return nil
	})
	eg.Go(func() error {
		ds, err := s.channelStore.GetMappedChannelDetailsByGroupID(ns.ChannelGroupID)
		if err != nil {
			return err
		}
		channels = ds
		return nil
	})
	if err := eg.Wait(); err != nil {
		return err
	}

	mentionText, contentTitle, messageBody, err := s.getAssembledMessage(ns)
	if err != nil {
		return err
	}
	msg, err := buildMessage(ns.MessageType, mentionText, contentTitle, messageBody)
	if err != nil {
		log.Printf("[ERROR] 메시지 빌드 실패 (ID: %d): %v", ns.ID, err)
		return err
	}

	client := slack.New(botToken)
	ctx := context.Background()

	successCount, failCount := 0, 0
	for _, ch := range channels {
		err := postMessageWithRetry(ctx, client, ch.ChannelID, msg.opts...)
		if err == nil {
			successCount++
			_ = s.store.CreateNoticeHistoryChannel(ns.ID, ch.ChannelID, ch.ChannelName,
				msg.historyContent, HistStatusSuccess, nil)
			continue
		}
		failCount++
		errMsg := err.Error()
		log.Printf("[ERROR] 발송 실패 (notice=%d, channel=%s): %v", ns.ID, ch.ChannelID, err)
		_ = s.store.CreateNoticeHistoryChannel(ns.ID, ch.ChannelID, ch.ChannelName,
			msg.historyContent, HistStatusFailed, &errMsg)
	}
	log.Printf("[Scheduler] 공지(ID: %d) 발송 완료 — 성공 %d / 실패 %d", ns.ID, successCount, failCount)
	return nil
}

// TestSendNotice 는 공지 수정 화면의 "테스트 발송" 버튼이 호출하는 함수.
// 실제 채널 그룹이 아닌 요청자 본인 Slack 계정으로 DM 발송 (user.GetUserByEmail → OpenConversation).
// 메시지 조립은 SendScheduledNotice 와 동일 buildMessage 를 재사용.
// 본인 공지 또는 관리자만 — 아니면 봇 토큰 조회 · Slack 호출 전에 ErrNoticeForbidden.
func (s *Service) TestSendNotice(noticeID, userID uint64, userRole, userEmail string) error {
	ns, err := s.GetNoticeForViewer(noticeID, userID, userRole)
	if err != nil {
		return err
	}
	botToken, err := s.slackbotStore.GetBotTokenByID(ns.SlackbotID)
	if err != nil {
		return err
	}
	mentionText, contentTitle, messageBody, err := s.getAssembledMessage(ns)
	if err != nil {
		return err
	}
	msg, err := buildMessage(ns.MessageType, mentionText, contentTitle, messageBody)
	if err != nil {
		return err
	}

	client := slack.New(botToken)
	ctx, cancel := context.WithTimeout(context.Background(), slackCallTimeout)
	defer cancel()

	user, err := client.GetUserByEmailContext(ctx, userEmail)
	if err != nil {
		return fmt.Errorf("사용자(%s) 조회 실패: %v", userEmail, err)
	}
	conv, _, _, err := client.OpenConversationContext(ctx, &slack.OpenConversationParameters{Users: []string{user.ID}})
	if err != nil {
		return err
	}
	return postMessageWithRetry(context.Background(), client, conv.ID, msg.opts...)
}

// GetNoticeHistories 는 특정 공지의 채널 단위 발송 이력 (성공/실패 row) 을 기간 필터로 반환합니다.
func (s *Service) GetNoticeHistories(noticeID uint64, startDate string, endDate string) ([]NoticeHistory, error) {
	histories, err := s.store.GetNoticeHistories(noticeID, startDate, endDate)
	if err != nil {
		return nil, err
	}
	return histories, nil
}