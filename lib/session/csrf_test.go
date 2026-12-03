package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/haomingbai/lgc/lib/domain"
)

func TestEnsureCSRFFollowsRootChallenge(t *testing.T) {
	var requests int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/":
			atomic.AddInt32(&requests, 1)
			cookie, err := request.Cookie("C3VK")
			if err != nil || cookie.Value != "challenge-value" {
				writer.Header().Set("Content-Type", "text/html")
				fmt.Fprint(writer, `<script>window.open("/", "_self");`+
					`document.cookie="C3VK=challenge-value; path=/; max-age=300;"</script>`)
				return
			}
			writer.Header().Set("Content-Type", "text/html")
			fmt.Fprint(writer, `<meta name="csrf-token" content="root-token">`)
		case "/auth/login":
			fmt.Fprint(writer, `<meta name="csrf-token" content="login-token">`)
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()

	instance, err := NewSession(SessionOptions{
		BaseURL:        server.URL,
		RequestTimeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer instance.Close()

	token, err := instance.EnsureCSRF(context.Background())
	if err != nil {
		t.Fatalf("EnsureCSRF: %v", err)
	}
	if token != "root-token" {
		t.Fatalf("token = %q, want root-token", token)
	}
	if got := atomic.LoadInt32(&requests); got != 2 {
		t.Fatalf("root requests = %d, want 2", got)
	}
}

func TestEnsureCSRFFallsBackToLoginPage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/":
			fmt.Fprint(writer, `<html><body>no token here</body></html>`)
		case "/auth/login":
			fmt.Fprint(writer, `<meta name="csrf-token" content="login-token">`)
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()

	instance, err := NewSession(SessionOptions{
		BaseURL:        server.URL,
		RequestTimeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer instance.Close()

	token, err := instance.EnsureCSRF(context.Background())
	if err != nil {
		t.Fatalf("EnsureCSRF: %v", err)
	}
	if token != "login-token" {
		t.Fatalf("token = %q, want login-token", token)
	}
}

type failFirstSolver struct {
	calls int
}

func (s *failFirstSolver) Solve(
	_ context.Context,
	_ domain.CaptchaChallenge,
) (string, error) {
	s.calls++
	if s.calls == 1 {
		return "", errors.New("recognition failed for one image")
	}
	return "abcd", nil
}

func TestLoginRetriesAfterSolverError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/auth/login":
			fmt.Fprint(writer, `<meta name="csrf-token" content="login-csrf">`)
		case "/lg4/captcha":
			writer.Header().Set("Content-Type", "image/jpeg")
			_, _ = writer.Write([]byte{0xFF, 0xD8, 0xFF, 0xD9})
		case "/do-auth/password":
			var payload struct {
				Captcha string `json:"captcha"`
			}
			_ = json.NewDecoder(request.Body).Decode(&payload)
			if payload.Captcha != "abcd" {
				writer.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(writer, `{"errorType":"CaptchaChallengeException"}`)
				return
			}
			http.SetCookie(writer, &http.Cookie{Name: "_uid", Value: "1", Path: "/"})
			http.SetCookie(writer, &http.Cookie{Name: "__client_id", Value: "client", Path: "/"})
			fmt.Fprint(writer, `{"username":"tester","locked":false,"syncToken":"sync"}`)
		case "/":
			fmt.Fprint(writer, `<meta name="csrf-token" content="root-csrf">`)
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()

	solver := &failFirstSolver{}
	instance, err := NewSession(SessionOptions{
		BaseURL:        server.URL,
		RequestTimeout: 2 * time.Second,
		CaptchaSolver:  solver,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer instance.Close()
	if err := instance.Login(context.Background(), Credentials{
		Account:  "tester",
		Password: "secret",
	}); err != nil {
		t.Fatalf("Login: %v", err)
	}
	if solver.calls != 2 {
		t.Fatalf("solver calls = %d, want 2", solver.calls)
	}
	if !instance.Authenticated() {
		t.Fatal("session is not authenticated")
	}
}
