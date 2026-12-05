package executor

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/haomingbai/lgc/cmd/internal/resources"
	"github.com/haomingbai/lgc/lib/config"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/judge"
	"github.com/haomingbai/lgc/lib/port"
	"github.com/haomingbai/lgc/lib/session"
	"github.com/haomingbai/lgc/lib/submission"
)

type covExecutorSubmitServer struct {
	server      *httptest.Server
	recordCalls atomic.Int64
	submitCalls atomic.Int64

	mu       sync.Mutex
	lastBody []byte
}

func covExecutorNewSubmitServer(
	t *testing.T,
	recordStatus int,
) *covExecutorSubmitServer {
	t.Helper()
	fixture := &covExecutorSubmitServer{}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost &&
			r.URL.Path == "/fe/api/problem/submit/P1001":
			fixture.submitCalls.Add(1)
			body, _ := io.ReadAll(r.Body)
			fixture.mu.Lock()
			fixture.lastBody = body
			fixture.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"rid":"12345"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/record/12345":
			fixture.recordCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"status":200,"data":{"record":{`+
				`"id":"12345","status":%d,"language":2,"enableO2":true,`+
				`"score":100,"time":10,"memory":1024,`+
				`"detail":{"compileResult":{"success":true,"message":"ok","opt2":true},`+
				`"judgeResult":{"finishedCaseCount":5,"status":%d,`+
				`"time":10,"memory":1024,"score":100}}}}}`, recordStatus, recordStatus)
		default:
			http.NotFound(w, r)
		}
	})
	fixture.server = httptest.NewServer(handler)
	t.Cleanup(fixture.server.Close)
	return fixture
}

func (f *covExecutorSubmitServer) body() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]byte(nil), f.lastBody...)
}

type covExecutorCatalogLoader struct {
	snapshot config.RuntimeSnapshot
	err      error
}

func (l covExecutorCatalogLoader) Refresh(
	context.Context,
	port.AuthorizedRequester,
) (config.RuntimeSnapshot, error) {
	return l.snapshot, l.err
}

func covExecutorSubmitResources(
	sess *session.LuoguSession,
	store *covExecutorStore,
	catalog *config.Catalog,
	observer *judge.JudgeObserver,
	plan resources.SubmitPlan,
) *resources.ExecutionResources {
	plan.Session = sess
	plan.SessionStore = store
	plan.SubmissionBuilder = submission.NewSubmissionBuilder(catalog)
	plan.SubmissionExecutor = covExecutorSubmissionExecutor()
	plan.JudgeObserver = observer
	if plan.SourceText == "" {
		plan.SourceText = "  int main() {}  "
	}
	return &resources.ExecutionResources{
		Command: resources.CommandSubmit,
		Profile: "default",
		Submit:  &plan,
	}
}

func TestCoverageSubmitWaitsForTerminalRecord(t *testing.T) {
	fixture := covExecutorNewSubmitServer(t, 12)
	catalog := covExecutorCatalog(t)
	restored := covExecutorAuthenticatedSession(t, fixture.server.URL)
	observer := judge.NewJudgeObserver(
		restored,
		catalog,
		"/record/{id}",
		nil,
		judge.ObservationPolicy{
			InitialPollDelay: time.Millisecond,
			MaxPollDelay:     2 * time.Millisecond,
			PollTimeout:      20 * time.Millisecond,
		},
	)
	store := &covExecutorStore{}
	bundle := covExecutorSubmitResources(
		restored,
		store,
		catalog,
		observer,
		resources.SubmitPlan{
			ProblemID: "P1001",
			Language:  "C++20",
			RequestO2: true,
			Wait:      true,
		},
	)
	result, exitCode, stdout, stderr := executeBundle(t, bundle)
	if exitCode != ExitSuccess {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	data, ok := result.Data.(submitData)
	if !ok {
		t.Fatalf("data = %T", result.Data)
	}
	if data.ProblemID != "P1001" || data.RID != "12345" || !data.SubmitAccepted {
		t.Fatalf("submit data = %+v", data)
	}
	if data.LanguageID != 2 || !data.O2Requested || !data.O2Effective {
		t.Fatalf("language/O2 data = %+v", data)
	}
	if data.Status != 12 || data.Verdict != "Accepted" || !data.Terminal {
		t.Fatalf("verdict data = %+v", data)
	}
	if !data.CompileSuccess || data.Score != 100 || data.TimeMS != 10 ||
		data.MemoryKB != 1024 || data.FinishedCaseCount != 5 {
		t.Fatalf("judge data = %+v", data)
	}
	for _, expected := range []string{
		"Submitted P1001: RID 12345",
		"Language: 2, O2 requested: true, O2 effective: true",
		"Verdict: Accepted (status 12)",
		"Terminal: yes",
		"Compile: success",
		"Score: 100",
		"Time: 10 ms",
		"Memory: 1024 KB",
		"Finished cases: 5",
	} {
		if !strings.Contains(stdout, expected) {
			t.Fatalf("stdout misses %q: %q", expected, stdout)
		}
	}
	if store.saves != 1 {
		t.Fatalf("session saves = %d", store.saves)
	}
	body := fixture.body()
	var payload struct {
		Language int    `json:"lang"`
		Code     string `json:"code"`
		EnableO2 int    `json:"enableO2"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode submit body: %v (%q)", err, body)
	}
	if payload.Language != 2 || payload.EnableO2 != 1 {
		t.Fatalf("submit payload = %+v", payload)
	}
	if payload.Code != "int main() {}" {
		t.Fatalf("code was not trimmed: %q", payload.Code)
	}
}

