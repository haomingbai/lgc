package submission

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/haomingbai/lgc/lib/domain"
)

type scriptedSolver struct {
	solve func(context.Context, domain.CaptchaChallenge, int) (string, error)
	calls int
}

func (s *scriptedSolver) Solve(
	ctx context.Context,
	challenge domain.CaptchaChallenge,
) (string, error) {
	s.calls++
	return s.solve(ctx, challenge, s.calls)
}

func TestCoverageExecutorChallengeRouteErrors(t *testing.T) {
	cases := map[string]struct {
		route    string
		sentinel error
	}{
		"empty":           {route: "", sentinel: errEmptyRoute},
		"absolute":        {route: "https://evil.example/captcha", sentinel: errInvalidRoute},
		"scheme relative": {route: "//evil.example/captcha", sentinel: errInvalidRoute},
		"bad escape":      {route: "/captcha%zz", sentinel: errInvalidRoute},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			fake := newExecutorServer(t,
				submissionCovInvalidCaptchaHandler,
				func(http.ResponseWriter) {
					t.Error("challenge GET happened for an invalid route")
				})
			solver := &fakeSolver{}
			executor := NewSubmissionExecutor(
				NewSubmissionEncoder(),
				solver,
				SubmissionRoutes{
					Submit:            "/fe/api/problem/submit/{pid}",
					SubmissionCaptcha: testCase.route,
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
			if len(solver.challenges) != 0 {
				t.Fatalf("solver calls = %d, want 0", len(solver.challenges))
			}
		})
	}
}

func TestCoverageExecutorChallengeTransportFailure(t *testing.T) {
	fake := newExecutorServer(t,
		submissionCovInvalidCaptchaHandler,
		func(http.ResponseWriter) {
			panic(http.ErrAbortHandler)
		})
	solver := &fakeSolver{}
	_, err := testExecutor(solver, 1).Execute(
		context.Background(),
		newAuthenticatedTestSession(t, fake.server.URL),
		testSubmission(),
	)
	if err == nil || !strings.Contains(err.Error(), "fetch submission CAPTCHA") {
		t.Fatalf("error = %v, want challenge transport failure", err)
	}
	if len(solver.challenges) != 0 {
		t.Fatalf("solver calls = %d, want 0", len(solver.challenges))
	}
	if got := len(fake.postBodies(t)); got != 1 {
		t.Fatalf("POST count = %d, want 1", got)
	}
}

func TestCoverageExecutorChallengeStatusErrors(t *testing.T) {
	cases := map[string]struct {
		status int
		want   error
	}{
		"unauthorized": {status: http.StatusUnauthorized, want: domain.ErrUnauthenticated},
		"forbidden":    {status: http.StatusForbidden, want: domain.ErrUnauthenticated},
		"not found":    {status: http.StatusNotFound, want: domain.ErrCaptchaRequired},
		"server error": {status: http.StatusInternalServerError, want: domain.ErrCaptchaRequired},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			fake := newExecutorServer(t,
				submissionCovInvalidCaptchaHandler,
				func(writer http.ResponseWriter) {
					writer.WriteHeader(testCase.status)
				})
			solver := &fakeSolver{}
			_, err := testExecutor(solver, 1).Execute(
				context.Background(),
				newAuthenticatedTestSession(t, fake.server.URL),
				testSubmission(),
			)
			if !errors.Is(err, testCase.want) {
				t.Fatalf("error = %v, want %v", err, testCase.want)
			}
			if len(solver.challenges) != 0 {
				t.Fatalf("solver calls = %d, want 0", len(solver.challenges))
			}
			if got := len(fake.postBodies(t)); got != 1 {
				t.Fatalf("POST count = %d, want 1", got)
			}
		})
	}
}

func TestCoverageExecutorChallengeEmptyBody(t *testing.T) {
	cases := map[string]struct {
		contentType string
	}{
		"declared image":  {contentType: "image/png"},
		"no content type": {contentType: ""},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			fake := newExecutorServer(t,
				submissionCovInvalidCaptchaHandler,
				func(writer http.ResponseWriter) {
					if testCase.contentType != "" {
						writer.Header().Set("Content-Type", testCase.contentType)
					}
					writer.WriteHeader(http.StatusOK)
				})
			solver := &fakeSolver{}
			_, err := testExecutor(solver, 1).Execute(
				context.Background(),
				newAuthenticatedTestSession(t, fake.server.URL),
				testSubmission(),
			)
			if !errors.Is(err, domain.ErrMalformedUpstream) {
				t.Fatalf("error = %v, want ErrMalformedUpstream", err)
			}
			if !errors.Is(err, errInvalidChallenge) {
				t.Fatalf("error = %v, want errInvalidChallenge", err)
			}
			if len(solver.challenges) != 0 {
				t.Fatalf("solver calls = %d, want 0", len(solver.challenges))
			}
		})
	}
}

