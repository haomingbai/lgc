package config

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/session"
)

func configCoverageNewSession(t *testing.T, baseURL string) *session.LuoguSession {
	t.Helper()
	luoguSession, err := session.NewSession(session.SessionOptions{BaseURL: baseURL})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	t.Cleanup(func() {
		_ = luoguSession.Close()
	})
	return luoguSession
}

func TestCoverageHTTPLoaderRefreshNilSession(t *testing.T) {
	loader := NewHTTPLoader()
	if loader == nil {
		t.Fatal("NewHTTPLoader returned nil")
	}
	var _ Loader = loader

	_, err := loader.Refresh(context.Background(), nil)
	if err == nil {
		t.Fatal("Refresh accepted a nil session")
	}
	if !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("error category = %v, want ErrUsage", err)
	}

	var typedNil *session.LuoguSession
	_, err = loader.Refresh(context.Background(), typedNil)
	if err == nil {
		t.Fatal("Refresh accepted a typed nil session")
	}
	if !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("typed nil error category = %v, want ErrUsage", err)
	}
}

func TestCoverageHTTPLoaderRefreshSuccess(t *testing.T) {
	requests := make(chan *http.Request, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.Clone(context.Background())
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(runtimeFixture))
	}))
	defer server.Close()

	luoguSession := configCoverageNewSession(t, server.URL)
	snapshot, err := configCoverageRefresh(luoguSession)
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	if snapshot.Source != SnapshotRuntime {
		t.Fatalf("source = %q, want %q", snapshot.Source, SnapshotRuntime)
	}
	if snapshot.ObservedAt.IsZero() {
		t.Fatal("observedAt was not set")
	}
	if route, ok := snapshot.Route("problem.show"); !ok || route != "/problem/{pid}" {
		t.Fatalf("problem route = %q ok=%v", route, ok)
	}
	if len(snapshot.Languages) != 3 {
		t.Fatalf("languages = %d, want 3", len(snapshot.Languages))
	}
	if language, ok := snapshot.Languages[5]; !ok || !language.Disabled {
		t.Fatalf("disabled language = %+v ok=%v", language, ok)
	}
	if status, ok := snapshot.Statuses[12]; !ok || !status.Terminal || status.Short != "AC" {
		t.Fatalf("status 12 = %+v ok=%v", status, ok)
	}

	select {
	case request := <-requests:
		if request.Method != http.MethodGet {
			t.Fatalf("method = %q, want GET", request.Method)
		}
		if request.URL.Path != runtimeConfigPath {
			t.Fatalf("path = %q, want %q", request.URL.Path, runtimeConfigPath)
		}
		if got := request.Header.Get("Accept"); got != "application/json, text/plain, */*" {
			t.Fatalf("Accept = %q", got)
		}
		if got := request.Header.Get("X-Requested-With"); got != "XMLHttpRequest" {
			t.Fatalf("X-Requested-With = %q", got)
		}
	default:
		t.Fatal("runtime configuration endpoint was not called")
	}
}

func configCoverageRefresh(luoguSession *session.LuoguSession) (RuntimeSnapshot, error) {
	return NewHTTPLoader().Refresh(context.Background(), luoguSession)
}

func TestCoverageHTTPLoaderRefreshStatusHandling(t *testing.T) {
	cases := []struct {
		name     string
		status   int
		body     string
		category error
	}{
		{
			name:     "unauthorized",
			status:   http.StatusUnauthorized,
			body:     "denied",
			category: domain.ErrUnauthenticated,
		},
		{
			name:     "forbidden",
			status:   http.StatusForbidden,
			body:     "denied",
			category: domain.ErrUnauthenticated,
		},
		{
			name:     "server error",
			status:   http.StatusInternalServerError,
			body:     "boom",
			category: domain.ErrMalformedUpstream,
		},
		{
			name:     "not found",
			status:   http.StatusNotFound,
			body:     "gone",
			category: domain.ErrMalformedUpstream,
		},
		{
			name:     "invalid JSON body",
			status:   http.StatusOK,
			body:     "{",
			category: domain.ErrMalformedUpstream,
		},
		{
			name:     "missing route table",
			status:   http.StatusOK,
			body:     `{"CodeLanguage":{}}`,
			category: domain.ErrMalformedUpstream,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(testCase.status)
				_, _ = w.Write([]byte(testCase.body))
			}))
			defer server.Close()

			luoguSession := configCoverageNewSession(t, server.URL)
			snapshot, err := configCoverageRefresh(luoguSession)
			if err == nil {
				t.Fatalf("Refresh succeeded with snapshot %+v", snapshot)
			}
			if !errors.Is(err, testCase.category) {
				t.Fatalf("error category = %v, want %v", err, testCase.category)
			}
			if snapshot.Source != "" || len(snapshot.Routes) != 0 {
				t.Fatalf("failed Refresh returned a partial snapshot: %+v", snapshot)
			}
		})
	}
}

func TestCoverageHTTPLoaderRefreshTransportError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(runtimeFixture))
	}))
	defer server.Close()

	luoguSession := configCoverageNewSession(t, server.URL)
	if err := luoguSession.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	_, err := configCoverageRefresh(luoguSession)
	if err == nil {
		t.Fatal("Refresh succeeded through a closed session")
	}
	if !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("error category = %v, want ErrUnauthenticated", err)
	}
}
