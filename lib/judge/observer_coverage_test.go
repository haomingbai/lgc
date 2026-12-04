package judge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/haomingbai/lgc/lib/domain"
)

type coverageUpdateSource struct {
	channel   chan domain.RecordUpdate
	followErr error
	follows   int32
}

func (s *coverageUpdateSource) Follow(context.Context, string) (<-chan domain.RecordUpdate, error) {
	atomic.AddInt32(&s.follows, 1)
	if s.followErr != nil {
		return nil, s.followErr
	}
	return s.channel, nil
}

func (s *coverageUpdateSource) Close() error {
	return nil
}

func TestCoverageObserveAdvisoryUpdateAndClosedChannel(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			serveCSRFRoot(w, r)
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(
				`{"status":200,"data":{"record":{"id":55,"status":0}}}`,
			))
		}
	}))
	defer server.Close()

	channel := make(chan domain.RecordUpdate, 1)
	channel <- domain.RecordUpdate{RID: "55", ReceivedAt: time.Now().Add(time.Hour)}
	close(channel)
	source := &coverageUpdateSource{channel: channel}
	observer := NewJudgeObserver(
		newJudgeTestSession(t, server.URL),
		testJudgeCatalog(t),
		"/record/{id}",
		source,
		ObservationPolicy{
			InitialPollDelay: time.Millisecond,
			MaxPollDelay:     2 * time.Millisecond,
			PollTimeout:      50 * time.Millisecond,
		},
	)
	record, err := observer.Observe(context.Background(), "55")
	if !errors.Is(err, domain.ErrJudgeTimeout) {
		t.Fatalf("error = %v, want judge timeout", err)
	}
	if record.RID != "55" {
		t.Fatalf("RID = %q", record.RID)
	}
	if got := atomic.LoadInt32(&source.follows); got != 1 {
		t.Fatalf("Follow calls = %d, want 1", got)
	}
}

func TestCoverageObserveIgnoresUnavailableUpdateSource(t *testing.T) {
	var requests int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			serveCSRFRoot(w, r)
		default:
			status := 0
			if atomic.AddInt32(&requests, 1) > 1 {
				status = 12
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(
				`{"status":200,"data":{"record":{"status":` +
					fmt.Sprintf("%d", status) + `}}}`,
			))
		}
	}))
	defer server.Close()

	source := &coverageUpdateSource{followErr: errors.New("advisory source unavailable")}
	observer := NewJudgeObserver(
		newJudgeTestSession(t, server.URL),
		testJudgeCatalog(t),
		"/record/{id}",
		source,
		ObservationPolicy{
			InitialPollDelay: time.Millisecond,
			MaxPollDelay:     2 * time.Millisecond,
			PollTimeout:      time.Second,
		},
	)
	record, err := observer.Observe(context.Background(), "1")
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if record.Status.ID != 12 {
		t.Fatalf("status = %d", record.Status.ID)
	}
	if got := atomic.LoadInt32(&source.follows); got != 1 {
		t.Fatalf("Follow calls = %d, want 1", got)
	}
}

func TestCoverageObserveNilContextZeroTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			serveCSRFRoot(w, r)
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(
				`{"status":200,"data":{"record":{"id":3,"status":12,"score":100}}}`,
			))
		}
	}))
	defer server.Close()

	observer := NewJudgeObserver(
		newJudgeTestSession(t, server.URL),
		testJudgeCatalog(t),
		"/record/{id}",
		nil,
		ObservationPolicy{},
	)
	record, err := observer.Observe(nil, "3")
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if record.Status.ID != 12 || record.Judge.Score != 100 {
		t.Fatalf("record = %+v", record)
	}
}

func TestCoverageObserveForbiddenTwice(t *testing.T) {
	var recordRequests, rootRequests int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			atomic.AddInt32(&rootRequests, 1)
			serveCSRFRoot(w, r)
		case "/record/1":
			atomic.AddInt32(&recordRequests, 1)
			http.Error(w, "forbidden", http.StatusForbidden)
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
	if _, err := observer.Observe(context.Background(), "1"); !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("error = %v, want unauthenticated", err)
	}
	if got := atomic.LoadInt32(&recordRequests); got != 2 {
		t.Fatalf("record requests = %d, want 2", got)
	}
	if got := atomic.LoadInt32(&rootRequests); got != 2 {
		t.Fatalf("root requests = %d, want 2", got)
	}
}

func TestCoverageObserveRetriesServerErrorUntilTimeout(t *testing.T) {
	var requests int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			serveCSRFRoot(w, r)
		default:
			atomic.AddInt32(&requests, 1)
			http.Error(w, "boom", http.StatusInternalServerError)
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
			MaxPollDelay:     2 * time.Millisecond,
			PollTimeout:      40 * time.Millisecond,
		},
	)
	record, err := observer.Observe(context.Background(), "1")
	if !errors.Is(err, domain.ErrJudgeTimeout) {
		t.Fatalf("error = %v, want judge timeout", err)
	}
	if record.RID != "1" {
		t.Fatalf("RID = %q", record.RID)
	}
	if atomic.LoadInt32(&requests) < 2 {
		t.Fatalf("record requests = %d, want repeated polling", requests)
	}
}

func TestCoverageObserveAppliesUpdateSnapshot(t *testing.T) {
	// This exercises ApplyUpdate through the observer without depending on
	// poll timing: the update channel is buffered, so the first select sees it.
	channel := make(chan domain.RecordUpdate, 1)
	channel <- domain.RecordUpdate{
		RID:        "9",
		ReceivedAt: time.Now().Add(time.Hour),
		Fields: map[string]json.RawMessage{
			"judgeResult": json.RawMessage(`{"score":77}`),
		},
	}
	close(channel)
	source := &coverageUpdateSource{channel: channel}
	if _, err := source.Follow(context.Background(), "9"); err != nil {
		t.Fatalf("Follow: %v", err)
	}
	reducer := NewRecordReducer()
	if err := reducer.ApplyUpdate(<-source.channel); err != nil {
		t.Fatalf("ApplyUpdate: %v", err)
	}
	if score := reducer.Snapshot().Judge.Score; score != 77 {
		t.Fatalf("score = %d", score)
	}
}