func TestCoverageSubmitRefreshesCatalogAndBuildsCollaborators(t *testing.T) {
	fixture := covExecutorNewSubmitServer(t, 12)
	restored := covExecutorAuthenticatedSession(t, fixture.server.URL)
	catalog, err := config.NewCatalog(config.DefaultSnapshot())
	if err != nil {
		t.Fatalf("new catalog: %v", err)
	}
	snapshot := config.DefaultSnapshot()
	snapshot.Languages = map[domain.LanguageID]domain.Language{
		2: {ID: 2, Type: "cpp20", Name: "C++20", CanO2: true},
	}
	snapshot.Routes = map[string]string{
		"api.problem.submit": "/fe/api/problem/submit/{pid}",
	}
	store := &covExecutorStore{}
	bundle := &resources.ExecutionResources{
		Command: resources.CommandSubmit,
		Profile: "default",
		Submit: &resources.SubmitPlan{
			ProblemID:      "P1001",
			Language:       "C++20",
			SourceText:     "int main() {}",
			RequestO2:      true,
			Wait:           true,
			CaptchaRetries: 0,
			PollInterval:   time.Millisecond,
			JudgeTimeout:   100 * time.Millisecond,
			Session:        restored,
			SessionStore:   store,
			Catalog:        catalog,
			CatalogLoader:  covExecutorCatalogLoader{snapshot: snapshot},
		},
	}
	result, exitCode, _, stderr := executeBundle(t, bundle)
	if exitCode != ExitSuccess {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	data, ok := result.Data.(submitData)
	if !ok || data.RID != "12345" || !data.Terminal {
		t.Fatalf("submit data = %+v", result.Data)
	}
}

func TestCoverageSubmitJudgeTimeoutKeepsRID(t *testing.T) {
	fixture := covExecutorNewSubmitServer(t, 1)
	catalog := covExecutorCatalog(t)
	restored := covExecutorAuthenticatedSession(t, fixture.server.URL)
	observer := judge.NewJudgeObserver(
		restored,
		catalog,
		"/record/{id}",
		nil,
		judge.ObservationPolicy{
			InitialPollDelay: time.Millisecond,
			MaxPollDelay:     2 * time.Millisecond,
			PollTimeout:      20 * time.Millisecond,
		},
	)
	store := &covExecutorStore{}
	bundle := covExecutorSubmitResources(
		restored,
		store,
		catalog,
		observer,
		resources.SubmitPlan{
			ProblemID: "P1001",
			Language:  "C++20",
			Wait:      true,
		},
	)
	result, exitCode, stdout, stderr := executeBundle(t, bundle)
	if exitCode != ExitObservationTimeout {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	if result.OK {
		t.Fatal("timed-out observation reported OK")
	}
	if result.Error == nil || result.Error.Category != "judge_timeout" {
		t.Fatalf("result error = %+v", result.Error)
	}
	data, ok := result.Data.(submitData)
	if !ok || data.RID != "12345" {
		t.Fatalf("partial data = %+v", result.Data)
	}
	if fixture.recordCalls.Load() < 2 {
		t.Fatalf("record polls = %d", fixture.recordCalls.Load())
	}
	if !strings.Contains(stdout, "Submitted P1001: RID 12345") {
		t.Fatalf("stdout = %q", stdout)
	}
	if !strings.Contains(stderr, "judge timeout") {
		t.Fatalf("stderr = %q", stderr)
	}
}

func TestCoverageSubmitWaitDisabledReportsPending(t *testing.T) {
	fixture := covExecutorNewSubmitServer(t, 12)
	catalog := covExecutorCatalog(t)
	restored := covExecutorAuthenticatedSession(t, fixture.server.URL)
	observer := judge.NewJudgeObserver(
		restored,
		catalog,
		"/record/{id}",
		nil,
		judge.ObservationPolicy{PollTimeout: time.Millisecond},
	)
	store := &covExecutorStore{}
	bundle := covExecutorSubmitResources(
		restored,
		store,
		catalog,
		observer,
		resources.SubmitPlan{
			ProblemID: "P1001",
			Language:  "C++20",
			Wait:      false,
		},
	)
	result, exitCode, stdout, stderr := executeBundle(t, bundle)
	if exitCode != ExitSuccess {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	data, ok := result.Data.(submitData)
	if !ok || !data.Waiting || data.RID != "12345" {
		t.Fatalf("submit data = %+v", result.Data)
	}
	if fixture.recordCalls.Load() != 0 {
		t.Fatalf("observer was called %d times", fixture.recordCalls.Load())
	}
	if !strings.Contains(stdout, "Judging is still pending") {
		t.Fatalf("stdout = %q", stdout)
	}
	if store.saves != 1 {
		t.Fatalf("session saves = %d", store.saves)
	}
}

func TestCoverageSubmitWithoutObserverDoesNotWait(t *testing.T) {
	fixture := covExecutorNewSubmitServer(t, 12)
	catalog := covExecutorCatalog(t)
	restored := covExecutorAuthenticatedSession(t, fixture.server.URL)
	store := &covExecutorStore{}
	bundle := covExecutorSubmitResources(
		restored,
		store,
		catalog,
		nil,
		resources.SubmitPlan{
			ProblemID: "P1001",
			Language:  "C++20",
			Wait:      true,
		},
	)
	result, exitCode, _, stderr := executeBundle(t, bundle)
	if exitCode != ExitSuccess {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	data, ok := result.Data.(submitData)
	if !ok || data.Waiting {
		t.Fatalf("submit data = %+v", result.Data)
	}
	if data.Status != 0 || data.Verdict != "" || data.Terminal {
		t.Fatalf("waiting data should stay empty: %+v", data)
	}
}

func TestCoverageSubmitSaveWarningKeepsSuccess(t *testing.T) {
	fixture := covExecutorNewSubmitServer(t, 12)
	catalog := covExecutorCatalog(t)
	restored := covExecutorAuthenticatedSession(t, fixture.server.URL)
	store := &covExecutorStore{saveErr: fmt.Errorf("disk full")}
	bundle := covExecutorSubmitResources(
		restored,
		store,
		catalog,
		nil,
		resources.SubmitPlan{
			ProblemID: "P1001",
			Language:  "C++20",
			Wait:      false,
		},
	)
	_, exitCode, _, stderr := executeBundle(t, bundle)
	if exitCode != ExitSuccess {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	if !strings.Contains(stderr, "warning: could not save the session snapshot") {
		t.Fatalf("stderr = %q", stderr)
	}
}
