package executor

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/haomingbai/lgc/cmd/internal/resources"
	"github.com/haomingbai/lgc/lib/config"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/judge"
	"github.com/haomingbai/lgc/lib/session"
)

func TestCoverageSubmitBuilderErrors(t *testing.T) {
	fixture := covExecutorNewSubmitServer(t, 12)
	catalog := covExecutorCatalog(t)
	restored := covExecutorAuthenticatedSession(t, fixture.server.URL)

	cases := []struct {
		name     string
		plan     resources.SubmitPlan
		exit     ExitCode
		category string
	}{
		{
			name: "invalid-language",
			plan: resources.SubmitPlan{
				ProblemID: "P1001",
				Language:  "Rust",
			},
			exit:     ExitSubmission,
			category: "invalid_language",
		},
		{
			name: "disabled-language",
			plan: resources.SubmitPlan{
				ProblemID: "P1001",
				Language:  "Python",
			},
			exit:     ExitSubmission,
			category: "invalid_language",
		},
		{
			name: "o2-unsupported",
			plan: resources.SubmitPlan{
				ProblemID: "P1001",
				Language:  "C++",
				RequestO2: true,
			},
			exit:     ExitSubmission,
			category: "o2_unsupported",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			store := &covExecutorStore{}
			bundle := covExecutorSubmitResources(
				restored, store, catalog, nil, testCase.plan,
			)
			result, exitCode, _, stderr := executeBundle(t, bundle)
			if exitCode != testCase.exit {
				t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
			}
			if result.Error == nil || result.Error.Category != testCase.category {
				t.Fatalf("result error = %+v", result.Error)
			}
			if store.saves != 0 {
				t.Fatalf("failed build saved session %d times", store.saves)
			}
			if fixture.submitCalls.Load() != 0 {
				t.Fatalf("failed build reached the submit endpoint")
			}
		})
	}
}

func TestCoverageSubmitCatalogRefreshErrors(t *testing.T) {
	restored := covExecutorAuthenticatedSession(t, "http://127.0.0.1:1")
	catalog, err := config.NewCatalog(config.DefaultSnapshot())
	if err != nil {
		t.Fatalf("new catalog: %v", err)
	}

	t.Run("missing catalog and loader", func(t *testing.T) {
		bundle := &resources.ExecutionResources{
			Command: resources.CommandSubmit,
			Submit: &resources.SubmitPlan{
				ProblemID: "P1001",
				Session:   restored,
			},
		}
		_, exitCode, _, _ := executeBundle(t, bundle)
		if exitCode != ExitInternal {
			t.Fatalf("exit = %d, want internal", exitCode)
		}
	})

	t.Run("refresh failure", func(t *testing.T) {
		bundle := &resources.ExecutionResources{
			Command: resources.CommandSubmit,
			Submit: &resources.SubmitPlan{
				ProblemID: "P1001",
				Session:   restored,
				Catalog:   catalog,
				CatalogLoader: covExecutorCatalogLoader{
					err: domain.Wrap(domain.ErrUnauthenticated, "refresh", errors.New("expired")),
				},
			},
		}
		result, exitCode, _, _ := executeBundle(t, bundle)
		if exitCode != ExitAuthentication || result.Error == nil ||
			result.Error.Category != "unauthenticated" {
			t.Fatalf("result = %+v exit = %d", result, exitCode)
		}
	})

	t.Run("invalid snapshot rejected by catalog", func(t *testing.T) {
		bundle := &resources.ExecutionResources{
			Command: resources.CommandSubmit,
			Submit: &resources.SubmitPlan{
				ProblemID: "P1001",
				Session:   restored,
				Catalog:   catalog,
				CatalogLoader: covExecutorCatalogLoader{
					snapshot: config.RuntimeSnapshot{
						Routes: map[string]string{"bad": "https://other.example/path"},
					},
				},
			},
		}
		result, exitCode, _, _ := executeBundle(t, bundle)
		if exitCode != ExitSubmission || result.Error == nil ||
			result.Error.Category != "malformed_upstream" {
			t.Fatalf("result = %+v exit = %d", result, exitCode)
		}
	})
}

