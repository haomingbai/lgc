package executor

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"

	"github.com/haomingbai/lgc/lib/config"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/session"
	"github.com/haomingbai/lgc/lib/submission"
)

// covExecutorStore is a deterministic in-memory SessionStore recording calls.
type covExecutorStore struct {
	saves   int
	deletes int

	loadEnvelope []byte
	loadFound    bool
	loadErr      error
	saveErr      error
	deleteErr    error

	lastProfile string
	lastSaved   []byte
	lastDeleted string
}

func (s *covExecutorStore) Load(
	_ context.Context,
	profile string,
) ([]byte, bool, error) {
	s.lastProfile = profile
	if s.loadErr != nil {
		return nil, false, s.loadErr
	}
	return s.loadEnvelope, s.loadFound, nil
}

func (s *covExecutorStore) Save(
	_ context.Context,
	profile string,
	envelope []byte,
) error {
	s.saves++
	s.lastProfile = profile
	s.lastSaved = append([]byte(nil), envelope...)
	return s.saveErr
}

func (s *covExecutorStore) Delete(_ context.Context, profile string) error {
	s.deletes++
	s.lastDeleted = profile
	return s.deleteErr
}

// covExecutorSolver is a CAPTCHA solver returning one fixed answer.
type covExecutorSolver struct {
	answer string
	err    error
	calls  int
}

func (s *covExecutorSolver) Solve(
	_ context.Context,
	_ domain.CaptchaChallenge,
) (string, error) {
	s.calls++
	return s.answer, s.err
}

// covExecutorLoader is a ProblemLoader returning one fixed value.
type covExecutorLoader struct {
	problem domain.Problem
	err     error
	calls   int
}

func (l *covExecutorLoader) Load(
	_ context.Context,
	_ string,
) (domain.Problem, error) {
	l.calls++
	return l.problem, l.err
}

// covExecutorFailingWriter fails every write with one stable error.
type covExecutorFailingWriter struct{ err error }

func (w covExecutorFailingWriter) Write([]byte) (int, error) {
	return 0, w.err
}

// covExecutorCatalog builds a catalog with a few deterministic languages on
// top of the embedded route and status tables.
func covExecutorCatalog(t *testing.T) *config.Catalog {
	t.Helper()
	snapshot := config.DefaultSnapshot()
	snapshot.Languages = map[domain.LanguageID]domain.Language{
		domain.LanguageID(1): {
			ID: 1, Type: "cpp", Name: "C++",
		},
		domain.LanguageID(2): {
			ID: 2, Type: "cpp20", Name: "C++20", CanO2: true,
		},
		domain.LanguageID(3): {
			ID: 3, Type: "python", Name: "Python", Disabled: true,
		},
	}
	catalog, err := config.NewCatalog(snapshot)
	if err != nil {
		t.Fatalf("create catalog: %v", err)
	}
	return catalog
}

// covExecutorSnapshot builds a versioned envelope with an authenticated user
// and the two cookies that Authenticated requires.
func covExecutorSnapshot(account, cookieDomain, csrf string) []byte {
	return []byte(fmt.Sprintf(
		`{"version":1,"user":{"account":%q,"locked":false},`+
			`"session":{"cookies":[`+
			`{"name":"__client_id","value":"client-id",`+
			`"domain":%q,"path":"/","expiry":"0001-01-01T00:00:00Z",`+
			`"secure":false,"httpOnly":false},`+
			`{"name":"_uid","value":"7",`+
			`"domain":%q,"path":"/","expiry":"0001-01-01T00:00:00Z",`+
			`"secure":false,"httpOnly":false}],`+
			`"csrf":%q,"syncToken":"sync"}}`,
		account,
		cookieDomain,
		cookieDomain,
		csrf,
	))
}

// covExecutorAuthenticatedSession restores a session that passes
// Authenticated without any network access.
func covExecutorAuthenticatedSession(
	t *testing.T,
	baseURL string,
) *session.LuoguSession {
	t.Helper()
	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("parse base URL: %v", err)
	}
	snapshot, err := session.DecodeSessionSnapshot(
		covExecutorSnapshot("alice", parsed.Hostname(), "csrf-token"),
	)
	if err != nil {
		t.Fatalf("decode snapshot: %v", err)
	}
	restored, err := session.RestoreSession(
		session.SessionOptions{BaseURL: baseURL},
		snapshot,
	)
	if err != nil {
		t.Fatalf("restore session: %v", err)
	}
	t.Cleanup(func() { _ = restored.Close() })
	return restored
}

// covExecutorLoginOptions controls the fake login endpoint behavior.
type covExecutorLoginOptions struct {
	username       string
	locked         bool
	passwordStatus int
	setCookies     bool
	loginPageToken bool
}

// covExecutorLoginServer serves the verified login workflow without touching
// the real network (httptest is loopback only).
func covExecutorLoginServer(
	t *testing.T,
	options covExecutorLoginOptions,
) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/login", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if options.loginPageToken {
			fmt.Fprint(w, `<html><head>`+
				`<meta name="csrf-token" content="login-csrf">`+
				`</head></html>`)
			return
		}
		fmt.Fprint(w, "<html><head></head></html>")
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><head>`+
			`<meta name="csrf-token" content="root-csrf">`+
			`</head></html>`)
	})
	mux.HandleFunc("/lg4/captcha", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("\x89PNG\r\n\x1a\nchallenge"))
	})
	mux.HandleFunc("/do-auth/password", func(w http.ResponseWriter, _ *http.Request) {
		if options.passwordStatus != 0 &&
			options.passwordStatus != http.StatusOK {
			w.WriteHeader(options.passwordStatus)
			fmt.Fprint(w, `{"errorType":"PasswordException"}`)
			return
		}
		if options.setCookies {
			http.SetCookie(w, &http.Cookie{
				Name: "_uid", Value: "7", Path: "/",
			})
			http.SetCookie(w, &http.Cookie{
				Name: "__client_id", Value: "client-id", Path: "/",
			})
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(
			w,
			`{"username":%q,"locked":%t,"syncToken":"sync"}`,
			options.username,
			options.locked,
		)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

// covExecutorSubmissionExecutor builds the real executor over deterministic
// routes.
func covExecutorSubmissionExecutor() *submission.SubmissionExecutor {
	return submission.NewSubmissionExecutor(
		submission.NewSubmissionEncoder(),
		nil,
		submission.SubmissionRoutes{
			Submit:            "/fe/api/problem/submit/{pid}",
			SubmissionCaptcha: "/api/verify/captcha",
		},
	)
}

// covExecutorUnsetEnv removes an environment variable for one test and
// restores the previous state afterwards.
func covExecutorUnsetEnv(t *testing.T, name string) {
	t.Helper()
	value, present := os.LookupEnv(name)
	if present {
		t.Cleanup(func() { _ = os.Setenv(name, value) })
	} else {
		t.Cleanup(func() { _ = os.Unsetenv(name) })
	}
	_ = os.Unsetenv(name)
}
