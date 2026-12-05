package session

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/haomingbai/lgc/lib/domain"
)

func restoredTestSession(t *testing.T, baseURL, csrf string) *LuoguSession {
	t.Helper()
	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("parse base URL: %v", err)
	}
	cookies := encodeCookieRecords([]cookieRecord{
		{Name: "__client_id", Value: "original-client", Domain: parsed.Hostname(), Path: "/"},
		{Name: "_uid", Value: "1", Domain: parsed.Hostname(), Path: "/"},
	})
	snapshot := SessionSnapshot{
		version: snapshotVersion,
		user:    &UserInfo{Account: "original-user"},
		session: &SessionInfo{
			cookies:   cookies,
			csrfToken: csrf,
			syncToken: "original-sync",
		},
	}
	instance, err := RestoreSession(SessionOptions{
		BaseURL:        baseURL,
		RequestTimeout: 2 * time.Second,
		CaptchaSolver:  &fakeSolver{answer: "abcd"},
	}, snapshot)
	if err != nil {
		t.Fatalf("RestoreSession: %v", err)
	}
	t.Cleanup(func() { _ = instance.Close() })
	return instance
}

func loginTestServer(t *testing.T, rejectBody string, postCount *int32) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/auth/login":
			fmt.Fprint(writer, `<meta name="csrf-token" content="login-csrf">`)
		case "/lg4/captcha":
			writer.Header().Set("Content-Type", "image/jpeg")
			_, _ = writer.Write([]byte{0xFF, 0xD8, 0xFF, 0xD9})
		case "/do-auth/password":
			if postCount != nil {
				atomic.AddInt32(postCount, 1)
			}
			writer.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(writer, rejectBody)
		case "/":
			fmt.Fprint(writer, `<meta name="csrf-token" content="root-csrf">`)
		default:
			http.NotFound(writer, request)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestFailedLoginPreservesExistingSession(t *testing.T) {
	var posts int32
	server := loginTestServer(
		t,
		`{"errorType":"WrongPasswordException"}`,
		&posts,
	)
	instance := restoredTestSession(t, server.URL, "original-csrf")

	err := instance.Login(context.Background(), Credentials{
		Account:  "original-user",
		Password: "wrong-password",
	})
	if err == nil || !isCategory(err, domain.ErrUnauthenticated) {
		t.Fatalf("Login error = %v, want ErrUnauthenticated", err)
	}
	if posts != 1 {
		t.Fatalf("password posts = %d, want 1", posts)
	}
	if !instance.Authenticated() {
		t.Fatal("failed login destroyed the existing authenticated state")
	}
	token, err := instance.EnsureCSRF(context.Background())
	if err != nil {
		t.Fatalf("EnsureCSRF: %v", err)
	}
	if token != "original-csrf" {
		t.Fatalf("CSRF token = %q, want original-csrf", token)
	}
	envelope, err := EncodeSessionSnapshot(instance.Snapshot())
	if err != nil {
		t.Fatalf("EncodeSessionSnapshot: %v", err)
	}
	if !strings.Contains(string(envelope), "original-client") ||
		!strings.Contains(string(envelope), "original-csrf") {
		t.Fatalf("snapshot lost the original session: %s", envelope)
	}
}

func TestLoginAttemptBound(t *testing.T) {
	var posts int32
	server := loginTestServer(
		t,
		`{"errorType":"CaptchaChallengeException"}`,
		&posts,
	)
	instance, err := NewSession(SessionOptions{
		BaseURL:        server.URL,
		RequestTimeout: 2 * time.Second,
		CaptchaSolver:  &fakeSolver{answer: "abcd"},
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer instance.Close()

	err = instance.Login(context.Background(), Credentials{
		Account:  "tester",
		Password: "secret",
	})
	if err == nil || !isCategory(err, domain.ErrCaptchaRequired) {
		t.Fatalf("Login error = %v, want ErrCaptchaRequired", err)
	}
	if posts != 3 {
		t.Fatalf("password posts = %d, want 3", posts)
	}
}

func TestLoginCaptchaRetriesOption(t *testing.T) {
	intPtr := func(value int) *int { return &value }
	cases := []struct {
		name      string
		retries   *int
		wantPosts int32
	}{
		{name: "nil uses default", retries: nil, wantPosts: 3},
		{name: "zero retries", retries: intPtr(0), wantPosts: 1},
		{name: "negative clamped to zero", retries: intPtr(-2), wantPosts: 1},
		{name: "one retry", retries: intPtr(1), wantPosts: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var posts int32
			server := loginTestServer(
				t,
				`{"errorType":"CaptchaChallengeException"}`,
				&posts,
			)
			instance, err := NewSession(SessionOptions{
				BaseURL:        server.URL,
				RequestTimeout: 2 * time.Second,
				CaptchaSolver:  &fakeSolver{answer: "abcd"},
				CaptchaRetries: tc.retries,
			})
			if err != nil {
				t.Fatalf("NewSession: %v", err)
			}
			defer instance.Close()

			err = instance.Login(context.Background(), Credentials{
				Account:  "tester",
				Password: "secret",
			})
			if err == nil || !isCategory(err, domain.ErrCaptchaRequired) {
				t.Fatalf("Login error = %v, want ErrCaptchaRequired", err)
			}
			if got := atomic.LoadInt32(&posts); got != tc.wantPosts {
				t.Fatalf("password posts = %d, want %d", got, tc.wantPosts)
			}
		})
	}
}
