package notice

import (
    "encoding/json"
    "errors"
    "fmt"
    "strconv"
    "strings"
    "time"

    "github.com/gofiber/fiber/v3"
    "github.com/gofiber/fiber/v3/middleware/session"
    log "github.com/sirupsen/logrus" // (logrus 표준 사용)

    "bugle/internal/flash"
    "bugle/internal/httperror"
)

// NoticeHandler 는 공지 스케줄 CRUD / 테스트 발송 / 이력 조회 라우트를 처리합니다.
type NoticeHandler struct {
    service *Service
    store   *session.Store
}

// NewNoticeHandler 는 NoticeHandler 의 생성자입니다.
func NewNoticeHandler(service *Service, store *session.Store) *NoticeHandler {
    return &NoticeHandler{
        service: service,
        store:   store,
    }
}

// HandleShowNoticePage 는 'GET /notices' — 공지 목록 페이지 (진행중/종료 탭).
// 쿼리 파라미터: q=제목검색, group_id=그룹필터, mine=1(ADMIN 의 본인 공지만).
func (h *NoticeHandler) HandleShowNoticePage(c fiber.Ctx) error {
    // 1. 플래시 메시지 읽기 (세션을 못 읽으면 안내만 생략)
    flashSuccess, flashError := flash.Pop(c, h.store)

    // 2. 서비스 호출 (폼 드롭다운에 필요한 데이터)
    formData, err := h.service.GetCreatePageData()
    if err != nil {
        log.Errorf("공지 페이지 폼 데이터 조회 실패: %v", err)
        return c.Status(500).SendString("데이터 조회 중 오류 발생 (폼)")
    }

    // 3. (수정) Locals에서 권한 정보 가져오기
    userEmail := c.Locals("user_email").(string)
    userRole := c.Locals("user_role").(string)
    userID := c.Locals("user_id").(uint64)

    // // 4. (수정) 공지 목록 데이터 (권한 인자 전달)
    // // (service.go에 GetActiveNotices가 없으므로 store에서 직접 호출하신 것으로 보입니다. 유지합니다.)
    // notices, err := h.service.store.GetActiveNotices(userID, userRole)
    // if err != nil {
    //     log.Errorf("공지 페이지 목록 데이터 조회 실패: %v", err)
    //     return c.Status(500).SendString("데이터 조회 중 오류 발생 (목록)")
    // }

    // // 5. 'notices.html' 뷰(View)에 데이터 전달
    // return c.Render("notices", fiber.Map{
    //     "Title":         "Bugle | 공지 관리",
    //     "UserEmail":     userEmail,
    //     "UserRole":      userRole,
    //     "FormData":      formData, 
    //     "Notices":       notices,
    //     "FlashSuccess":  flashSuccess,
    //     "FlashError":    flashError,
    // }, "layout")
    // 4. 검색·필터 파라미터 (?q=&group_id=&mine=1)
    filter := NoticeFilter{
        Query:    strings.TrimSpace(c.Query("q")),
        OnlyMine: c.Query("mine") == "1",
    }
    if gid, err := strconv.ParseUint(c.Query("group_id"), 10, 64); err == nil {
        filter.GroupID = gid
    }
    allNotices, err := h.service.store.GetAllNotices(userID, userRole, filter)
    if err != nil {
        log.Errorf("공지 페이지 목록 데이터 조회 실패: %v", err)
        return c.Status(500).SendString("데이터 조회 중 오류 발생 (목록)")
    }

    // 5. 진행 중 / 종료 공지 분리 — 오늘은 DB 와 같은 KST 기준 (컨테이너 시간대와 무관)
    activeNotices, endedNotices := splitByEndDate(allNotices, time.Now())

    // 6. 뷰에 두 개의 리스트 + 필터 상태 전달
    return c.Render("notices", fiber.Map{
        "Title":         "Bugle | 공지 관리",
        "UserEmail":     userEmail,
        "UserRole":      userRole,
        "FormData":      formData,
        "ActiveNotices": activeNotices,
        "EndedNotices":  endedNotices,
        "Filter":        filter,
        "FlashSuccess":  flashSuccess,
        "FlashError":    flashError,
    }, "layout")
}

