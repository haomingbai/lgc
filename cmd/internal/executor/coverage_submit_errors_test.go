package executor

import (
	"context"
	"testing"

	"github.com/haomingbai/lgc/cmd/internal/arguments"
	"github.com/haomingbai/lgc/cmd/internal/resources"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/judge"
	"github.com/haomingbai/lgc/lib/session"
)

func TestCoverageSubmitBuilderErrors(t *testing.T) {
	fixture := covExecutorNewSubmitServer(t, 12)
	catalog := covExecutorCatalog(t)
	restored := covExecutorAuthenticatedSession(t, fixture.server.URL)

	cases := []struct {
		name       string
		invocation arguments.Invocation
		exit       ExitCode
		category   string
	}{
		{
			name: "invalid-language",
			invocation: arguments.Invocation{
				Command:     arguments.CommandSubmit,
				OutputMode:  arguments.OutputText,
				ProblemID:   "P1001",
				Language:    "Rust",
				LanguageSet: true,
			},
			exit:     ExitSubmission,
			category: "invalid_language",
		},
		{
			name: "disabled-language",
			invocation: arguments.Invocation{
				Command:     arguments.CommandSubmit,
				OutputMode:  arguments.OutputText,
				ProblemID:   "P1001",
				Language:    "Python",
				LanguageSet: true,
			},
			exit:     ExitSubmission,
			category: "invalid_language",
		},
		{
			name: "o2-unsupported",
			invocation: arguments.Invocation{
				Command:     arguments.CommandSubmit,
				OutputMode:  arguments.OutputText,
				ProblemID:   "P1001",
				Language:    "C++",
				LanguageSet: true,
				RequestO2:   true,
			},
			exit:     ExitSubmission,
			category: "o2_unsupported",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			store := &covExecutorStore{}
			bundle := covExecutorSubmitResources(
				restored, store, catalog, nil, testCase.invocation,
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
		arguments.Invocation{
			Command:     arguments.CommandSubmit,
			OutputMode:  arguments.OutputText,
			ProblemID:   "P1001",
			Language:    "C++20",
			LanguageSet: true,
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
		Invocation: arguments.Invocation{
			Command:    arguments.CommandSubmit,
			OutputMode: arguments.OutputText,
			ProblemID:  "P1001",
		},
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
	executor.saveSession(context.Background(), &resources.ExecutionResources{})
	executor.saveSession(context.Background(), &resources.ExecutionResources{
		LuoguSession: covExecutorAuthenticatedSession(t, "http://127.0.0.1:1"),
	})
}
