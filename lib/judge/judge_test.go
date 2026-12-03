package judge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/haomingbai/lgc/lib/config"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/session"
)

const fullRecordBody = `{
  "instance": "main",
  "template": "record.show",
  "status": 200,
  "data": {
    "record": {
      "id": 123456789,
      "status": 12,
      "language": 34,
      "enableO2": true,
      "detail": {
        "compileResult": {"success": true, "message": "ok", "opt2": false},
        "judgeResult": {
          "finishedCaseCount": 10,
          "status": 12,
          "time": 15,
          "memory": 2048,
          "score": 100,
          "subtasks": [{"id": 1, "score": 100}]
        }
      }
    }
  }
}`

func TestParseRecordFull(t *testing.T) {
	record, err := parseRecord([]byte(fullRecordBody), "123456789")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if record.RID != "123456789" {
		t.Fatalf("RID = %q", record.RID)
	}
	if record.Status.ID != 12 {
		t.Fatalf("status = %d", record.Status.ID)
	}
	if record.LanguageID != domain.LanguageID(34) {
		t.Fatalf("language = %d", record.LanguageID)
	}
	if !record.EnableO2 {
		t.Fatal("enableO2 should be true")
	}
	if !record.Compile.Success || record.Compile.Message != "ok" || record.Compile.O2 {
		t.Fatalf("compile = %+v", record.Compile)
	}
	if record.Judge.FinishedCaseCount != 10 || record.Judge.Score != 100 ||
		record.Judge.Time != 15 || record.Judge.Memory != 2048 ||
		record.Judge.Status != 12 {
		t.Fatalf("judge = %+v", record.Judge)
	}
	if len(record.Judge.Subtasks) != 1 {
		t.Fatalf("subtasks = %+v", record.Judge.Subtasks)
	}
	if record.ReceivedAt.IsZero() {
		t.Fatal("ReceivedAt should be set")
	}
}

func TestParseRecordPendingDoesNotImplyVerdict(t *testing.T) {
	body := `{"status":200,"data":{"record":{"status":0,"detail":{"compileResult":{"success":false,"message":""}}}}}`
	record, err := parseRecord([]byte(body), "1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if record.Status.ID != 0 {
		t.Fatalf("status = %d", record.Status.ID)
	}
	if record.Status.Terminal {
		t.Fatal("parser must not classify termination")
	}
	if record.Compile.Success {
		t.Fatal("compile success should remain false")
	}
}