// HandleShowCreateNoticePage 는 'GET /notices/new' — 새 공지 등록 페이지.
// 수정 화면과 동일한 notices_form.html 을 IsEdit=false 로 렌더 (좌: 폼 / 우: Slack 미리보기).
//
// ?from=ID 이면 그 공지(보통 종료된 공지)의 내용을 복사해 채운 등록 화면을 엽니다 — [재사용하기].
// 발송 기간(시작일 · 종료일)은 비워 두어 새로 정하게 합니다. 복사할 수 있는 공지는 볼 수 있는 공지와
// 같은 규칙(본인 또는 관리자)입니다.
func (h *NoticeHandler) HandleShowCreateNoticePage(c fiber.Ctx) error {
    userEmail := c.Locals("user_email").(string)
    userRole := c.Locals("user_role").(string)
    userID := c.Locals("user_id").(uint64)

    var source *NoticeSchedule
    if from := c.Query("from"); from != "" {
        id, err := strconv.ParseUint(from, 10, 64)
        if err != nil || id == 0 {
            return c.Status(400).SendString("유효하지 않은 ID입니다.")
        }
        source, err = h.service.GetNoticeForViewer(id, userID, userRole)
        if errors.Is(err, ErrNoticeForbidden) {
            flash.Error(c, h.store, httperror.SafeMessage(err))
            return c.Redirect().To("/notices")
        }
        if err != nil {
            flash.Error(c, h.store, "재사용할 공지를 찾을 수 없습니다.")
            return c.Redirect().To("/notices")
        }
    }

    flashSuccess, flashError := flash.Pop(c, h.store)

    formData, err := h.service.GetCreatePageData()
    if err != nil {
        log.Errorf("공지 신규 페이지 폼 데이터 조회 실패: %v", err)
        return c.Status(500).SendString("폼 데이터 조회 실패")
    }

    data := fiber.Map{
        "Title":        "Bugle | 새 공지 등록",
        "UserEmail":    userEmail,
        "UserRole":     userRole,
        "IsEdit":       false,
        "FormData":     formData,
        "FlashSuccess": flashSuccess,
        "FlashError":   flashError,
    }
    if source != nil {
        data["Prefill"] = true
        data["ReuseFrom"] = true
        data["Notice"] = source
        data["ContentsMap"] = parseContents(source)
    }
    return c.Render("notices_form", data, "layout")
}

// parseContents 는 저장된 notice_contents(JSON)를 변수별 입력란에 채울 맵으로 바꿉니다.
func parseContents(n *NoticeSchedule) map[string]string {
    var contentsMap map[string]string
    if err := json.Unmarshal([]byte(n.NoticeContents), &contentsMap); err != nil {
        log.Warnf("Notice(ID: %d) 템플릿 JSON 파싱 실패: %v", n.ID, err)
        contentsMap = make(map[string]string)
    }
    return contentsMap
}

// HandleCreateNotice 는 'POST /notices' — 새 공지 스케줄을 INSERT 후 목록으로 redirect.
func (h *NoticeHandler) HandleCreateNotice(c fiber.Ctx) error {
    // 1. 폼 데이터 파싱
    var req CreateNoticeRequest
    if err := c.Bind().Body(&req); err != nil {
        log.Warnf("공지 생성 폼 파싱 실패: %v", err)
        return c.Status(fiber.StatusBadRequest).SendString("공지 폼 입력이 잘못되었습니다.")
    }

    createdID := c.Locals("user_id").(uint64)

    // 2. 서비스 호출
    err := h.service.CreateNotice(req, createdID)

    if err != nil {
        log.Errorf("공지 생성 실패: %v", err)
        flash.Error(c, h.store, "공지 생성 실패: "+httperror.SafeMessage(err))
    } else {
        flash.Success(c, h.store, "공지 스케줄이 성공적으로 등록되었습니다.")
    }

    return c.Redirect().To("/notices")
}

