package problemhttp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

type recordingRequester struct {
	request  port.AuthorizedRequest
	response port.AuthorizedResponse
	err      error
}

func (r *recordingRequester) Do(
	_ context.Context,
	request port.AuthorizedRequest,
) (port.AuthorizedResponse, error) {
	r.request = request
	return r.response, r.err
}

func testConfig(t *testing.T, values map[string]any) port.ProviderConfig {
	t.Helper()
	raw, err := json.Marshal(values)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	var config port.ProviderConfig
	if err := json.Unmarshal(raw, &config); err != nil {
		t.Fatalf("unmarshal config: %v", err)
	}
	return config
}

func newLoader(t *testing.T, requester port.AuthorizedRequester) port.ProblemLoader {
	t.Helper()
	loader, err := NewLoader(context.Background(), requester, testConfig(t, map[string]any{"max_response_bytes": 1 << 20}))
	if err != nil {
		t.Fatalf("NewLoader: %v", err)
	}
	return loader
}

const problemJSON = `{
	"status": 200,
	"data": {
		"problem": {
			"pid": "P1001",
			"title": "Sample Problem",
			"difficulty": 2,
			"tags": [1, 2, 3],
			"content": {
				"name": "Sample Problem",
				"background": "Background text",
				"description": "Description text",
				"formatI": "Input text",
				"formatO": "Output text",
				"hint": "Hint text"
			},
			"samples": [["1 2\n", "3\n"]],
			"limits": {"time": [1000], "memory": [131072]},
			"acceptLanguages": [27, 28],
			"totalSubmit": 1000,
			"totalAccepted": 500
		}
	}
}`

func TestLoadParsesProblem(t *testing.T) {
	requester := &recordingRequester{response: port.AuthorizedResponse{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       []byte(problemJSON),
	}}
	loader := newLoader(t, requester)

	problem, err := loader.Load(context.Background(), "P1001")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if problem.ID != "P1001" {
		t.Errorf("ID = %q", problem.ID)
	}
	if problem.Name != "Sample Problem" {
		t.Errorf("Name = %q", problem.Name)
	}
	if problem.Difficulty != 2 {
		t.Errorf("Difficulty = %d", problem.Difficulty)
	}
	if len(problem.Tags) != 3 {
		t.Errorf("Tags = %v", problem.Tags)
	}
	if problem.Content == nil {
		t.Fatal("Content is nil")
	}
	if problem.Content.Background != "Background text" ||
		problem.Content.Description != "Description text" ||
		problem.Content.InputFormat != "Input text" ||
		problem.Content.OutputFormat != "Output text" ||
		problem.Content.Hint != "Hint text" {
		t.Errorf("Content = %+v", *problem.Content)
	}
	if len(problem.Samples) != 1 || problem.Samples[0].Input != "1 2\n" || problem.Samples[0].Output != "3\n" {
		t.Errorf("Samples = %+v", problem.Samples)
	}
	if len(problem.Limits.TimeMS) != 1 || problem.Limits.TimeMS[0] != 1000 {
		t.Errorf("Limits.TimeMS = %v", problem.Limits.TimeMS)
	}
	if len(problem.Limits.MemoryKB) != 1 || problem.Limits.MemoryKB[0] != 131072 {
		t.Errorf("Limits.MemoryKB = %v", problem.Limits.MemoryKB)
	}
	if len(problem.AcceptLanguages) != 2 || problem.AcceptLanguages[0] != 27 || problem.AcceptLanguages[1] != 28 {
		t.Errorf("AcceptLanguages = %v", problem.AcceptLanguages)
	}
	if problem.TotalSubmit != 1000 || problem.TotalAccepted != 500 {
		t.Errorf("Totals = %d/%d", problem.TotalAccepted, problem.TotalSubmit)
	}

	if requester.request.Method != http.MethodGet {
		t.Errorf("Method = %q", requester.request.Method)
	}
	if requester.request.Path != "/problem/P1001?_contentOnly=1" {
		t.Errorf("Path = %q", requester.request.Path)
	}
	if got := requester.request.Header.Get("X-Lentille-Request"); got != "content-only" {
		t.Errorf("X-Lentille-Request = %q", got)
	}
	if got := requester.request.Header.Get("X-Requested-With"); got != "XMLHttpRequest" {
		t.Errorf("X-Requested-With = %q", got)
	}
	if got := requester.request.Header.Get("Accept"); got != "application/json, text/plain, */*" {
		t.Errorf("Accept = %q", got)
	}
}