func TestCoverageExecutorChallengeDetectedMediaType(t *testing.T) {
	var posts int32
	jpeg := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00}
	fake := newExecutorServer(t,
		func(writer http.ResponseWriter, _ map[string]any) {
			if atomic.AddInt32(&posts, 1) == 1 {
				submissionCovInvalidCaptchaHandler(writer, nil)
				return
			}
			_, _ = io.WriteString(writer, `{"rid":321}`)
		},
		func(writer http.ResponseWriter) {
			_, _ = writer.Write(jpeg)
		})
	solver := &fakeSolver{}
	receipt, err := testExecutor(solver, 1).Execute(
		context.Background(),
		newAuthenticatedTestSession(t, fake.server.URL),
		testSubmission(),
	)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if receipt.RID != "321" {
		t.Fatalf("RID = %q, want 321", receipt.RID)
	}
	if len(solver.challenges) != 1 {
		t.Fatalf("solver calls = %d, want 1", len(solver.challenges))
	}
	challenge := solver.challenges[0]
	if challenge.Kind != domain.CaptchaSubmission {
		t.Fatalf("challenge kind = %q", challenge.Kind)
	}
	if challenge.MediaType != "image/jpeg" {
		t.Fatalf("media type = %q, want image/jpeg", challenge.MediaType)
	}
	if len(challenge.Image) != len(jpeg) {
		t.Fatalf("challenge image length = %d, want %d", len(challenge.Image), len(jpeg))
	}
	bodies := fake.postBodies(t)
	if len(bodies) != 2 {
		t.Fatalf("POST count = %d, want 2", len(bodies))
	}
	assertSubmissionPayload(t, bodies[1], true)
}

func TestCoverageExecutorRejectsUnnormalizableSolverAnswers(t *testing.T) {
	cases := map[string]string{
		"empty":     "",
		"inner tab": "a\tb",
		"control":   "a\x00b",
		"multiline": "a\nb",
		"oversized": strings.Repeat("a", 300),
	}
	for name, answer := range cases {
		t.Run(name, func(t *testing.T) {
			fake := newExecutorServer(t,
				submissionCovInvalidCaptchaHandler,
				captureChallenge)
			solver := &submissionCovFixedSolver{answer: answer}
			_, err := testExecutor(solver, 2).Execute(
				context.Background(),
				newAuthenticatedTestSession(t, fake.server.URL),
				testSubmission(),
			)
			if !errors.Is(err, domain.ErrCaptchaRequired) {
				t.Fatalf("error = %v, want ErrCaptchaRequired", err)
			}
			if got := len(fake.postBodies(t)); got != 1 {
				t.Fatalf("POST count = %d, want 1 (no retry POST after solver validation)", got)
			}
			if got := fake.challengeFetches(); got != 2 {
				t.Fatalf("challenge fetches = %d, want 2", got)
			}
		})
	}
}

func TestCoverageExecutorRetriesSolverFailureThenSucceeds(t *testing.T) {
	var posts int32
	fake := newExecutorServer(t,
		func(writer http.ResponseWriter, _ map[string]any) {
			if atomic.AddInt32(&posts, 1) == 1 {
				submissionCovInvalidCaptchaHandler(writer, nil)
				return
			}
			_, _ = io.WriteString(writer, `{"rid":789}`)
		},
		captureChallenge)
	solver := &scriptedSolver{
		solve: func(_ context.Context, _ domain.CaptchaChallenge, call int) (string, error) {
			if call == 1 {
				return "", errors.New("transient solver error")
			}
			return " abcd ", nil
		},
	}
	receipt, err := testExecutor(solver, 2).Execute(
		context.Background(),
		newAuthenticatedTestSession(t, fake.server.URL),
		testSubmission(),
	)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if receipt.RID != "789" {
		t.Fatalf("RID = %q, want 789", receipt.RID)
	}
	if solver.calls != 2 {
		t.Fatalf("solver calls = %d, want 2", solver.calls)
	}
	if got := fake.challengeFetches(); got != 2 {
		t.Fatalf("challenge fetches = %d, want 2", got)
	}
	bodies := fake.postBodies(t)
	if len(bodies) != 2 {
		t.Fatalf("POST count = %d, want 2", len(bodies))
	}
	assertSubmissionPayload(t, bodies[1], true)
}

