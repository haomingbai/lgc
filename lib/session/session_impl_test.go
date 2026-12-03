package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

func portRequest(method, path string, body []byte) port.AuthorizedRequest {
	return port.AuthorizedRequest{Method: method, Path: path, Body: body}
}

func isCategory(err error, category error) bool {
	return errors.Is(err, category)
}

type fakeSolver struct {
	mu      sync.Mutex
	answer  string
	err     error
	calls   int
	last    domain.CaptchaChallenge
	answers []string
}

func (s *fakeSolver) Solve(
	_ context.Context,
	challenge domain.CaptchaChallenge,
) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	s.last = challenge
	if s.err != nil {
		return "", s.err
	}
	if len(s.answers) > 0 {
		answer := s.answers[0]
		s.answers = s.answers[1:]
		return answer, nil
	}
	return s.answer, nil
}

func (s *fakeSolver) state() (int, domain.CaptchaChallenge) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls, s.last
}

func TestLoginCaptchaRetrySnapshotRoundTrip(t *testing.T) {
	var (
		mu            sync.Mutex
		passwordCalls int
		sawCookie     bool
		sawCSRF       bool
		sawReferer    bool
	)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/auth/login":
			fmt.Fprint(writer, `<html><head><meta name="csrf-token" content="login-csrf"></head></html>`)
		case "/lg4/captcha":
			if request.URL.Query().Get("_t") == "" {
				http.Error(writer, "missing _t", http.StatusBadRequest)
				return
			}
			sawReferer = strings.HasSuffix(request.Header.Get("Referer"), "/auth/login")
			http.SetCookie(writer, &http.Cookie{Name: "C3VK", Value: "first-challenge-cookie", Path: "/"})
			http.Redirect(writer, request, "/lg4/captcha-image", http.StatusFound)
		case "/lg4/captcha-image":
			http.SetCookie(writer, &http.Cookie{Name: "C3VK", Value: "challenge-cookie", Path: "/"})
			writer.Header().Set("Content-Type", "image/jpeg")
			_, _ = writer.Write([]byte("jpeg-bytes"))
		case "/do-auth/password":
			mu.Lock()
			defer mu.Unlock()
			passwordCalls++
			sawCSRF = request.Header.Get("X-CSRF-Token") == "login-csrf"
			if cookie, err := request.Cookie("C3VK"); err == nil && cookie.Value == "challenge-cookie" {
				sawCookie = true
			}
			var body struct {
				Username string `json:"username"`
				Password string `json:"password"`
				Captcha  string `json:"captcha"`
			}
			_ = json.NewDecoder(request.Body).Decode(&body)
			if body.Captcha == "first-answer" {
				writer.Header().Set("Content-Type", "application/json")
				writer.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(writer, `{"errorType":"Luogu\\Exception\\Request\\CaptchaChallengeException"}`)
				return
			}
			http.SetCookie(writer, &http.Cookie{Name: "_uid", Value: "user-id", Path: "/"})
			http.SetCookie(writer, &http.Cookie{Name: "__client_id", Value: "client-id", Path: "/"})
			writer.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(writer, `{"username":%q,"locked":false,"syncToken":"token"}`, body.Username)
		case "/":
			fmt.Fprint(writer, `<meta name="csrf-token" content="root-csrf">`)
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()

	solver := &fakeSolver{answers: []string{"first-answer", "second-answer"}}
	s, err := NewSession(SessionOptions{
		BaseURL:        server.URL,
		RequestTimeout: 5 * time.Second,
		CaptchaSolver:  solver,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer s.Close()

	if err := s.Login(context.Background(), Credentials{Account: "test-account", Password: "test-password"}); err != nil {
		t.Fatalf("Login: %v", err)
	}
	mu.Lock()
	calls := passwordCalls
	csrfSeen, cookieSeen, refererSeen := sawCSRF, sawCookie, sawReferer
	mu.Unlock()
	if calls != 2 {
		t.Fatalf("password calls = %d, want 2", calls)
	}
	if !csrfSeen || !cookieSeen || !refererSeen {
		t.Fatalf(
			"missing protocol header/cookie: csrf=%v cookie=%v referer=%v",
			csrfSeen,
			cookieSeen,
			refererSeen,
		)
	}
	solverCalls, lastChallenge := solver.state()
	if solverCalls != 2 {
		t.Fatalf("solver calls = %d, want 2", solverCalls)
	}
	if lastChallenge.Kind != domain.CaptchaLogin || lastChallenge.MediaType != "image/jpeg" {
		t.Fatalf("unexpected challenge: %+v", lastChallenge)
	}
	if !s.Authenticated() {
		t.Fatal("session is not authenticated after login")
	}
	user, ok := s.User()
	if !ok || user.Account != "test-account" || user.Locked {
		t.Fatalf("unexpected user: %+v ok=%v", user, ok)
	}
	token, err := s.EnsureCSRF(context.Background())
	if err != nil {
		t.Fatalf("EnsureCSRF: %v", err)
	}
	if token != "root-csrf" {
		t.Fatalf("csrf token = %q", token)
	}

	snapshot := s.Snapshot()
	envelope, err := EncodeSessionSnapshot(snapshot)
	if err != nil {
		t.Fatalf("EncodeSessionSnapshot: %v", err)
	}
	if strings.Contains(string(envelope), "test-password") {
		t.Fatal("snapshot leaked the password")
	}
	decoded, err := DecodeSessionSnapshot(envelope)
	if err != nil {
		t.Fatalf("DecodeSessionSnapshot: %v", err)
	}
	restored, err := RestoreSession(SessionOptions{
		BaseURL:        server.URL,
		RequestTimeout: 5 * time.Second,
		CaptchaSolver:  solver,
	}, decoded)
	if err != nil {
		t.Fatalf("RestoreSession: %v", err)
	}
	defer restored.Close()
	if !restored.Authenticated() {
		t.Fatal("restored session is not authenticated")
	}
	restoredSnapshot, err := EncodeSessionSnapshot(restored.Snapshot())
	if err != nil {
		t.Fatalf("re-encode: %v", err)
	}
	if string(restoredSnapshot) != string(envelope) {
		t.Fatalf("snapshot round trip diverged:\n%s\n%s", envelope, restoredSnapshot)
	}
	if err := restored.Logout(); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if restored.Authenticated() {
		t.Fatal("session still authenticated after logout")
	}
}

func TestLoginRejectedIsUnauthenticated(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/auth/login":
			fmt.Fprint(writer, `<meta name="csrf-token" content="login-csrf">`)
		case "/lg4/captcha":
			writer.Header().Set("Content-Type", "image/png")
			_, _ = writer.Write([]byte("png"))
		case "/do-auth/password":
			writer.Header().Set("Content-Type", "application/json")
			writer.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(writer, `{"errorType":"Luogu\\Exception\\Request\\PasswordErrorException"}`)
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()

	s, err := NewSession(SessionOptions{
		BaseURL: server.URL,
		CaptchaSolver: &fakeSolver{
			answer: "answer",
		},
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer s.Close()
	err = s.Login(context.Background(), Credentials{Account: "u", Password: "p"})
	if err == nil || !isCategory(err, domain.ErrUnauthenticated) {
		t.Fatalf("Login error = %v, want unauthenticated", err)
	}
	if s.Authenticated() {
		t.Fatal("rejected login published authenticated state")
	}
}

func TestDoSameOriginAndRedirectPolicy(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(writer, "other")
	}))
	defer other.Close()

	mux := http.NewServeMux()
	mux.HandleFunc("/final", func(writer http.ResponseWriter, request *http.Request) {
		if cookie, err := request.Cookie("hop"); err != nil || cookie.Value != "one" {
			http.Error(writer, "missing redirect cookie", http.StatusBadRequest)
			return
		}
		fmt.Fprint(writer, "final")
	})
	mux.HandleFunc("/redirect", func(writer http.ResponseWriter, request *http.Request) {
		http.SetCookie(writer, &http.Cookie{Name: "hop", Value: "one", Path: "/"})
		http.Redirect(writer, request, "/final", http.StatusFound)
	})
	mux.HandleFunc("/cross", func(writer http.ResponseWriter, request *http.Request) {
		http.Redirect(writer, request, other.URL+"/final", http.StatusFound)
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	s, err := NewSession(SessionOptions{BaseURL: server.URL})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer s.Close()

	response, err := s.Do(context.Background(), portRequest(http.MethodGet, "/redirect", nil))
	if err != nil {
		t.Fatalf("Do redirect: %v", err)
	}
	if response.StatusCode != http.StatusOK || string(response.Body) != "final" {
		t.Fatalf("redirect response = %d %q", response.StatusCode, response.Body)
	}

	response, err = s.Do(context.Background(), portRequest(http.MethodGet, "/missing", nil))
	if err != nil {
		t.Fatalf("Do non-2xx: %v", err)
	}
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", response.StatusCode)
	}

	for _, path := range []string{"relative", "//example.com/path", "https://example.com/path"} {
		if _, err := s.Do(context.Background(), portRequest(http.MethodGet, path, nil)); err == nil {
			t.Fatalf("Do(%q) unexpectedly succeeded", path)
		}
	}

	if _, err := s.Do(context.Background(), portRequest(http.MethodGet, "/cross", nil)); err == nil {
		t.Fatal("cross-origin redirect unexpectedly succeeded")
	}
}

func TestSnapshotCodecRejectsCorruptEnvelopes(t *testing.T) {
	cases := [][]byte{
		nil,
		[]byte("{"),
		[]byte(`{"version":2}`),
		[]byte(`{"version":1,"unknown":true}`),
		[]byte(`{"version":1} trailing`),
		[]byte(`{"version":1,"session":{"cookies":[{"name":"bad name","value":"x","domain":"example.com","path":"/"}]}}`),
		make([]byte, maxSnapshotBytes+1),
	}
	for _, envelope := range cases {
		if _, err := DecodeSessionSnapshot(envelope); err == nil {
			t.Fatalf("DecodeSessionSnapshot(%q) unexpectedly succeeded", envelope)
		}
	}
}

func TestClosedSessionRejectsRequests(t *testing.T) {
	s, err := NewSession(SessionOptions{})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, err := s.Do(context.Background(), portRequest(http.MethodGet, "/", nil)); err == nil {
		t.Fatal("closed session allowed a request")
	}
}

func TestSnapshotCodecRejectsTooManyCookies(t *testing.T) {
	cookies := make([]string, maxCookieRecords+1)
	for index := range cookies {
		cookies[index] = fmt.Sprintf(
			`{"name":"c%d","value":"v","domain":"example.com","path":"/"}`,
			index,
		)
	}
	envelope := fmt.Sprintf(
		`{"version":1,"session":{"cookies":[%s]}}`,
		strings.Join(cookies, ","),
	)
	if _, err := DecodeSessionSnapshot([]byte(envelope)); err == nil {
		t.Fatal("oversized cookie set was accepted")
	}
}
