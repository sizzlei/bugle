package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/slack-go/slack"
)

// fakeSlack 은 users.lookupByEmail 에 body 를 그대로 돌려주는 가짜 Slack API 입니다.
func fakeSlack(t *testing.T, body string) *slack.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return slack.New("xoxb-test", slack.OptionAPIURL(srv.URL+"/"))
}

func TestLookupSlackMemberID_Found(t *testing.T) {
	client := fakeSlack(t, `{"ok":true,"user":{"id":"U123"}}`)

	id, err := lookupSlackMemberID(context.Background(), client, "a@example.com")
	if err != nil || id != "U123" {
		t.Fatalf("id=%q err=%v, want U123 nil", id, err)
	}
}

func TestLookupSlackMemberID_NotFound(t *testing.T) {
	client := fakeSlack(t, `{"ok":false,"error":"users_not_found"}`)

	_, err := lookupSlackMemberID(context.Background(), client, "a@example.com")
	if !errors.Is(err, errSlackUserNotFound) {
		t.Fatalf("err=%v, want errSlackUserNotFound", err)
	}
}

// 토큰 오류 같은 조회 실패는 "이메일 없음" 으로 분류하지 않아야 합니다.
func TestLookupSlackMemberID_OtherSlackErrorIsNotNotFound(t *testing.T) {
	client := fakeSlack(t, `{"ok":false,"error":"invalid_auth"}`)

	_, err := lookupSlackMemberID(context.Background(), client, "a@example.com")
	if err == nil || errors.Is(err, errSlackUserNotFound) {
		t.Fatalf("err=%v, want invalid_auth 에러(이메일 없음 아님)", err)
	}
}

// Slack 이 응답하지 않아도 context 기한에 돌아와야 합니다 (수정 전 경로는 끝없이 멈춤).
func TestLookupSlackMemberID_UnresponsiveServerReturnsAtDeadline(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })
	client := slack.New("xoxb-test", slack.OptionAPIURL(srv.URL+"/"))

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := lookupSlackMemberID(ctx, client, "a@example.com")
	elapsed := time.Since(start)

	if elapsed > time.Second {
		t.Fatalf("%s 걸림, context 기한(300ms)에 돌아와야 함", elapsed)
	}
	if err == nil || errors.Is(err, errSlackUserNotFound) {
		t.Fatalf("err=%v, want 타임아웃 에러(이메일 없음 아님)", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err=%v, want context.DeadlineExceeded", err)
	}
}
