package submission

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/session"
)

// submissionCovErrorEncoder is an encoder seam that always fails.
type submissionCovErrorEncoder struct {
	err error
}

func (e submissionCovErrorEncoder) Encode(Submission, *string) ([]byte, error) {
	return nil, e.err
}

// submissionCovFixedSolver returns one fixed (possibly invalid) answer.
type submissionCovFixedSolver struct {
	answer string
}

func (s *submissionCovFixedSolver) Solve(
	context.Context,
	domain.CaptchaChallenge,
) (string, error) {
	return s.answer, nil
}

// submissionCovSessionWithoutCSRF restores an authenticated session whose
// cached CSRF token is empty, forcing EnsureCSRF to fetch the site root.
func submissionCovSessionWithoutCSRF(
	t *testing.T,
	baseURL string,
) *session.LuoguSession {
	t.Helper()
	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("parse test URL: %v", err)
	}
	envelope := fmt.Sprintf(
		`{"version":1,"user":{"account":"tester","locked":false},`+
			`"session":{"cookies":[{"name":"__client_id","value":"test",`+
			`"domain":%q,"path":"/"}]}}`,
		parsed.Hostname(),
	)
	snapshot, err := session.DecodeSessionSnapshot([]byte(envelope))
	if err != nil {
		t.Fatalf("DecodeSessionSnapshot: %v", err)
	}
	instance, err := session.RestoreSession(session.SessionOptions{
		BaseURL:        baseURL,
		RequestTimeout: 2 * time.Second,
	}, snapshot)
	if err != nil {
		t.Fatalf("RestoreSession: %v", err)
	}
	t.Cleanup(func() { _ = instance.Close() })
	return instance
}

func submissionCovInvalidCaptchaHandler(
	writer http.ResponseWriter,
	_ map[string]any,
) {
	writer.WriteHeader(http.StatusForbidden)
	_, _ = io.WriteString(
		writer,
		`{"errorType":"Luogu\\Exception\\Request\\InvalidCaptchaException"}`,
	)
}

func TestCoverageExecutorMissingEncoder(t *testing.T) {
	var nilExecutor *SubmissionExecutor
	_, err := nilExecutor.Execute(context.Background(), nil, Submission{})
	if !errors.Is(err, domain.ErrSubmissionRejected) {
		t.Fatalf("nil executor error = %v, want ErrSubmissionRejected", err)
	}
	if !errors.Is(err, errMissingEncoder) {
		t.Fatalf("nil executor error = %v, want errMissingEncoder", err)
	}

	executor := NewSubmissionExecutor(nil, nil, SubmissionRoutes{})
	_, err = executor.Execute(context.Background(), nil, Submission{})
	if !errors.Is(err, domain.ErrSubmissionRejected) {
		t.Fatalf("nil encoder error = %v, want ErrSubmissionRejected", err)
	}
}

func TestCoverageExecutorRejectsUnauthenticatedSessions(t *testing.T) {
	executor := NewSubmissionExecutor(
		NewSubmissionEncoder(),
		&fakeSolver{},
		SubmissionRoutes{
			Submit:            "/fe/api/problem/submit/{pid}",
			SubmissionCaptcha: "/api/verify/captcha",
		},
	)
	_, err := executor.Execute(context.Background(), nil, testSubmission())
	if !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("nil session error = %v, want ErrUnauthenticated", err)
	}

	var typedNil *session.LuoguSession
	_, err = executor.Execute(context.Background(), typedNil, testSubmission())
	if !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("typed nil session error = %v, want ErrUnauthenticated", err)
	}

	anonymous, err := session.NewSession(session.SessionOptions{
		BaseURL:        "http://127.0.0.1:9",
		RequestTimeout: time.Second,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	t.Cleanup(func() { _ = anonymous.Close() })
	_, err = executor.Execute(context.Background(), anonymous, testSubmission())
	if !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("anonymous session error = %v, want ErrUnauthenticated", err)
	}

	closed := newAuthenticatedTestSession(t, "http://127.0.0.1:9")
	if closeErr := closed.Close(); closeErr != nil {
		t.Fatalf("Close: %v", closeErr)
	}
	_, err = executor.Execute(context.Background(), closed, testSubmission())
	if !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("closed session error = %v, want ErrUnauthenticated", err)
	}
}