// HandleShowEditNoticePage 는 'GET /notices/edit/:id' — 공지 수정 페이지 (notices_form, IsEdit=true).
// 종료된 공지는 같은 화면을 읽기 전용(Locked)으로 보여 줍니다.
// 저장된 notice_contents JSON 을 ContentsMap 으로 분해해 변수별 입력란에 prefill.
func (h *NoticeHandler) HandleShowEditNoticePage(c fiber.Ctx) error {
    id, err := strconv.Atoi(c.Params("id"))
    if err != nil || id <= 0 {
        return c.Status(400).SendString("유효하지 않은 ID입니다.")
    }

    // 1. 수정할 공지 스케줄 원본 데이터 — 목록과 같은 규칙(본인 또는 관리자)으로 먼저 확인
    userID := c.Locals("user_id").(uint64)
    userRole := c.Locals("user_role").(string)
    notice, err := h.service.GetNoticeForViewer(uint64(id), userID, userRole)
    if errors.Is(err, ErrNoticeForbidden) {
        flash.Error(c, h.store, httperror.SafeMessage(err))
        return c.Redirect().To("/notices")
    }
    if err != nil {
        return c.Status(404).SendString("공지 스케줄을 찾을 수 없습니다.")
    }

    // 2. 세션 및 플래시 메시지 읽기
    flashSuccess, flashError := flash.Pop(c, h.store)

    // 3. 폼 드롭다운에 필요한 데이터 (채널 그룹, 템플릿, 봇)
    formData, err := h.service.GetCreatePageData()
    if err != nil {
        return c.Status(500).SendString("폼 데이터 조회 실패")
    }

    // 4. 원본 'notice_contents' (JSON)를 맵(map)으로 파싱
    contentsMap := parseContents(notice)

    // 종료된 공지는 읽기 전용(수정 저장 API 도 ErrNoticeEnded 로 거부) — 화면은 [재사용하기]를 안내
    locked := isEnded(notice, time.Now())

    // 5. Locals에서 이메일 가져오기 (권한 정보는 1단계에서 읽음)
    userEmail := c.Locals("user_email").(string)

    return c.Render("notices_form", fiber.Map{
        "Title":        fmt.Sprintf("Bugle | 공지 수정 (ID: %d)", id),
        "UserEmail":    userEmail,
        "UserRole":     userRole,
        "IsEdit":       true,
        "Prefill":      true,
        "Locked":       locked,
        "FormData":     formData,
        "Notice":       notice,
        "ContentsMap":  contentsMap,
        "FlashSuccess": flashSuccess,
        "FlashError":   flashError,
    }, "layout")
}

// HandleUpdateNotice 는 'POST /notices/edit/:id' — 공지 스케줄 UPDATE.
// 권한 체크: ADMIN 또는 본인이 만든 공지만 수정 가능 (policy.CanModifyResource).
func (h *NoticeHandler) HandleUpdateNotice(c fiber.Ctx) error {
    id, err := strconv.Atoi(c.Params("id"))
    if err != nil || id <= 0 {
        return c.Status(400).SendString("유효하지 않은 ID입니다.")
    }

    // 1. 폼 데이터 파싱
    var req CreateNoticeRequest
    if err := c.Bind().Body(&req); err != nil {
        return c.Status(fiber.StatusBadRequest).SendString("공지 폼 입력이 잘못되었습니다.")
    }

    // 2. (권한) 미들웨어에서 'user_id'와 'user_role' 가져오기
    userID := c.Locals("user_id").(uint64)
    userRole := c.Locals("user_role").(string)

    // 3. 서비스 호출 (권한 검사 포함)
    err = h.service.UpdateNotice(req, uint64(id), userID, userRole)

    if err != nil {
        log.Errorf("공지 수정 실패: %v", err)
        flash.Error(c, h.store, "공지 수정 실패: "+httperror.SafeMessage(err))
    } else {
        flash.Success(c, h.store, "공지 스케줄(ID: "+strconv.Itoa(id)+")이 성공적으로 수정되었습니다.")
    }

    return c.Redirect().To(fmt.Sprintf("/notices/edit/%d", id))
}

// HandleDeleteNotice 는 'POST /notices/delete/:id' — 공지 스케줄 DELETE (권한 체크 동일).
func (h *NoticeHandler) HandleDeleteNotice(c fiber.Ctx) error {
    id, err := strconv.Atoi(c.Params("id"))
    if err != nil || id <= 0 {
        return c.Status(400).SendString("유효하지 않은 ID입니다.")
    }

    // 1. (권한) 미들웨어에서 'user_id'와 'user_role' 가져오기
    userID := c.Locals("user_id").(uint64)
    userRole := c.Locals("user_role").(string)

    // 2. 서비스 호출 (권한 검사 포함)
    err = h.service.DeleteNotice(uint64(id), userID, userRole)

    if err != nil {
        log.Errorf("공지 삭제 실패: %v", err)
        flash.Error(c, h.store, "공지 삭제 실패: "+httperror.SafeMessage(err))
    } else {
        flash.Success(c, h.store, "공지 스케줄(ID: "+strconv.Itoa(id)+")이 성공적으로 삭제되었습니다.")
    }

    return c.Redirect().To("/notices")
}

