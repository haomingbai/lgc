package submission

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
	"github.com/haomingbai/lgc/lib/session"
)

type failingSolver struct {
	calls int
}

func (s *failingSolver) Solve(
	context.Context,
	domain.CaptchaChallenge,
) (string, error) {
	s.calls++
	return "", errors.New("solver failed")
}

type executorServer struct {
	server *httptest.Server
	mu     sync.Mutex
	posts  []map[string]any
	fetch  int
}

func newExecutorServer(
	t *testing.T,
	submitHandler func(writer http.ResponseWriter, payload map[string]any),
	challengeHandler func(writer http.ResponseWriter),
) *executorServer {
	t.Helper()
	fake := &executorServer{}
	mux := http.NewServeMux()
	mux.HandleFunc("/fe/api/problem/submit/", func(writer http.ResponseWriter, request *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(request.Body).Decode(&payload)
		fake.mu.Lock()
		fake.posts = append(fake.posts, payload)
		fake.mu.Unlock()
		submitHandler(writer, payload)
	})
	mux.HandleFunc("/api/verify/captcha", func(writer http.ResponseWriter, _ *http.Request) {
		fake.mu.Lock()
		fake.fetch++
		fake.mu.Unlock()
		challengeHandler(writer)
	})
	fake.server = httptest.NewServer(mux)
	t.Cleanup(fake.server.Close)
	return fake
}

func (f *executorServer) postBodies(t *testing.T) []map[string]any {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.posts...)
}

func (f *executorServer) challengeFetches() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.fetch
}

func testExecutor(solver port.CaptchaSolver, retries int) *SubmissionExecutor {
	executor := NewSubmissionExecutor(
		NewSubmissionEncoder(),
		solver,
		SubmissionRoutes{
			Submit:            "/fe/api/problem/submit/{pid}",
			SubmissionCaptcha: "/api/verify/captcha",
		},
	)
	executor.MaxCaptchaRetries = retries
	return executor
}

func testSubmission() Submission {
	return Submission{
		Problem:    domain.Problem{ID: "P1001"},
		LanguageID: 27,
		Code:       "int main() {}",
		EnableO2:   1,
	}
}

func captureChallenge(writer http.ResponseWriter) {
	writer.Header().Set("Content-Type", "image/jpeg")
	_, _ = writer.Write([]byte{0xFF, 0xD8, 0xFF, 0xD9})
}

func assertSubmissionPayload(t *testing.T, payload map[string]any, wantCaptcha bool) {
	t.Helper()
	if lang, _ := payload["lang"].(float64); int(lang) != 27 {
		t.Fatalf("lang = %v", payload["lang"])
	}
	if code, _ := payload["code"].(string); code != "int main() {}" {
		t.Fatalf("code = %v", payload["code"])
	}
	if o2, _ := payload["enableO2"].(float64); int(o2) != 1 {
		t.Fatalf("enableO2 = %v", payload["enableO2"])
	}
	captcha, present := payload["captcha"]
	if wantCaptcha {
		if !present || captcha != "abcd" {
			t.Fatalf("captcha = %v", captcha)
		}
	} else if present {
		t.Fatalf("unexpected captcha field: %v", captcha)
	}
}

func TestExecutorFirstPostSuccessSkipsSolver(t *testing.T) {
	fake := newExecutorServer(t, func(writer http.ResponseWriter, _ map[string]any) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(writer, `{"rid":123456}`)
	}, func(writer http.ResponseWriter) {
		t.Error("challenge was fetched on a successful first POST")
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
	if receipt.RID != "123456" || len(solver.challenges) != 0 {
		t.Fatalf("receipt = %+v, solver calls = %d", receipt, len(solver.challenges))
	}
	posts := fake.postBodies(t)
	if len(posts) != 1 {
		t.Fatalf("POST count = %d, want 1", len(posts))
	}
	assertSubmissionPayload(t, posts[0], false)
}

func TestExecutorUnauthorizedNotRetried(t *testing.T) {
	fake := newExecutorServer(t, func(writer http.ResponseWriter, _ map[string]any) {
		writer.WriteHeader(http.StatusUnauthorized)
	}, func(writer http.ResponseWriter) {
		t.Error("challenge was fetched after a 401")
	})
	solver := &fakeSolver{}
	_, err := testExecutor(solver, 2).Execute(
		context.Background(),
		newAuthenticatedTestSession(t, fake.server.URL),
		testSubmission(),
	)
	if err == nil || !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("error = %v, want ErrUnauthenticated", err)
	}
	if len(solver.challenges) != 0 || len(fake.postBodies(t)) != 1 {
		t.Fatalf("solver calls = %d, POSTs = %d", len(solver.challenges), len(fake.postBodies(t)))
	}
}

