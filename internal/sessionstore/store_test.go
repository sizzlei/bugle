package sessionstore

import (
	"testing"

	"github.com/gofiber/fiber/v3"
)

// Storage 가 fiber.Storage 인터페이스를 만족하는지 컴파일 시점에 확인합니다.
var _ fiber.Storage = (*Storage)(nil)

func TestEmptyKeyIsNoop(t *testing.T) {
	s := &Storage{done: make(chan struct{})} // db 없이: 빈 키는 DB 를 건드리지 않아야 합니다
	if v, err := s.Get(""); v != nil || err != nil {
		t.Fatal("빈 키 Get 은 (nil, nil) 이어야 합니다")
	}
	if err := s.Set("", []byte("x"), 0); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(""); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	_ = s.Close() // 두 번 닫아도 패닉 없음
}
