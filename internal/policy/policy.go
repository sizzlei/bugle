// Package policy centralizes permission checks shared across services.
//
// 모든 서비스(notice/slackbot/template/channel)가 공통으로 가진
// "ADMIN 이거나, 자신이 만든 리소스만 수정/삭제 가능" 패턴을 한 곳에서 정의합니다.
package policy

import "fmt"

const (
	RoleAdmin = "ADMIN"
	RoleUser  = "USERS"
)

// IsAdmin reports whether the role is ADMIN.
func IsAdmin(role string) bool {
	return role == RoleAdmin
}

// CanModifyResource enforces the "owner-or-admin" rule.
//
//	- ADMIN 은 모든 리소스 수정/삭제 가능
//	- 그 외에는 ownerID == actorID 일 때만 허용
//
// resourceLabel 은 에러 메시지에 노출됩니다 ("공지", "봇", "템플릿", "채널 그룹" 등).
func CanModifyResource(actorID uint64, actorRole string, ownerID uint64, resourceLabel string) error {
	if IsAdmin(actorRole) {
		return nil
	}
	if actorID == ownerID {
		return nil
	}
	return fmt.Errorf("권한 없음: 자신이 등록한 %s만 수정/삭제할 수 있습니다.", resourceLabel)
}
