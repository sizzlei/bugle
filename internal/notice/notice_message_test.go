package notice

import "testing"

// TestGetAssembledMessage_PlainWithoutDB 는 PLAIN 공지 메시지가 넘겨받은 공지만으로 만들어지는지 확인합니다.
// 저장소가 없는 Service 로 부르므로, 공지를 다시 조회하거나 (PLAIN 에서 쓰지 않는) 템플릿을
// 조회하면 nil 포인터 패닉으로 실패합니다.
func TestGetAssembledMessage_PlainWithoutDB(t *testing.T) {
	ns := &NoticeSchedule{
		ID:             5,
		TemplateID:     1,
		MessageType:    "PLAIN",
		HereYn:         true,
		ChannelYn:      true,
		NoticeContents: `{"title":"점검 안내","content":"- 첫째\n  - 둘째","refer":"문의: DBA"}`,
	}

	mention, title, body, err := (&Service{}).getAssembledMessage(ns)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if mention != "<!here> <!channel> " {
		t.Errorf("mention = %q", mention)
	}
	if title != "점검 안내" {
		t.Errorf("title = %q", title)
	}
	if want := "• 첫째\n    ◦ 둘째\n문의: DBA"; body != want {
		t.Errorf("body = %q, want %q", body, want)
	}
}
