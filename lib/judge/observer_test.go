package judge

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/haomingbai/lgc/lib/config"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/session"
)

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