// HandleTestSendNotice 는 'POST /notices/test/:id' — 본인 Slack DM 으로 테스트 발송.
// 실제 발송 로직(SendScheduledNotice)과 동일한 메시지 빌더(buildMessage)를 재사용하므로
// 운영자는 발송 전 실제 모습을 검증할 수 있음.
func (h *NoticeHandler) HandleTestSendNotice(c fiber.Ctx) error {
    id, err := strconv.Atoi(c.Params("id"))
    if err != nil || id <= 0 {
        return c.Status(400).SendString("유효하지 않은 ID입니다.")
    }

    // 1. (권한) 미들웨어에서 'user_email'(DM 대상) · 'user_id' · 'user_role'(본인 공지 확인) 가져오기
    userEmail := c.Locals("user_email").(string)
    userID := c.Locals("user_id").(uint64)
    userRole := c.Locals("user_role").(string)

    // 2. 서비스 호출 (테스트 발송 — 본인 공지 또는 관리자만)
    err = h.service.TestSendNotice(uint64(id), userID, userRole, userEmail)

    if err != nil {
        log.Errorf("테스트 발송 실패: %v", err)
        flash.Error(c, h.store, "테스트 발송 실패: "+httperror.SafeMessage(err))
    } else {
        flash.Success(c, h.store, "테스트 발송 성공: "+userEmail+"님에게 DM을 발송했습니다.")
    }

    // 3. 같은 공지의 수정 화면으로 돌아감 — 테스트 발송 버튼은 수정 화면에만 있습니다.
    // (Referer 헤더는 클라이언트가 보내는 값이라 그대로 이동 주소로 쓰면 외부 주소로도 이동할 수 있음)
    return c.Redirect().To(fmt.Sprintf("/notices/edit/%d", id))
}


// HandleShowNoticeHistoryPage 는 'GET /notices/history/:id' — 채널 단위 발송 이력 페이지.
// 쿼리 파라미터: start_de, end_de (YYYY-MM-DD 기간 필터).
// 응답엔 SUCCESS / FAILED 합계(SuccessCount, FailCount) 도 함께 전달.
func (h *NoticeHandler) HandleShowNoticeHistoryPage(c fiber.Ctx) error {
    // 1. ID 파라미터 가져오기
    id, err := strconv.Atoi(c.Params("id"))
    if err != nil || id <= 0 {
        return c.Status(400).SendString("유효하지 않은 ID입니다.")
    }
    uintID := uint64(id)

    // 2. (레이아웃용) 사용자 정보 가져오기
    userEmail := c.Locals("user_email").(string)
    userRole := c.Locals("user_role").(string)

    // 3. (필터용) 쿼리 파라미터 가져오기 (기간 검색)
    filterStartDate := c.Query("start_de")
    filterEndDate := c.Query("end_de")

    // 4. (서비스 호출) 공지 원본 정보 가져오기 (제목 표시용) — 목록과 같은 규칙(본인 또는 관리자)
    userID := c.Locals("user_id").(uint64)
    notice, err := h.service.GetNoticeForViewer(uintID, userID, userRole)
    if errors.Is(err, ErrNoticeForbidden) {
        flash.Error(c, h.store, httperror.SafeMessage(err))
        return c.Redirect().To("/notices")
    }
    if err != nil {
        log.Errorf("공지 이력 조회 실패 (원본 공지 %d 조회 실패): %v", uintID, err)
        flash.Error(c, h.store, "이력을 조회할 원본 공지를 찾을 수 없습니다.")
        return c.Redirect().To("/notices")
    }

    // 5. (서비스 호출) 발송 이력 목록 조회
    // [!!] 이 함수가 작동하려면 'service.go'와 'store.go'에
    // [!!] 'GetNoticeHistories' 함수를 추가로 구현해야 합니다.
    histories, err := h.service.GetNoticeHistories(uintID, filterStartDate, filterEndDate)
    if err != nil {
        log.Errorf("공지 이력 조회 실패 (공지 %d 이력 조회): %v", uintID, err)
        // (DB 에러가 나더라도, 페이지는 빈 목록으로 보여주는 것이 좋습니다)
        histories = []NoticeHistory{} // 빈 슬라이스로 초기화
    }

    // 6. 채널 단위 이력에서 SUCCESS/FAILED 카운트 집계
    var successCount, failCount int
    for _, h := range histories {
        if h.HistStatus == HistStatusFailed {
            failCount++
        } else {
            successCount++
        }
    }

    return c.Render("notice_history", fiber.Map{
        "Title":           fmt.Sprintf("Bugle | 공지 이력 (ID: %d)", id),
        "UserEmail":       userEmail,
        "UserRole":        userRole,
        "NoticeID":        uintID,
        "NoticeTitle":     notice.NoticeTitle,
        "Histories":       histories,
        "SuccessCount":    successCount,
        "FailCount":       failCount,
        "FilterStartDate": filterStartDate,
        "FilterEndDate":   filterEndDate,
    }, "layout")
}