func TestCoverageExecutorSubmitRouteErrors(t *testing.T) {
	cases := map[string]struct {
		route    string
		sentinel error
	}{
		"empty":           {route: "", sentinel: errEmptyRoute},
		"absolute":        {route: "https://evil.example/submit/{pid}", sentinel: errInvalidRoute},
		"scheme relative": {route: "//evil.example/submit", sentinel: errInvalidRoute},
		"not rooted":      {route: "fe/api/problem/submit/{pid}", sentinel: errInvalidRoute},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			fake := newExecutorServer(t,
				func(http.ResponseWriter, map[string]any) {
					t.Error("submit POST happened for an invalid route")
				},
				func(http.ResponseWriter) {
					t.Error("challenge GET happened for an invalid route")
				})
			executor := NewSubmissionExecutor(
				NewSubmissionEncoder(),
				&fakeSolver{},
				SubmissionRoutes{
					Submit:            testCase.route,
					SubmissionCaptcha: "/api/verify/captcha",
				},
			)
			_, err := executor.Execute(
				context.Background(),
				newAuthenticatedTestSession(t, fake.server.URL),
				testSubmission(),
			)
			if !errors.Is(err, domain.ErrMalformedUpstream) {
				t.Fatalf("error = %v, want ErrMalformedUpstream", err)
			}
			if !errors.Is(err, testCase.sentinel) {
				t.Fatalf("error = %v, want sentinel %v", err, testCase.sentinel)
			}
			if got := len(fake.postBodies(t)); got != 0 {
				t.Fatalf("POST count = %d, want 0", got)
			}
		})
	}
}

func TestCoverageExecutorCSRFPreparationErrors(t *testing.T) {
	cases := map[string]struct {
		status              int
		wantUnauthenticated bool
	}{
		"unauthorized root page": {status: http.StatusUnauthorized, wantUnauthenticated: true},
		"server error root page": {status: http.StatusInternalServerError},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(
				func(writer http.ResponseWriter, _ *http.Request) {
					writer.WriteHeader(testCase.status)
				},
			))
			t.Cleanup(server.Close)
			executor := NewSubmissionExecutor(
				NewSubmissionEncoder(),
				&fakeSolver{},
				SubmissionRoutes{
					Submit:            "/fe/api/problem/submit/{pid}",
					SubmissionCaptcha: "/api/verify/captcha",
				},
			)
			_, err := executor.Execute(
				context.Background(),
				submissionCovSessionWithoutCSRF(t, server.URL),
				testSubmission(),
			)
			if err == nil {
				t.Fatal("Execute succeeded although CSRF preparation failed")
			}
			if testCase.wantUnauthenticated {
				if !errors.Is(err, domain.ErrUnauthenticated) {
					t.Fatalf("error = %v, want ErrUnauthenticated", err)
				}
				return
			}
			if errors.Is(err, domain.ErrUnauthenticated) {
				t.Fatalf("error = %v, must not be ErrUnauthenticated", err)
			}
			if !errors.Is(err, domain.ErrMalformedUpstream) {
				t.Fatalf("error = %v, want ErrMalformedUpstream", err)
			}
			if !strings.HasPrefix(err.Error(), "prepare submission: ") {
				t.Fatalf("error = %q, want prepare submission prefix", err)
			}
		})
	}
}

