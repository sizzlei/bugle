package dashboard

import (
	"log"

	// (주의) 다른 패키지(channel, notice, template)의 Store를 사용합니다.
	"harbinger/internal/channel"
	"harbinger/internal/notice"
	"harbinger/internal/safegroup" // (여러 DB 조회를 병렬로 처리 — 고루틴 패닉을 에러로)
	"harbinger/internal/template"
)

// DashboardData 는 대시보드 화면이 필요로 하는 데이터 묶음입니다.
type DashboardData struct {
	ActiveNotices     []notice.NoticeSchedule // 종료일이 오늘 이후인 공지 (활성)
	TemplateCount     int                     // 등록된 템플릿 총 개수
	ChannelGroupCount int                     // 채널 그룹 총 개수
}

// Service 는 대시보드 데이터 조회를 담당합니다.
// 다른 도메인의 Store(notice/template/channel) 를 읽기 전용으로 의존합니다.
type Service struct {
	noticeStore   *notice.Store
	templateStore *template.Store
	channelStore  *channel.Store
}

// NewService 는 Service 의 생성자입니다.
func NewService(ns *notice.Store, ts *template.Store, cs *channel.Store) *Service {
	return &Service{
		noticeStore:   ns,
		templateStore: ts,
		channelStore:  cs,
	}
}

// GetDashboardData 는 3가지 항목 (활성 공지 / 템플릿 카운트 / 채널 그룹 카운트) 을
// errgroup 으로 병렬 조회해 DashboardData 로 집계합니다.
// 활성 공지 필터는 DB WHERE 절 (notice_end_de >= CURDATE()) 에서 처리.
func (s *Service) GetDashboardData(userID uint64, userRole string) (*DashboardData, error) {
	var data DashboardData
	var eg safegroup.Group

	// 활성 공지 (종료일 >= 오늘) — DB WHERE 절로 필터링
	eg.Go(func() error {
		notices, err := s.noticeStore.GetActiveNotices(userID, userRole)
		if err != nil {
			log.Printf("[ERROR] GetDashboardData: GetActiveNotices 실패: %v", err)
			return err
		}
		data.ActiveNotices = notices
		return nil
	})

	// 고루틴 2: 템플릿 수 조회
	eg.Go(func() error {
		count, err := s.templateStore.CountTemplates()
		if err != nil {
			log.Printf("[ERROR] GetDashboardData: CountTemplates 실패: %v", err)
			return err
		}
		data.TemplateCount = count
		return nil
	})

	// 고루틴 3: 채널 그룹 수 조회
	eg.Go(func() error {
		count, err := s.channelStore.CountChannelGroups()
		if err != nil {
			log.Printf("[ERROR] GetDashboardData: CountChannelGroups 실패: %v", err)
			return err
		}
		data.ChannelGroupCount = count
		return nil
	})

	if err := eg.Wait(); err != nil {
		return nil, err
	}

	return &data, nil 
}