func TestLoadEscapesProblemID(t *testing.T) {
	requester := &recordingRequester{response: port.AuthorizedResponse{
		StatusCode: http.StatusOK,
		Body:       []byte(problemJSON),
	}}
	loader := newLoader(t, requester)
	const problemID = "P1001?x=1"
	if _, err := loader.Load(context.Background(), problemID); err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := "/problem/" + url.PathEscape(problemID) + "?_contentOnly=1"
	if requester.request.Path != want {
		t.Fatalf("Path = %q, want %q", requester.request.Path, want)
	}
	if strings.Contains(requester.request.Path, "?x=1") {
		t.Fatalf("problem ID was not escaped: %q", requester.request.Path)
	}
}

func TestLoadRejectsHTML(t *testing.T) {
	requester := &recordingRequester{response: port.AuthorizedResponse{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/html; charset=utf-8"}},
		Body:       []byte("<!doctype html><html></html>"),
	}}
	loader := newLoader(t, requester)
	if _, err := loader.Load(context.Background(), "P1001"); !errors.Is(err, domain.ErrMalformedUpstream) {
		t.Fatalf("error = %v, want ErrMalformedUpstream", err)
	}
}

func TestLoadRejectsMissingProblem(t *testing.T) {
	requester := &recordingRequester{response: port.AuthorizedResponse{
		StatusCode: http.StatusOK,
		Body:       []byte(`{"status":200,"data":{}}`),
	}}
	loader := newLoader(t, requester)
	if _, err := loader.Load(context.Background(), "P1001"); !errors.Is(err, domain.ErrMalformedUpstream) {
		t.Fatalf("error = %v, want ErrMalformedUpstream", err)
	}
}

func TestLoadRejectsEmptyContent(t *testing.T) {
	requester := &recordingRequester{response: port.AuthorizedResponse{
		StatusCode: http.StatusOK,
		Body:       []byte(`{"status":200,"data":{"problem":{"pid":"P1001","content":{}}}}`),
	}}
	loader := newLoader(t, requester)
	if _, err := loader.Load(context.Background(), "P1001"); !errors.Is(err, domain.ErrMalformedUpstream) {
		t.Fatalf("error = %v, want ErrMalformedUpstream", err)
	}
}

func TestLoadUnauthorized(t *testing.T) {
	requester := &recordingRequester{response: port.AuthorizedResponse{
		StatusCode: http.StatusForbidden,
		Body:       []byte(`{"status":403}`),
	}}
	loader := newLoader(t, requester)
	if _, err := loader.Load(context.Background(), "P1001"); !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("error = %v, want ErrUnauthenticated", err)
	}
}

func TestLoadRejectsOversizedBody(t *testing.T) {
	requester := &recordingRequester{response: port.AuthorizedResponse{
		StatusCode: http.StatusOK,
		Body:       []byte(problemJSON),
	}}
	loader := mustLoader(t, requester, 16)
	if _, err := loader.Load(context.Background(), "P1001"); !errors.Is(err, domain.ErrMalformedUpstream) {
		t.Fatalf("error = %v, want ErrMalformedUpstream", err)
	}
}

func mustLoader(t *testing.T, requester port.AuthorizedRequester, bound int) port.ProblemLoader {
	t.Helper()
	loader, err := NewLoader(context.Background(), requester, testConfig(t, map[string]any{"max_response_bytes": bound}))
	if err != nil {
		t.Fatalf("NewLoader: %v", err)
	}
	return loader
}

