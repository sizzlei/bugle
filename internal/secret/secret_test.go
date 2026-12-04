package secret

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestWrapKeyRoundTrip(t *testing.T) {
	raw := bytes.Repeat([]byte{7}, KeySize)

	stored, err := WrapKey(raw, "pass-1234")
	if err != nil {
		t.Fatal(err)
	}
	if !IsPassphraseProtectedKey(stored) {
		t.Fatalf("보호 형식 접두어가 없습니다: %s", stored)
	}
	got, err := UnwrapKey(stored, "pass-1234")
	if err != nil || !bytes.Equal(got, raw) {
		t.Fatalf("같은 패스프레이즈로 풀리지 않습니다: %v", err)
	}
	if _, err := UnwrapKey(stored, "wrong"); !errors.Is(err, ErrMasterKeyPassphrase) {
		t.Fatalf("다른 패스프레이즈는 ErrMasterKeyPassphrase 여야 합니다: %v", err)
	}
	if err := VerifyMasterKeyPassphrase("", "any"); err != nil {
		t.Fatal("키가 없으면 통과해야 합니다")
	}
	if err := VerifyMasterKeyPassphrase(stored, "wrong"); err == nil {
		t.Fatal("다른 패스프레이즈는 실패해야 합니다")
	}
}

func TestSealOpen(t *testing.T) {
	key, _ := GenerateKey()
	if err := Init(key); err != nil {
		t.Fatal(err)
	}

	sealed, err := Seal("xoxb-1234-secret")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(sealed, cipherPrefix) || strings.Contains(sealed, "xoxb") {
		t.Fatalf("암호문 형식이 아닙니다: %s", sealed)
	}
	if again, _ := Seal(sealed); again != sealed {
		t.Fatal("이미 암호문이면 그대로여야 합니다")
	}
	plain, err := Open(sealed)
	if err != nil || plain != "xoxb-1234-secret" {
		t.Fatalf("복호화 결과가 다릅니다: %q %v", plain, err)
	}

	// 접두어 없는 평문은 그대로 돌려줍니다.
	if legacy, err := Open("JBSWY3DPEHPK3PXP"); err != nil || legacy != "JBSWY3DPEHPK3PXP" {
		t.Fatalf("평문 호환이 깨졌습니다: %q %v", legacy, err)
	}

	// 컬럼 길이: OTP(32자) 암호문은 users.otp_code varchar(255) 안에 들어가야 합니다.
	otp, _ := Seal(strings.Repeat("A", 32))
	if len(otp) > 255 {
		t.Fatalf("OTP 암호문이 너무 깁니다: %d", len(otp))
	}

	// 다른 키로는 풀리지 않습니다.
	other, _ := GenerateKey()
	_ = Init(other)
	if _, err := Open(sealed); err == nil {
		t.Fatal("다른 키로 복호화되면 안 됩니다")
	}
}

func TestPtrHelpers(t *testing.T) {
	key, _ := GenerateKey()
	_ = Init(key)
	if v, err := SealPtr(nil); v != nil || err != nil {
		t.Fatal("nil 은 nil 이어야 합니다")
	}
	s := "abc"
	sealed, _ := SealPtr(&s)
	back, err := OpenPtr(sealed)
	if err != nil || *back != "abc" {
		t.Fatalf("왕복 실패: %v", err)
	}
}