func TestExecutorForbiddenWithoutCaptchaSignalNotRetried(t *testing.T) {
	fake := newExecutorServer(t, func(writer http.ResponseWriter, _ map[string]any) {
		writer.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(writer, `{"errorType":"OtherException"}`)
	}, func(writer http.ResponseWriter) {
		t.Error("challenge was fetched without the verified CAPTCHA signal")
	})
	solver := &fakeSolver{}
	_, err := testExecutor(solver, 2).Execute(
		context.Background(),
		sessionWithoutClearCSRF{inner: newAuthenticatedTestSession(t, fake.server.URL)},
		testSubmission(),
	)
	if err == nil || !errors.Is(err, domain.ErrSubmissionRejected) {
		t.Fatalf("error = %v, want ErrSubmissionRejected", err)
	}
	if len(solver.challenges) != 0 || len(fake.postBodies(t)) != 1 {
		t.Fatalf("solver calls = %d, POSTs = %d", len(solver.challenges), len(fake.postBodies(t)))
	}
}

func TestExecutorCaptchaRetryBounds(t *testing.T) {
	cases := map[string]struct {
		override       bool
		retries        int
		wantPosts      int
		wantChallenges int
	}{
		"default one retry":        {override: false, wantPosts: 2, wantChallenges: 1},
		"explicit zero retries":    {override: true, retries: 0, wantPosts: 1, wantChallenges: 0},
		"negative clamped to zero": {override: true, retries: -1, wantPosts: 1, wantChallenges: 0},
		"two retries":              {override: true, retries: 2, wantPosts: 3, wantChallenges: 2},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			fake := newExecutorServer(t, func(writer http.ResponseWriter, _ map[string]any) {
				writer.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(writer, `{"errorType":"Luogu\\Exception\\Request\\InvalidCaptchaException"}`)
			}, captureChallenge)
			solver := &fakeSolver{}
			executor := NewSubmissionExecutor(
				NewSubmissionEncoder(),
				solver,
				SubmissionRoutes{
					Submit:            "/fe/api/problem/submit/{pid}",
					SubmissionCaptcha: "/api/verify/captcha",
				},
			)
			if testCase.override {
				executor.MaxCaptchaRetries = testCase.retries
			}
			_, err := executor.Execute(
				context.Background(),
				newAuthenticatedTestSession(t, fake.server.URL),
				testSubmission(),
			)
			if err == nil || !errors.Is(err, domain.ErrSubmissionRejected) {
				t.Fatalf("error = %v, want ErrSubmissionRejected", err)
			}
			posts := fake.postBodies(t)
			if len(posts) != testCase.wantPosts {
				t.Fatalf("POST count = %d, want %d", len(posts), testCase.wantPosts)
			}
			if got := len(solver.challenges); got != testCase.wantChallenges {
				t.Fatalf("solver calls = %d, want %d", got, testCase.wantChallenges)
			}
			if got := fake.challengeFetches(); got != testCase.wantChallenges {
				t.Fatalf("challenge fetches = %d, want %d", got, testCase.wantChallenges)
			}
			for index, payload := range posts {
				assertSubmissionPayload(t, payload, index > 0)
			}
		})
	}
}

func TestExecutorRejectsNonImageChallenge(t *testing.T) {
	fake := newExecutorServer(t, func(writer http.ResponseWriter, _ map[string]any) {
		writer.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(writer, `{"errorType":"Luogu\\Exception\\Request\\InvalidCaptchaException"}`)
	}, func(writer http.ResponseWriter) {
		writer.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(writer, `<html>not an image</html>`)
	})
	solver := &fakeSolver{}
	_, err := testExecutor(solver, 2).Execute(
		context.Background(),
		newAuthenticatedTestSession(t, fake.server.URL),
		testSubmission(),
	)
	if err == nil || !errors.Is(err, domain.ErrMalformedUpstream) {
		t.Fatalf("error = %v, want ErrMalformedUpstream", err)
	}
	if len(solver.challenges) != 0 || len(fake.postBodies(t)) != 1 {
		t.Fatalf("solver calls = %d, POSTs = %d", len(solver.challenges), len(fake.postBodies(t)))
	}
}

