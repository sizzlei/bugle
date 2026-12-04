package audit

import "testing"

func TestHelpers(t *testing.T) {
	if nullable("") != nil || nullable("x") != "x" {
		t.Fatal("nullable")
	}
	if nullableID(0) != nil || nullableID(3) != uint64(3) {
		t.Fatal("nullableID")
	}
	if got := truncate("가나다라", 2); got != "가나" {
		t.Fatalf("truncate = %q", got)
	}
	var s *Store
	s.Record(Event{Action: ActionLoginFail}) // nil 저장소는 무시
}