func TestCoverageExecutorEncoderFailure(t *testing.T) {
	sentinel := errors.New("encoder exploded")
	fake := newExecutorServer(t,
		func(http.ResponseWriter, map[string]any) {
			t.Error("submit POST happened although encoding failed")
		},
		func(http.ResponseWriter) {
			t.Error("challenge GET happened although encoding failed")
		})
	executor := NewSubmissionExecutor(
		submissionCovErrorEncoder{err: sentinel},
		&fakeSolver{},
		SubmissionRoutes{
			Submit:            "/fe/api/problem/submit/{pid}",
			SubmissionCaptcha: "/api/verify/captcha",
		},
	)
	_, err := executor.Execute(
		context.Background(),
		newAuthenticatedTestSession(t, fake.server.URL),
		testSubmission(),
	)
	if !errors.Is(err, sentinel) {
		t.Fatalf("error = %v, want encoder sentinel", err)
	}
	if errors.Is(err, domain.ErrSubmissionRejected) {
		t.Fatalf("encoder failure must not be categorized: %v", err)
	}
	if got := len(fake.postBodies(t)); got != 0 {
		t.Fatalf("POST count = %d, want 0", got)
	}
}

func TestCoverageExecutorSubmitTransportFailure(t *testing.T) {
	fake := newExecutorServer(t,
		func(http.ResponseWriter, map[string]any) {
			t.Error("unexpected submit POST")
		},
		func(http.ResponseWriter) {
			t.Error("unexpected challenge GET")
		})
	instance := newAuthenticatedTestSession(t, fake.server.URL)
	fake.server.Close()

	solver := &fakeSolver{}
	_, err := testExecutor(solver, 1).Execute(
		context.Background(),
		instance,
		testSubmission(),
	)
	if err == nil || !strings.Contains(err.Error(), "submit problem") {
		t.Fatalf("error = %v, want submit transport failure", err)
	}
	if len(solver.challenges) != 0 {
		t.Fatalf("solver calls = %d, want 0", len(solver.challenges))
	}
}

func TestCoverageExecutorMalformedSuccessResponse(t *testing.T) {
	cases := map[string]string{
		"html body":     "<html>accepted?</html>",
		"empty object":  `{}`,
		"zero rid":      `{"rid":0}`,
		"null rid":      `{"rid":null}`,
		"boolean rid":   `{"rid":true}`,
		"trailing text": `{"rid":123} trailing`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			fake := newExecutorServer(t,
				func(writer http.ResponseWriter, _ map[string]any) {
					writer.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(writer, body)
				},
				func(http.ResponseWriter) {
					t.Error("challenge GET happened after a 200 response")
				})
			_, err := testExecutor(&fakeSolver{}, 1).Execute(
				context.Background(),
				newAuthenticatedTestSession(t, fake.server.URL),
				testSubmission(),
			)
			if !errors.Is(err, domain.ErrMalformedUpstream) {
				t.Fatalf("error = %v, want ErrMalformedUpstream", err)
			}
			if got := len(fake.postBodies(t)); got != 1 {
				t.Fatalf("POST count = %d, want 1", got)
			}
		})
	}
}

func TestCoverageExecutorMissingCaptchaSolver(t *testing.T) {
	fake := newExecutorServer(t,
		submissionCovInvalidCaptchaHandler,
		func(http.ResponseWriter) {
			t.Error("challenge GET happened without a solver")
		})
	_, err := testExecutor(nil, 1).Execute(
		context.Background(),
		newAuthenticatedTestSession(t, fake.server.URL),
		testSubmission(),
	)
	if !errors.Is(err, domain.ErrCaptchaRequired) {
		t.Fatalf("error = %v, want ErrCaptchaRequired", err)
	}
	if !errors.Is(err, errNoSolver) {
		t.Fatalf("error = %v, want errNoSolver", err)
	}
	if got := len(fake.postBodies(t)); got != 1 {
		t.Fatalf("POST count = %d, want 1", got)
	}
	if got := fake.challengeFetches(); got != 0 {
		t.Fatalf("challenge fetches = %d, want 0", got)
	}
}