func TestExecutorSolverFailureIsCaptchaError(t *testing.T) {
	fake := newExecutorServer(t, func(writer http.ResponseWriter, _ map[string]any) {
		writer.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(writer, `{"errorType":"Luogu\\Exception\\Request\\InvalidCaptchaException"}`)
	}, captureChallenge)
	solver := &failingSolver{}
	_, err := testExecutor(solver, 2).Execute(
		context.Background(),
		newAuthenticatedTestSession(t, fake.server.URL),
		testSubmission(),
	)
	if err == nil || !errors.Is(err, domain.ErrCaptchaRequired) {
		t.Fatalf("error = %v, want ErrCaptchaRequired", err)
	}
	if solver.calls != 2 || len(fake.postBodies(t)) != 1 {
		t.Fatalf("solver calls = %d, POSTs = %d", solver.calls, len(fake.postBodies(t)))
	}
}

type sessionWithoutClearCSRF struct {
	inner *session.LuoguSession
}

func (s sessionWithoutClearCSRF) Do(
	ctx context.Context,
	req port.AuthorizedRequest,
) (port.AuthorizedResponse, error) {
	return s.inner.Do(ctx, req)
}

func (s sessionWithoutClearCSRF) Authenticated() bool {
	return s.inner.Authenticated()
}

func (s sessionWithoutClearCSRF) EnsureCSRF(ctx context.Context) (string, error) {
	return s.inner.EnsureCSRF(ctx)
}

func (s sessionWithoutClearCSRF) BaseURL() string {
	return s.inner.BaseURL()
}

type csrfExecutorServer struct {
	server    *httptest.Server
	mu        sync.Mutex
	csrfGets  int
	postCSRFs []string
	posts     []map[string]any
	chalCSRFs []string
}

func newCSRFExecutorServer(
	t *testing.T,
	csrfHandler func(writer http.ResponseWriter, attempt int),
	submitHandler func(writer http.ResponseWriter, attempt int, csrf string, payload map[string]any),
	challengeHandler func(writer http.ResponseWriter, csrf string),
) *csrfExecutorServer {
	t.Helper()
	fake := &csrfExecutorServer{}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/" || request.Method != http.MethodGet {
			http.NotFound(writer, request)
			return
		}
		fake.mu.Lock()
		fake.csrfGets++
		attempt := fake.csrfGets
		fake.mu.Unlock()
		csrfHandler(writer, attempt)
	})
	mux.HandleFunc("/fe/api/problem/submit/", func(writer http.ResponseWriter, request *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(request.Body).Decode(&payload)
		csrf := request.Header.Get("X-CSRF-Token")
		fake.mu.Lock()
		fake.posts = append(fake.posts, payload)
		fake.postCSRFs = append(fake.postCSRFs, csrf)
		attempt := len(fake.posts)
		fake.mu.Unlock()
		submitHandler(writer, attempt, csrf, payload)
	})
	mux.HandleFunc("/api/verify/captcha", func(writer http.ResponseWriter, request *http.Request) {
		csrf := request.Header.Get("X-CSRF-Token")
		fake.mu.Lock()
		fake.chalCSRFs = append(fake.chalCSRFs, csrf)
		fake.mu.Unlock()
		challengeHandler(writer, csrf)
	})
	fake.server = httptest.NewServer(mux)
	t.Cleanup(fake.server.Close)
	return fake
}

func writeCSRFRootPage(writer http.ResponseWriter, token string) {
	writer.Header().Set("Content-Type", "text/html")
	_, _ = io.WriteString(writer, `<html><head><meta name="csrf-token" content="`+token+`"></head></html>`)
}