func TestCoverageExecutorFailedSolveCountsTowardRetryBudget(t *testing.T) {
	fake := newExecutorServer(t,
		submissionCovInvalidCaptchaHandler,
		captureChallenge)
	solver := &scriptedSolver{
		solve: func(_ context.Context, _ domain.CaptchaChallenge, call int) (string, error) {
			if call == 1 {
				return "", errors.New("transient solver error")
			}
			return " abcd ", nil
		},
	}
	_, err := testExecutor(solver, 2).Execute(
		context.Background(),
		newAuthenticatedTestSession(t, fake.server.URL),
		testSubmission(),
	)
	if !errors.Is(err, domain.ErrSubmissionRejected) {
		t.Fatalf("error = %v, want ErrSubmissionRejected", err)
	}
	if !errors.Is(err, errCaptchaExhausted) {
		t.Fatalf("error = %v, want errCaptchaExhausted", err)
	}
	if solver.calls != 2 {
		t.Fatalf("solver calls = %d, want 2", solver.calls)
	}
	if got := fake.challengeFetches(); got != 2 {
		t.Fatalf("challenge fetches = %d, want 2", got)
	}
	if got := len(fake.postBodies(t)); got != 2 {
		t.Fatalf("POST count = %d, want 2", got)
	}
}

func TestCoverageExecutorStopsRetryWhenContextCanceled(t *testing.T) {
	fake := newExecutorServer(t,
		submissionCovInvalidCaptchaHandler,
		captureChallenge)
	ctx, cancel := context.WithCancel(context.Background())
	solver := &scriptedSolver{
		solve: func(callCtx context.Context, _ domain.CaptchaChallenge, _ int) (string, error) {
			cancel()
			return "", callCtx.Err()
		},
	}
	_, err := testExecutor(solver, 3).Execute(
		ctx,
		newAuthenticatedTestSession(t, fake.server.URL),
		testSubmission(),
	)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if !errors.Is(err, domain.ErrCaptchaRequired) {
		t.Fatalf("error = %v, want ErrCaptchaRequired", err)
	}
	if solver.calls != 1 {
		t.Fatalf("solver calls = %d, want 1", solver.calls)
	}
	if got := fake.challengeFetches(); got != 1 {
		t.Fatalf("challenge fetches = %d, want 1", got)
	}
	if got := len(fake.postBodies(t)); got != 1 {
		t.Fatalf("POST count = %d, want 1", got)
	}
}

func TestCoverageExecutorZeroMaxRetriesSkipsCaptchaSolve(t *testing.T) {
	fake := newExecutorServer(t,
		submissionCovInvalidCaptchaHandler,
		func(http.ResponseWriter) {
			t.Error("challenge GET happened when MaxCaptchaRetries == 0")
		})
	solver := &scriptedSolver{
		solve: func(context.Context, domain.CaptchaChallenge, int) (string, error) {
			t.Error("solver called when MaxCaptchaRetries == 0")
			return "", errors.New("unexpected solver call")
		},
	}
	_, err := testExecutor(solver, 0).Execute(
		context.Background(),
		newAuthenticatedTestSession(t, fake.server.URL),
		testSubmission(),
	)
	if !errors.Is(err, domain.ErrSubmissionRejected) {
		t.Fatalf("error = %v, want ErrSubmissionRejected", err)
	}
	if !errors.Is(err, errCaptchaExhausted) {
		t.Fatalf("error = %v, want errCaptchaExhausted", err)
	}
	if solver.calls != 0 {
		t.Fatalf("solver calls = %d, want 0", solver.calls)
	}
	if got := fake.challengeFetches(); got != 0 {
		t.Fatalf("challenge fetches = %d, want 0", got)
	}
	if got := len(fake.postBodies(t)); got != 1 {
		t.Fatalf("POST count = %d, want 1", got)
	}
}