func TestParseRecordRejectsMalformed(t *testing.T) {
	tests := []struct {
		name string
		body string
		rid  string
	}{
		{name: "empty", body: "", rid: "1"},
		{name: "html", body: "<html></html>", rid: "1"},
		{name: "missing data", body: `{"status":200}`, rid: "1"},
		{name: "missing status", body: `{"status":200,"data":{"record":{}}}`, rid: "1"},
		{name: "envelope status", body: `{"status":404,"data":{"record":{"status":0}}}`, rid: "1"},
		{name: "error template", body: `{"template":"error","status":200,"data":{"record":{"status":0}}}`, rid: "1"},
		{name: "id mismatch", body: `{"status":200,"data":{"record":{"id":2,"status":0}}}`, rid: "1"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := parseRecord([]byte(test.body), test.rid); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestExpandRecordRoute(t *testing.T) {
	route, err := expandRecordRoute("/record/{id}", "123")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if route != "/record/123" {
		t.Fatalf("route = %q", route)
	}
	route, err = expandRecordRoute("/record/{rid}", "a/b")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if route != "/record/a%2Fb" {
		t.Fatalf("escaped route = %q", route)
	}
	if _, err := expandRecordRoute("", "1"); err == nil {
		t.Fatal("expected error for empty route")
	}
	if _, err := expandRecordRoute("https://example.com/record/{id}", "1"); err == nil {
		t.Fatal("expected error for absolute route")
	}
}

func TestBackoffHelpers(t *testing.T) {
	if got := nextDelay(100*time.Millisecond, time.Second); got != 200*time.Millisecond {
		t.Fatalf("nextDelay = %v", got)
	}
	if got := nextDelay(800*time.Millisecond, time.Second); got != time.Second {
		t.Fatalf("nextDelay cap = %v", got)
	}
	if got := nextDelay(time.Second, time.Second); got != time.Second {
		t.Fatalf("nextDelay ceiling = %v", got)
	}
	delay := 200 * time.Millisecond
	for i := 0; i < 100; i++ {
		got := jitterDuration(delay)
		if got < delay/2 || got > delay {
			t.Fatalf("jitter %v outside [%v, %v]", got, delay/2, delay)
		}
	}
}

func pendingRecord(rid string, receivedAt time.Time) JudgeRecord {
	return JudgeRecord{
		RID:        rid,
		Status:     domain.RecordStatus{ID: 0, Type: "Waiting"},
		ReceivedAt: receivedAt,
	}
}

func terminalRecord(rid string, receivedAt time.Time) JudgeRecord {
	return JudgeRecord{
		RID:        rid,
		Status:     domain.RecordStatus{ID: 12, Type: "Accepted", Terminal: true},
		ReceivedAt: receivedAt,
	}
}

func TestReducerSnapshotReplaces(t *testing.T) {
	reducer := NewRecordReducer()
	base := time.Now()
	if err := reducer.ApplySnapshot(pendingRecord("1", base)); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	terminal := terminalRecord("1", base.Add(time.Second))
	terminal.Judge.Score = 100
	terminal.Compile.Message = "ok"
	if err := reducer.ApplySnapshot(terminal); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	got := reducer.Snapshot()
	if got.Status.ID != 12 || !got.Status.Terminal {
		t.Fatalf("status = %+v", got.Status)
	}
	if got.Judge.Score != 100 || got.Compile.Message != "ok" {
		t.Fatalf("record = %+v", got)
	}
}

func TestReducerTerminalNeverRegresses(t *testing.T) {
	reducer := NewRecordReducer()
	base := time.Now()
	if err := reducer.ApplySnapshot(terminalRecord("1", base)); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	regressive := pendingRecord("1", base.Add(time.Second))
	regressive.Compile.Message = "late pending snapshot"
	if err := reducer.ApplySnapshot(regressive); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	got := reducer.Snapshot()
	if !got.Status.Terminal || got.Status.ID != 12 {
		t.Fatalf("terminal status regressed: %+v", got.Status)
	}
	if got.Compile.Message == "late pending snapshot" {
		t.Fatal("regressive snapshot replaced terminal fields")
	}

	again := terminalRecord("1", base.Add(2*time.Second))
	again.Judge.Score = 42
	if err := reducer.ApplySnapshot(again); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if score := reducer.Snapshot().Judge.Score; score != 42 {
		t.Fatalf("newer terminal snapshot not applied, score = %d", score)
	}
}

func TestReducerUpdateRules(t *testing.T) {
	reducer := NewRecordReducer()
	base := time.Now()
	snapshot := pendingRecord("1", base)
	snapshot.LanguageID = 34
	snapshot.Judge.Subtasks = []any{map[string]any{"id": float64(1)}}
	if err := reducer.ApplySnapshot(snapshot); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	update := RecordUpdate{
		RID:        "1",
		ReceivedAt: base.Add(time.Second),
		Fields: map[string]json.RawMessage{
			"status":   json.RawMessage("1"),
			"enableO2": json.RawMessage("true"),
			"detail": json.RawMessage(
				`{"judgeResult":{"score":50,"finishedCaseCount":3}}`,
			),
		},
	}
	if err := reducer.ApplyUpdate(update); err != nil {
		t.Fatalf("update: %v", err)
	}
	got := reducer.Snapshot()
	if got.Status.ID != 1 {
		t.Fatalf("status = %d", got.Status.ID)
	}
	if !got.EnableO2 {
		t.Fatal("enableO2 not applied")
	}
	if got.Judge.Score != 50 || got.Judge.FinishedCaseCount != 3 {
		t.Fatalf("judge = %+v", got.Judge)
	}
	if got.LanguageID != domain.LanguageID(34) {
		t.Fatalf("language = %d", got.LanguageID)
	}

	stale := RecordUpdate{
		RID:        "1",
		ReceivedAt: base.Add(-time.Second),
		Fields: map[string]json.RawMessage{
			"status": json.RawMessage("2"),
		},
	}
	if err := reducer.ApplyUpdate(stale); err != nil {
		t.Fatalf("stale update: %v", err)
	}
	if status := reducer.Snapshot().Status.ID; status != 1 {
		t.Fatalf("stale update overwrote status: %d", status)
	}
}

func TestReducerUpdateCannotRegressTerminalStatus(t *testing.T) {
	reducer := NewRecordReducer()
	base := time.Now()
	if err := reducer.ApplySnapshot(terminalRecord("1", base)); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	update := RecordUpdate{
		RID:        "1",
		ReceivedAt: base.Add(time.Second),
		Fields: map[string]json.RawMessage{
			"status": json.RawMessage("0"),
		},
	}
	if err := reducer.ApplyUpdate(update); err != nil {
		t.Fatalf("update: %v", err)
	}
	got := reducer.Snapshot()
	if !got.Status.Terminal || got.Status.ID != 12 {
		t.Fatalf("terminal status regressed: %+v", got.Status)
	}
}

func TestReducerRejectsOtherRID(t *testing.T) {
	reducer := NewRecordReducer()
	base := time.Now()
	if err := reducer.ApplySnapshot(pendingRecord("1", base)); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	err := reducer.ApplyUpdate(RecordUpdate{
		RID:        "2",
		ReceivedAt: base.Add(time.Second),
		Fields: map[string]json.RawMessage{
			"status": json.RawMessage("1"),
		},
	})
	if !errors.Is(err, domain.ErrMalformedUpstream) {
		t.Fatalf("update error = %v", err)
	}
	if err := reducer.ApplySnapshot(pendingRecord("2", base.Add(time.Second))); !errors.Is(
		err, domain.ErrMalformedUpstream,
	) {
		t.Fatalf("snapshot error = %v", err)
	}
	if rid := reducer.Snapshot().RID; rid != "1" {
		t.Fatalf("RID = %q", rid)
	}
}

func TestReducerEmptyAdoptsUpdateRID(t *testing.T) {
	reducer := NewRecordReducer()
	err := reducer.ApplyUpdate(RecordUpdate{
		RID:        "9",
		ReceivedAt: time.Now(),
		Fields: map[string]json.RawMessage{
			"status": json.RawMessage("0"),
		},
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if rid := reducer.Snapshot().RID; rid != "9" {
		t.Fatalf("RID = %q", rid)
	}
}

func TestReducerSnapshotIsolation(t *testing.T) {
	reducer := NewRecordReducer()
	snapshot := pendingRecord("1", time.Now())
	snapshot.Judge.Subtasks = []any{
		map[string]any{"id": float64(1), "score": float64(100)},
	}
	if err := reducer.ApplySnapshot(snapshot); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	first := reducer.Snapshot()
	subtask, ok := first.Judge.Subtasks[0].(map[string]any)
	if !ok {
		t.Fatalf("subtask type = %T", first.Judge.Subtasks[0])
	}
	subtask["score"] = float64(0)
	second := reducer.Snapshot()
	subtask, ok = second.Judge.Subtasks[0].(map[string]any)
	if !ok {
		t.Fatalf("subtask type = %T", second.Judge.Subtasks[0])
	}
	if score, _ := subtask["score"].(float64); score != 100 {
		t.Fatalf("internal state was mutated, score = %v", subtask["score"])
	}
}

func TestReducerConcurrentAccess(t *testing.T) {
	reducer := NewRecordReducer()
	base := time.Now()
	var wait sync.WaitGroup
	for i := 0; i < 8; i++ {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			for step := 0; step < 50; step++ {
				switch index % 3 {
				case 0:
					_ = reducer.ApplySnapshot(
						terminalRecord("1", base.Add(time.Duration(step)*time.Millisecond)),
					)
				case 1:
					_ = reducer.ApplyUpdate(RecordUpdate{
						RID:        "1",
						ReceivedAt: base.Add(time.Duration(step) * time.Millisecond),
						Fields: map[string]json.RawMessage{
							"score": json.RawMessage("10"),
						},
					})
				default:
					_ = reducer.Snapshot()
				}
			}
		}(i)
	}
	wait.Wait()
	if record := reducer.Snapshot(); record.RID != "1" {
		t.Fatalf("RID = %q", record.RID)
	}
}

func testJudgeCatalog(t *testing.T) *config.Catalog {
	t.Helper()
	catalog, err := config.NewCatalog(config.RuntimeSnapshot{
		Routes: map[string]string{"record.show": "/record/{id}"},
		Statuses: map[int]domain.RecordStatus{
			0:  {ID: 0, Type: "Waiting", Name: "Waiting"},
			12: {ID: 12, Type: "Accepted", Name: "Accepted", Terminal: true},
		},
	})
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}
	return catalog
}

func serveCSRFRoot(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(
		`<html><head><meta name="csrf-token" content="test-token"></head></html>`,
	))
}

func newJudgeTestSession(t *testing.T, baseURL string) *session.LuoguSession {
	t.Helper()
	instance, err := session.NewSession(session.SessionOptions{
		BaseURL:        baseURL,
		RequestTimeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	t.Cleanup(func() { _ = instance.Close() })
	return instance
}

func TestObservePollsToTerminalStatus(t *testing.T) {
	var recordRequests int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			serveCSRFRoot(w, r)
		case "/record/123":
			if token := r.Header.Get("X-CSRF-Token"); token != "test-token" {
				t.Errorf("X-CSRF-Token = %q", token)
			}
			if got := r.Header.Get("X-Lentille-Request"); got != "content-only" {
				t.Errorf("X-Lentille-Request = %q", got)
			}
			status := 0
			if atomic.AddInt32(&recordRequests, 1) >= 2 {
				status = 12
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(
				w,
				`{"status":200,"data":{"record":{"id":123,"status":%d,`+
					`"language":27,"enableO2":true,"detail":{"judgeResult":`+
					`{"score":100,"finishedCaseCount":10}}}}}`,
				status,
			)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	observer := NewJudgeObserver(
		newJudgeTestSession(t, server.URL),
		testJudgeCatalog(t),
		"/record/{id}",
		nil,
		ObservationPolicy{
			InitialPollDelay: time.Millisecond,
			MaxPollDelay:     5 * time.Millisecond,
			PollTimeout:      3 * time.Second,
		},
	)
	record, err := observer.Observe(context.Background(), "123")
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if record.RID != "123" || record.Status.ID != 12 || !record.Status.Terminal {
		t.Fatalf("record = %+v", record)
	}
	if record.Judge.Score != 100 || record.Judge.FinishedCaseCount != 10 {
		t.Fatalf("judge = %+v", record.Judge)
	}
	if atomic.LoadInt32(&recordRequests) < 2 {
		t.Fatalf("record requests = %d", recordRequests)
	}
}

func TestObserveUnknownStatusIsMalformed(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			serveCSRFRoot(w, r)
		case "/record/1":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":200,"data":{"record":{"status":99}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	observer := NewJudgeObserver(
		newJudgeTestSession(t, server.URL),
		testJudgeCatalog(t),
		"/record/{id}",
		nil,
		ObservationPolicy{
			InitialPollDelay: time.Millisecond,
			PollTimeout:      time.Second,
		},
	)
	_, err := observer.Observe(context.Background(), "1")
	if !errors.Is(err, domain.ErrMalformedUpstream) {
		t.Fatalf("error = %v", err)
	}
}

func TestObserveRejectsUnauthenticatedRecord(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			serveCSRFRoot(w, r)
		case "/record/1":
			http.Error(w, "unauthorized", http.StatusUnauthorized)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	observer := NewJudgeObserver(
		newJudgeTestSession(t, server.URL),
		testJudgeCatalog(t),
		"/record/{id}",
		nil,
		ObservationPolicy{PollTimeout: time.Second},
	)
	_, err := observer.Observe(context.Background(), "1")
	if !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("error = %v", err)
	}
}

func TestObserveTimeoutReturnsLatestRecord(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			serveCSRFRoot(w, r)
		case "/record/777":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(
				`{"status":200,"data":{"record":{"id":777,"status":0,"language":27}}}`,
			))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	observer := NewJudgeObserver(
		newJudgeTestSession(t, server.URL),
		testJudgeCatalog(t),
		"/record/{id}",
		nil,
		ObservationPolicy{
			InitialPollDelay: time.Millisecond,
			MaxPollDelay:     5 * time.Millisecond,
			PollTimeout:      100 * time.Millisecond,
		},
	)
	record, err := observer.Observe(context.Background(), "777")
	if !errors.Is(err, domain.ErrJudgeTimeout) {
		t.Fatalf("error = %v", err)
	}
	if record.RID != "777" || record.Status.ID != 0 || record.Status.Terminal {
		t.Fatalf("record = %+v", record)
	}
	if record.Judge.Score != 0 {
		t.Fatalf("judge = %+v", record.Judge)
	}
}

func TestObserveRespectsCallerCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			serveCSRFRoot(w, r)
		case "/record/5":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(
				`{"status":200,"data":{"record":{"status":0}}}`,
			))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	observer := NewJudgeObserver(
		newJudgeTestSession(t, server.URL),
		testJudgeCatalog(t),
		"/record/{id}",
		nil,
		ObservationPolicy{PollTimeout: time.Second},
	)
	record, err := observer.Observe(ctx, "5")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v", err)
	}
	if record.RID != "5" {
		t.Fatalf("RID = %q", record.RID)
	}
}