func TestExecutorRefreshesStaleCSRFOnForbiddenThenSucceeds(t *testing.T) {
	fake := newCSRFExecutorServer(
		t,
		func(writer http.ResponseWriter, _ int) {
			writeCSRFRootPage(writer, "fresh-token")
		},
		func(writer http.ResponseWriter, attempt int, _ string, _ map[string]any) {
			if attempt == 1 {
				writer.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(writer, `{"errorType":"OtherException"}`)
				return
			}
			writer.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(writer, `{"rid":654321}`)
		},
		func(http.ResponseWriter, string) {
			t.Error("challenge GET happened during CSRF refresh recovery")
		},
	)
	solver := &fakeSolver{}
	sess := newAuthenticatedTestSession(t, fake.server.URL)
	receipt, err := testExecutor(solver, 1).Execute(
		context.Background(),
		sess,
		testSubmission(),
	)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if receipt.RID != "654321" {
		t.Fatalf("RID = %q, want 654321", receipt.RID)
	}
	if fake.csrfGets != 1 {
		t.Fatalf("CSRF refresh GET count = %d, want 1", fake.csrfGets)
	}
	if !slices.Equal(fake.postCSRFs, []string{"test-token", "fresh-token"}) {
		t.Fatalf("post X-CSRF-Token headers = %v, want [test-token fresh-token]", fake.postCSRFs)
	}
	if len(fake.chalCSRFs) != 0 || len(solver.challenges) != 0 {
		t.Fatalf("challenge fetches = %d, solver calls = %d", len(fake.chalCSRFs), len(solver.challenges))
	}
	token, err := sess.EnsureCSRF(context.Background())
	if err != nil || token != "fresh-token" {
		t.Fatalf("cached CSRF after refresh = %q (err=%v), want fresh-token", token, err)
	}
}

func TestExecutorRefreshesStaleCSRFOnForbiddenThenSolvesCaptcha(t *testing.T) {
	fake := newCSRFExecutorServer(
		t,
		func(writer http.ResponseWriter, _ int) {
			writeCSRFRootPage(writer, "fresh-token")
		},
		func(writer http.ResponseWriter, attempt int, _ string, _ map[string]any) {
			switch attempt {
			case 1:
				writer.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(writer, `{"errorType":"OtherException"}`)
			case 2:
				submissionCovInvalidCaptchaHandler(writer, nil)
			default:
				writer.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(writer, `{"rid":777888}`)
			}
		},
		func(writer http.ResponseWriter, _ string) {
			captureChallenge(writer)
		},
	)
	solver := &fakeSolver{}
	receipt, err := testExecutor(solver, 1).Execute(
		context.Background(),
		newAuthenticatedTestSession(t, fake.server.URL),
		testSubmission(),
	)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if receipt.RID != "777888" {
		t.Fatalf("RID = %q, want 777888", receipt.RID)
	}
	if fake.csrfGets != 1 {
		t.Fatalf("CSRF refresh GET count = %d, want 1", fake.csrfGets)
	}
	if !slices.Equal(fake.postCSRFs, []string{"test-token", "fresh-token", "fresh-token"}) {
		t.Fatalf("post X-CSRF-Token headers = %v", fake.postCSRFs)
	}
	if !slices.Equal(fake.chalCSRFs, []string{"fresh-token"}) {
		t.Fatalf("challenge X-CSRF-Token headers = %v, want [fresh-token]", fake.chalCSRFs)
	}
	if len(solver.challenges) != 1 {
		t.Fatalf("solver calls = %d, want 1", len(solver.challenges))
	}
	assertSubmissionPayload(t, fake.posts[0], false)
	assertSubmissionPayload(t, fake.posts[1], false)
	assertSubmissionPayload(t, fake.posts[2], true)
}

func TestExecutorRefreshesStaleCSRFOnceWhenForbiddenPersists(t *testing.T) {
	fake := newCSRFExecutorServer(
		t,
		func(writer http.ResponseWriter, _ int) {
			writeCSRFRootPage(writer, "fresh-token")
		},
		func(writer http.ResponseWriter, _ int, _ string, _ map[string]any) {
			writer.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(writer, `{"errorType":"OtherException"}`)
		},
		func(http.ResponseWriter, string) {
			t.Error("challenge GET happened without InvalidCaptchaException")
		},
	)
	solver := &fakeSolver{}
	_, err := testExecutor(solver, 2).Execute(
		context.Background(),
		newAuthenticatedTestSession(t, fake.server.URL),
		testSubmission(),
	)
	if !errors.Is(err, domain.ErrSubmissionRejected) {
		t.Fatalf("error = %v, want ErrSubmissionRejected", err)
	}
	if fake.csrfGets != 1 {
		t.Fatalf("CSRF refresh GET count = %d, want 1", fake.csrfGets)
	}
	if !slices.Equal(fake.postCSRFs, []string{"test-token", "fresh-token"}) {
		t.Fatalf("post X-CSRF-Token headers = %v, want [test-token fresh-token]", fake.postCSRFs)
	}
	if len(fake.chalCSRFs) != 0 || len(solver.challenges) != 0 {
		t.Fatalf("challenge fetches = %d, solver calls = %d", len(fake.chalCSRFs), len(solver.challenges))
	}
}