func TestConfigValidation(t *testing.T) {
	if _, err := NewLoader(context.Background(), &recordingRequester{}, testConfig(t, map[string]any{"unknown": 1})); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("unknown field error = %v, want ErrPlugin", err)
	}
	if _, err := NewLoader(context.Background(), &recordingRequester{}, testConfig(t, map[string]any{"max_response_bytes": 0})); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("zero bound error = %v, want ErrPlugin", err)
	}
	if _, err := NewLoader(context.Background(), nil, nil); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("nil requester error = %v, want ErrPlugin", err)
	}
}

func TestLoadRequiresProblemID(t *testing.T) {
	loader := newLoader(t, &recordingRequester{})
	if _, err := loader.Load(context.Background(), ""); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("error = %v, want ErrPlugin", err)
	}
}

func TestLoadRejectsMalformedSample(t *testing.T) {
	body := strings.Replace(
		problemJSON,
		`"samples": [["1 2\n", "3\n"]]`,
		`"samples": [["only-input"]]`,
		1,
	)
	requester := &recordingRequester{response: port.AuthorizedResponse{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       []byte(body),
	}}
	_, err := newLoader(t, requester).Load(context.Background(), "P1001")
	if err == nil || !errors.Is(err, domain.ErrMalformedUpstream) {
		t.Fatalf("error = %v, want ErrMalformedUpstream", err)
	}
}

func TestLoadMapsEnvelopeAuthError(t *testing.T) {
	requester := &recordingRequester{response: port.AuthorizedResponse{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       []byte(`{"status":403,"data":{}}`),
	}}
	_, err := newLoader(t, requester).Load(context.Background(), "P1001")
	if err == nil || !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("error = %v, want ErrUnauthenticated", err)
	}
}

func TestLoadRejectsDotSegments(t *testing.T) {
	loader := newLoader(t, &recordingRequester{})
	for _, problemID := range []string{".", ".."} {
		if _, err := loader.Load(context.Background(), problemID); !errors.Is(err, domain.ErrPlugin) {
			t.Errorf("Load(%q) error = %v, want ErrPlugin", problemID, err)
		}
	}
}

type baseURLRequester struct {
	recordingRequester
	baseURL string
}

func (r *baseURLRequester) BaseURL() string {
	return r.baseURL
}

func TestLoadRefererUsesRequesterBaseURL(t *testing.T) {
	cases := []struct {
		name    string
		baseURL string
		want    string
	}{
		{"custom host", "https://mirror.example.test", "https://mirror.example.test/"},
		{"trailing slash", "https://mirror.example.test///", "https://mirror.example.test/"},
		{"empty fallback", "   ", luoguReferer},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			requester := &baseURLRequester{
				recordingRequester: recordingRequester{
					response: port.AuthorizedResponse{
						StatusCode: http.StatusOK,
						Body:       []byte(problemJSON),
					},
				},
				baseURL: tc.baseURL,
			}
			if _, err := newLoader(t, requester).Load(context.Background(), "P1001"); err != nil {
				t.Fatalf("Load: %v", err)
			}
			if got := requester.request.Header.Get("Referer"); got != tc.want {
				t.Fatalf("Referer = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestProviderValidateAndDefaultConfig(t *testing.T) {
	provider := NewProvider()
	defaults := provider.DefaultConfig()
	if defaults == nil {
		t.Fatal("DefaultConfig() returned nil")
	}
	if got := string(defaults["max_response_bytes"]); got != "4194304" {
		t.Fatalf("DefaultConfig()[max_response_bytes] = %s, want 4194304", got)
	}
	if err := provider.ValidateConfig(defaults); err != nil {
		t.Fatalf("ValidateConfig(DefaultConfig()): %v", err)
	}
	if err := provider.ValidateConfig(nil); err != nil {
		t.Fatalf("ValidateConfig(nil): %v", err)
	}
	if err := provider.ValidateConfig(testConfig(t, map[string]any{"max_response_bytes": 0})); err == nil {
		t.Fatal("ValidateConfig accepted zero max_response_bytes")
	}
	if err := provider.ValidateConfig(testConfig(t, map[string]any{"unknown": 1})); err == nil {
		t.Fatal("ValidateConfig accepted unknown field")
	}
}