func TestParseRecordTopLevelAggregates(t *testing.T) {
	body := `{"status":200,"data":{"record":{"status":12,"language":27,` +
		`"enableO2":true,"score":100,"time":40,"memory":1064,` +
		`"detail":{"judgeResult":{"finishedCaseCount":10,"score":0,` +
		`"time":0,"memory":0}}}}}`
	record, err := parseRecord([]byte(body), "123456789")
	if err != nil {
		t.Fatalf("parseRecord: %v", err)
	}
	if record.Judge.Score != 100 || record.Judge.Time != 40 || record.Judge.Memory != 1064 {
		t.Fatalf("judge = %+v", record.Judge)
	}
	if record.Judge.FinishedCaseCount != 10 {
		t.Fatalf("finished cases = %d", record.Judge.FinishedCaseCount)
	}
}

func TestObserveRetriesRecordAfterCSRFRefresh(t *testing.T) {
	var recordRequests, rootRequests int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			atomic.AddInt32(&rootRequests, 1)
			serveCSRFRoot(w, r)
		case "/record/123":
			if atomic.AddInt32(&recordRequests, 1) == 1 {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(
				`{"status":200,"data":{"record":{"id":123,"status":12,` +
					`"language":27,"enableO2":true,"score":100}}}`,
			))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	observer := NewJudgeObserver(
		newJudgeTestSession(t, server.URL),
		testJudgeCatalog(t),
		"/record/{id}",
		nil,
		ObservationPolicy{
			InitialPollDelay: time.Millisecond,
			MaxPollDelay:     5 * time.Millisecond,
			PollTimeout:      2 * time.Second,
		},
	)
	record, err := observer.Observe(context.Background(), "123")
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if record.Status.ID != 12 || record.Judge.Score != 100 {
		t.Fatalf("record = %+v", record)
	}
	if got := atomic.LoadInt32(&recordRequests); got != 2 {
		t.Fatalf("record requests = %d, want 2", got)
	}
	if got := atomic.LoadInt32(&rootRequests); got != 2 {
		t.Fatalf("root requests = %d, want 2", got)
	}
}
