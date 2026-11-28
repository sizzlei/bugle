package notice

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/slack-go/slack"
)

// fakeSlack 은 chat.postMessage 호출 횟수를 세는 가짜 Slack 서버입니다.
func fakeSlack(t *testing.T, handle func(w http.ResponseWriter, r *http.Request)) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/chat.postMessage") {
			calls.Add(1)
		}
		_, _ = io.Copy(io.Discard, r.Body) // 본문을 다 읽어야 클라이언트가 끊은 것을 r.Context() 로 알 수 있음
		handle(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

// TestPostMessageWithRetry_NoRetryWhenOutcomeUnknown 은 Slack 이 게시했는지 알 수 없는
// 에러(5xx · internal_error · 응답 시간 초과)에서 다시 보내지 않는지 확인합니다.
// chat.postMessage 에는 중복 방지 키가 없어, 다시 보내면 같은 공지가 두 번 올라갑니다.
func TestPostMessageWithRetry_NoRetryWhenOutcomeUnknown(t *testing.T) {
	cases := []struct {
		name        string
		handle      func(w http.ResponseWriter, r *http.Request)
		httpTimeout time.Duration
		wantInErr   string
	}{
		{
			name:   "HTTP 500",
			handle: func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusInternalServerError) },
		},
		{
			name: "internal_error",
			handle: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"ok":false,"error":"internal_error"}`))
			},
			wantInErr: "internal_error",
		},
		{
			name: "응답 시간 초과",
			handle: func(w http.ResponseWriter, r *http.Request) {
				select { // 응답하지 않음 — 클라이언트가 먼저 끊으면 종료
				case <-r.Context().Done():
				case <-time.After(2 * time.Second):
				}
			},
			httpTimeout: 200 * time.Millisecond,
			wantInErr:   "게시됐을 수 있어",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, calls := fakeSlack(t, tc.handle)
			opts := []slack.Option{slack.OptionAPIURL(srv.URL + "/")}
			if tc.httpTimeout > 0 {
				opts = append(opts, slack.OptionHTTPClient(&http.Client{Timeout: tc.httpTimeout}))
			}
			client := slack.New("xoxb-test", opts...)

			err := postMessageWithRetry(context.Background(), client, "C123", slack.MsgOptionText("공지", false))
			if err == nil {
				t.Fatal("에러가 나야 합니다")
			}
			if got := calls.Load(); got != 1 {
				t.Errorf("chat.postMessage 호출 %d번, want 1번 (재시도하면 중복 게시)", got)
			}
			if tc.wantInErr != "" && !strings.Contains(err.Error(), tc.wantInErr) {
				t.Errorf("에러 = %q, %q 가 들어 있어야 합니다", err.Error(), tc.wantInErr)
			}
		})
	}
}

// TestRequestNeverSent 는 "요청이 Slack 에 닿지 않은 에러" 만 재시도 대상으로 보는지 확인합니다.
func TestRequestNeverSent(t *testing.T) {
	// 닫힌 포트로 실제 요청을 보내 연결 실패 에러를 만듭니다 (http 클라이언트가 *url.Error 로 감쌈).
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedURL := srv.URL
	srv.Close()
	_, dialErr := http.Get(closedURL)
	if dialErr == nil {
		t.Fatal("닫힌 포트인데 연결이 됐습니다")
	}

	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"연결 실패(dial)", dialErr, true},
		{"응답 시간 초과", context.DeadlineExceeded, false},
		{"Slack 에러 응답", slack.SlackErrorResponse{Err: "internal_error"}, false},
		{"HTTP 5xx", slack.StatusCodeError{Code: 503, Status: "503 Service Unavailable"}, false},
	}
	for _, tc := range cases {
		if got := requestNeverSent(tc.err); got != tc.want {
			t.Errorf("%s: requestNeverSent = %v, want %v (err=%v)", tc.name, got, tc.want, tc.err)
		}
	}
}

// TestPostMessageWithRetry_Success 는 정상 응답이면 한 번 호출하고 끝나는지 확인합니다.
func TestPostMessageWithRetry_Success(t *testing.T) {
	srv, calls := fakeSlack(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"channel":"C123","ts":"1.0"}`))
	})
	client := slack.New("xoxb-test", slack.OptionAPIURL(srv.URL+"/"))

	if err := postMessageWithRetry(context.Background(), client, "C123", slack.MsgOptionText("공지", false)); err != nil {
		t.Fatalf("err = %v", err)
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("호출 %d번, want 1번", got)
	}
}