func TestCoverageSubmitNotAuthenticated(t *testing.T) {
	fixture := covExecutorNewSubmitServer(t, 12)
	catalog := covExecutorCatalog(t)
	empty, err := session.NewSession(session.SessionOptions{
		BaseURL: fixture.server.URL,
	})
	if err != nil {
		t.Fatalf("create empty session: %v", err)
	}
	t.Cleanup(func() { _ = empty.Close() })
	store := &covExecutorStore{}
	bundle := covExecutorSubmitResources(
		empty,
		store,
		catalog,
		nil,
		resources.SubmitPlan{
			ProblemID: "P1001",
			Language:  "C++20",
		},
	)
	result, exitCode, _, stderr := executeBundle(t, bundle)
	if exitCode != ExitAuthentication {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	if result.Error == nil || result.Error.Category != "unauthenticated" {
		t.Fatalf("result error = %+v", result.Error)
	}
	if store.saves != 1 {
		t.Fatalf("session saves = %d", store.saves)
	}
}

func TestCoverageSubmitResourcesIncomplete(t *testing.T) {
	bundle := &resources.ExecutionResources{
		Command: resources.CommandSubmit,
	}
	result, exitCode, _, _ := executeBundle(t, bundle)
	if exitCode != ExitInternal {
		t.Fatalf("exit = %d, want %d", exitCode, ExitInternal)
	}
	if result.Error == nil || result.Error.Category != "internal" {
		t.Fatalf("result error = %+v", result.Error)
	}
}

func TestCoverageApplyRecordBranches(t *testing.T) {
	data := submitData{}
	applyRecord(&data, judge.JudgeRecord{
		RID:        "99",
		LanguageID: domain.LanguageID(9),
		EnableO2:   true,
		Status: domain.RecordStatus{
			ID: 1, Name: "", Short: "Judging", Terminal: false,
		},
		Compile: judge.CompileResult{Success: true},
		Judge:   judge.JudgeResult{Score: 5, Time: 6, Memory: 7, FinishedCaseCount: 8},
	})
	if data.RID != "99" || data.LanguageID != 9 {
		t.Fatalf("fill-in data = %+v", data)
	}
	if data.Verdict != "Judging" || !data.O2Effective || !data.CompileSuccess {
		t.Fatalf("fallback data = %+v", data)
	}
	if data.Score != 5 || data.TimeMS != 6 || data.MemoryKB != 7 ||
		data.FinishedCaseCount != 8 {
		t.Fatalf("judge data = %+v", data)
	}

	applyRecord(&data, judge.JudgeRecord{
		RID:    "other",
		Status: domain.RecordStatus{ID: 12, Name: "Accepted", Terminal: true},
	})
	if data.RID != "99" || data.LanguageID != 9 {
		t.Fatalf("existing values were overwritten: %+v", data)
	}
	if data.Verdict != "Accepted" || data.Status != 12 || !data.Terminal {
		t.Fatalf("status was not updated: %+v", data)
	}
}

func TestCoverageSaveSessionMissingResources(t *testing.T) {
	executor := NewExecutorWithStreams(nil, nil, nil)
	executor.saveSession(context.Background(), "default", nil, nil)
	executor.saveSession(
		context.Background(),
		"default",
		covExecutorAuthenticatedSession(t, "http://127.0.0.1:1"),
		nil,
	)
}

func TestCoverageMaxPollDelayAndRouteOr(t *testing.T) {
	if got := maxPollDelay(10 * time.Millisecond); got != 80*time.Millisecond {
		t.Fatalf("maxPollDelay(10ms) = %v, want 80ms", got)
	}
	if got := maxPollDelay(0); got != 0 {
		t.Fatalf("maxPollDelay(0) = %v, want 0", got)
	}
	if got := maxPollDelay(-time.Second); got != -time.Second {
		t.Fatalf("maxPollDelay(-1s) = %v, want -1s", got)
	}
	large := time.Duration(1 << 62)
	if got := maxPollDelay(large); got != large {
		t.Fatalf("maxPollDelay(overflow) = %v, want %v", got, large)
	}

	snapshot := config.RuntimeSnapshot{
		Routes: map[string]string{"known": "/known", "empty": ""},
	}
	if got := routeOr(snapshot, "known", "/fallback"); got != "/known" {
		t.Fatalf("known route = %q", got)
	}
	if got := routeOr(snapshot, "missing", "/fallback"); got != "/fallback" {
		t.Fatalf("missing route = %q", got)
	}
	if got := routeOr(snapshot, "empty", "/fallback"); got != "/fallback" {
		t.Fatalf("empty route = %q", got)
	}
}