func TestExecutorCSRFRefreshErrorWrappedAsPreparationError(t *testing.T) {
	cases := map[string]struct {
		status              int
		wantErr             error
		wantUnauthenticated bool
	}{
		"unauthorized root": {
			status:              http.StatusUnauthorized,
			wantErr:             domain.ErrUnauthenticated,
			wantUnauthenticated: true,
		},
		"server error root": {
			status:  http.StatusInternalServerError,
			wantErr: domain.ErrMalformedUpstream,
		},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			fake := newCSRFExecutorServer(
				t,
				func(writer http.ResponseWriter, _ int) {
					writer.WriteHeader(testCase.status)
				},
				func(writer http.ResponseWriter, _ int, _ string, _ map[string]any) {
					writer.WriteHeader(http.StatusForbidden)
					_, _ = io.WriteString(writer, `{"errorType":"OtherException"}`)
				},
				func(http.ResponseWriter, string) {
					t.Error("unexpected challenge GET")
				},
			)
			_, err := testExecutor(&fakeSolver{}, 1).Execute(
				context.Background(),
				newAuthenticatedTestSession(t, fake.server.URL),
				testSubmission(),
			)
			if !errors.Is(err, testCase.wantErr) {
				t.Fatalf("error = %v, want %v", err, testCase.wantErr)
			}
			if !testCase.wantUnauthenticated && errors.Is(err, domain.ErrUnauthenticated) {
				t.Fatalf("error = %v, must not be ErrUnauthenticated", err)
			}
			if !strings.HasPrefix(err.Error(), "prepare submission: ") {
				t.Fatalf("error = %q, want prepare submission prefix", err.Error())
			}
			if fake.csrfGets != 1 || len(fake.postCSRFs) != 1 {
				t.Fatalf("csrfGets = %d, POSTs = %d", fake.csrfGets, len(fake.postCSRFs))
			}
		})
	}
}

func TestExecutorForbiddenWithoutCaptchaAfterSolvedCaptchaNotReplayed(t *testing.T) {
	fake := newCSRFExecutorServer(
		t,
		func(http.ResponseWriter, int) {
			t.Error("unexpected CSRF refresh after CAPTCHA-bearing POST")
		},
		func(writer http.ResponseWriter, attempt int, _ string, _ map[string]any) {
			if attempt == 1 {
				submissionCovInvalidCaptchaHandler(writer, nil)
				return
			}
			writer.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(writer, `{"errorType":"OtherException"}`)
		},
		func(writer http.ResponseWriter, _ string) {
			captureChallenge(writer)
		},
	)
	solver := &fakeSolver{}
	_, err := testExecutor(solver, 2).Execute(
		context.Background(),
		newAuthenticatedTestSession(t, fake.server.URL),
		testSubmission(),
	)
	if !errors.Is(err, domain.ErrSubmissionRejected) {
		t.Fatalf("error = %v, want ErrSubmissionRejected", err)
	}
	if fake.csrfGets != 0 {
		t.Fatalf("CSRF refresh GET count = %d, want 0", fake.csrfGets)
	}
	if len(fake.postCSRFs) != 2 {
		t.Fatalf("POST count = %d, want 2", len(fake.postCSRFs))
	}
	if len(fake.chalCSRFs) != 1 || len(solver.challenges) != 1 {
		t.Fatalf("challenge fetches = %d, solver calls = %d", len(fake.chalCSRFs), len(solver.challenges))
	}
}

func TestExecutorServerErrorOnInitialPostNotReplayedWithCSRFRefresh(t *testing.T) {
	fake := newCSRFExecutorServer(
		t,
		func(http.ResponseWriter, int) {
			t.Error("unexpected CSRF refresh on 5xx")
		},
		func(writer http.ResponseWriter, _ int, _ string, _ map[string]any) {
			writer.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(writer, `{"errorType":"ServerException"}`)
		},
		func(http.ResponseWriter, string) {
			t.Error("unexpected challenge GET on 5xx")
		},
	)
	_, err := testExecutor(&fakeSolver{}, 1).Execute(
		context.Background(),
		newAuthenticatedTestSession(t, fake.server.URL),
		testSubmission(),
	)
	if !errors.Is(err, domain.ErrSubmissionRejected) {
		t.Fatalf("error = %v, want ErrSubmissionRejected", err)
	}
	if fake.csrfGets != 0 || len(fake.postCSRFs) != 1 {
		t.Fatalf("csrfGets = %d, POSTs = %d", fake.csrfGets, len(fake.postCSRFs))
	}
}
