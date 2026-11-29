package auth

import (
	"strings"
	"testing"
)

func TestSlackCodeHash(t *testing.T) {
	h := HashCode("User@Example.com", "123456")
	if !CodeMatches(h, "user@example.com", " 123456 ") {
		t.Fatal("같은 코드(대소문자 · 공백 차이)가 일치하지 않습니다")
	}
	if CodeMatches(h, "user@example.com", "123457") {
		t.Fatal("다른 코드가 일치했습니다")
	}
	if CodeMatches(h, "other@example.com", "123456") {
		t.Fatal("다른 계정의 코드가 일치했습니다")
	}
	if CodeMatches("", "user@example.com", "123456") {
		t.Fatal("저장된 해시가 없는데 일치했습니다")
	}
}

func TestRandomDigits(t *testing.T) {
	for i := 0; i < 50; i++ {
		d, err := randomDigits(6)
		if err != nil || len(d) != 6 {
			t.Fatalf("randomDigits = %q, %v", d, err)
		}
		for _, r := range d {
			if r < '0' || r > '9' {
				t.Fatalf("숫자가 아닌 문자: %q", d)
			}
		}
	}
}

func TestCanLogin(t *testing.T) {
	ok := User{UseYn: true, VerifyYn: true}
	if !ok.CanLogin() {
		t.Fatal("정상 계정이 거부됐습니다")
	}
	for name, u := range map[string]User{
		"locked":   {UseYn: true, VerifyYn: true, LockedYn: true},
		"inactive": {UseYn: false, VerifyYn: true},
		"pending":  {UseYn: true, VerifyYn: false},
		"deleted":  {UseYn: true, VerifyYn: true, DeleteYn: true},
	} {
		if u.CanLogin() {
			t.Errorf("%s 계정이 통과했습니다", name)
		}
	}
	var nilUser *User
	if nilUser.CanLogin() {
		t.Error("nil 사용자가 통과했습니다")
	}
}

func TestEnrollCode(t *testing.T) {
	code, err := NewEnrollCode()
	if err != nil {
		t.Fatal(err)
	}
	if len(code) != 14 || code[4] != '-' || code[9] != '-' {
		t.Fatalf("형식 = %q, want XXXX-XXXX-XXXX", code)
	}
	plain := normalizeEnrollCode(code)
	if len(plain) != EnrollCodeLength {
		t.Fatalf("길이 = %d", len(plain))
	}
	for _, r := range plain {
		if !strings.ContainsRune(enrollCodeAlphabet, r) {
			t.Fatalf("허용되지 않은 문자 %q", r)
		}
	}
	h := HashEnrollCode("User@Example.com", code)
	if h != HashEnrollCode("user@example.com", strings.ToLower(plain)) {
		t.Fatal("대소문자 · 하이픈 차이로 해시가 달라졌습니다")
	}
	if h == HashEnrollCode("other@example.com", code) {
		t.Fatal("다른 계정과 해시가 같습니다")
	}
	if strings.Contains(h, plain) || len(h) != 64 {
		t.Fatal("해시 형식이 아닙니다")
	}
	other, _ := NewEnrollCode()
	if other == code {
		t.Fatal("코드가 반복됩니다")
	}
}

func TestVerifyEnrollCodeInactive(t *testing.T) {
	s := &Service{}
	h := HashEnrollCode("a@example.com", "ABCD-EFGH-JKLM")
	u := &User{Email: "a@example.com", EnrollCode: &h, EnrollCodeActive: false}
	ok, invalid, err := s.VerifyEnrollCode(u, "ABCD-EFGH-JKLM")
	if ok || !invalid || err != nil {
		t.Fatalf("만료된 코드 = %v %v %v, want 거부", ok, invalid, err)
	}
}
