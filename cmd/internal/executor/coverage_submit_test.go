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
	recordJSON := fmt.Sprintf(`{"status":200,"data":{"record":{`+
		`"id":"12345","status":%d,"language":2,"enableO2":true,`+
		`"score":100,"time":10,"memory":1024,`+
		`"detail":{"compileResult":{"success":true,"message":"ok","opt2":true},`+
		`"judgeResult":{"finishedCaseCount":5,"status":%d,`+
		`"time":10,"memory":1024,"score":100}}}}}`, recordStatus, recordStatus)
	return covExecutorNewSubmitServerWithRecord(t, recordJSON)
}

func covExecutorNewSubmitServerWithRecord(
	t *testing.T,
	recordJSON string,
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
			fmt.Fprint(w, recordJSON)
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

func covExecutorTerminalRecordBundle(
	t *testing.T,
	recordJSON string,
	outputJSON bool,
) *resources.ExecutionResources {
	t.Helper()
	fixture := covExecutorNewSubmitServerWithRecord(t, recordJSON)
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
	bundle := covExecutorSubmitResources(
		restored,
		&covExecutorStore{},
		catalog,
		observer,
		resources.SubmitPlan{
			ProblemID: "P1001",
			Language:  "C++20",
			Wait:      true,
		},
	)
	bundle.OutputJSON = outputJSON
	return bundle
}

func TestCoverageSubmitCompileErrorTextAndJSON(t *testing.T) {
	recordJSON := `{"status":200,"data":{"record":{` +
		`"id":"12345","status":2,"language":2,"enableO2":true,` +
		`"score":0,"time":0,"memory":0,` +
		`"detail":{"compileResult":{"success":false,"message":"syntax error\n","opt2":false},` +
		`"judgeResult":{"finishedCaseCount":0,"status":2,"time":0,"memory":0,"score":0}}}}}`

	result, exitCode, stdout, stderr := executeBundle(
		t,
		covExecutorTerminalRecordBundle(t, recordJSON, false),
	)
	if exitCode != ExitSuccess {
		t.Fatalf("text exit = %d, stderr = %s", exitCode, stderr)
	}
	data, ok := result.Data.(submitData)
	if !ok || data.Status != 2 || !data.Terminal || data.CompileSuccess ||
		data.CompileMessage != "syntax error" || data.Score != 0 {
		t.Fatalf("compile error data = %+v", result.Data)
	}
	for _, expected := range []string{
		"Verdict: Compile Error (status 2)",
		"Terminal: yes",
		"Compile: failed",
		"Compile message:\nsyntax error\n",
		"Score: 0",
	} {
		if !strings.Contains(stdout, expected) {
			t.Fatalf("text stdout misses %q: %q", expected, stdout)
		}
	}

	_, exitCode, stdout, stderr = executeBundle(
		t,
		covExecutorTerminalRecordBundle(t, recordJSON, true),
	)
	if exitCode != ExitSuccess {
		t.Fatalf("json exit = %d, stderr = %s", exitCode, stderr)
	}
	var envelope struct {
		OK   bool           `json:"ok"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(stdout), &envelope); err != nil {
		t.Fatalf("decode JSON envelope: %v (%q)", err, stdout)
	}
	if !envelope.OK {
		t.Fatalf("envelope not OK: %s", stdout)
	}
	if v, ok := envelope.Data["compile_success"]; !ok || v != false {
		t.Fatalf("compile_success = %v (present=%t), want false: %s", v, ok, stdout)
	}
	if v, ok := envelope.Data["compile_message"]; !ok || v != "syntax error" {
		t.Fatalf("compile_message = %v (present=%t), want syntax error: %s", v, ok, stdout)
	}
	if v, ok := envelope.Data["score"]; !ok || v != float64(0) {
		t.Fatalf("score = %v (present=%t), want 0: %s", v, ok, stdout)
	}
	for _, zeroKey := range []string{"time_ms", "memory_kb", "finished_case_count"} {
		if v, ok := envelope.Data[zeroKey]; !ok || v != float64(0) {
			t.Fatalf("%s = %v (present=%t), want 0: %s", zeroKey, v, ok, stdout)
		}
	}
}

func TestCoverageSubmitWrongAnswerZeroScoreTextAndJSON(t *testing.T) {
	recordJSON := `{"status":200,"data":{"record":{` +
		`"id":"12345","status":6,"language":2,"enableO2":true,` +
		`"score":0,"time":0,"memory":512,` +
		`"detail":{"compileResult":{"success":true,"message":"","opt2":true},` +
		`"judgeResult":{"finishedCaseCount":3,"status":6,"time":0,"memory":512,"score":0}}}}}`

	_, exitCode, stdout, stderr := executeBundle(
		t,
		covExecutorTerminalRecordBundle(t, recordJSON, false),
	)
	if exitCode != ExitSuccess {
		t.Fatalf("text exit = %d, stderr = %s", exitCode, stderr)
	}
	for _, expected := range []string{
		"Verdict: Wrong Answer (status 6)",
		"Terminal: yes",
		"Compile: success",
		"Score: 0",
		"Time: 0 ms",
		"Memory: 512 KB",
		"Finished cases: 3",
	} {
		if !strings.Contains(stdout, expected) {
			t.Fatalf("text stdout misses %q: %q", expected, stdout)
		}
	}

	_, exitCode, stdout, stderr = executeBundle(
		t,
		covExecutorTerminalRecordBundle(t, recordJSON, true),
	)
	if exitCode != ExitSuccess {
		t.Fatalf("json exit = %d, stderr = %s", exitCode, stderr)
	}
	var envelope struct {
		OK   bool           `json:"ok"`
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(stdout), &envelope); err != nil {
		t.Fatalf("decode JSON envelope: %v (%q)", err, stdout)
	}
	if v, ok := envelope.Data["compile_success"]; !ok || v != true {
		t.Fatalf("compile_success = %v (present=%t), want true: %s", v, ok, stdout)
	}
	if v, ok := envelope.Data["score"]; !ok || v != float64(0) {
		t.Fatalf("score = %v (present=%t), want 0: %s", v, ok, stdout)
	}
	if v, ok := envelope.Data["time_ms"]; !ok || v != float64(0) {
		t.Fatalf("time_ms = %v (present=%t), want 0: %s", v, ok, stdout)
	}
	if _, ok := envelope.Data["compile_message"]; ok {
		t.Fatalf("empty compile_message should be omitted: %s", stdout)
	}
}
