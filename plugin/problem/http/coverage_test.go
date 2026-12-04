package problemhttp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

// pluginsHTTPRegistrar records typed problem-loader registrations.
type pluginsHTTPRegistrar struct {
	descriptor port.Descriptor
	factory    port.ProblemLoaderFactory
	calls      int
}

func (*pluginsHTTPRegistrar) RegisterCaptcha(port.Descriptor, port.CaptchaFactory) error {
	return errors.New("unexpected captcha registration")
}

func (*pluginsHTTPRegistrar) RegisterSessionStore(port.Descriptor, port.SessionStoreFactory) error {
	return errors.New("unexpected session store registration")
}

func (*pluginsHTTPRegistrar) RegisterRecordUpdateSource(port.Descriptor, port.RecordUpdateSourceFactory) error {
	return errors.New("unexpected record update registration")
}

func (r *pluginsHTTPRegistrar) RegisterProblemLoader(
	descriptor port.Descriptor,
	factory port.ProblemLoaderFactory,
) error {
	r.calls++
	r.descriptor = descriptor
	r.factory = factory
	return nil
}

// pluginsHTTPRequester performs a real HTTP round trip against a test server.
type pluginsHTTPRequester struct {
	baseURL       string
	authorization string
	err           error
}

func (r *pluginsHTTPRequester) Do(
	_ context.Context,
	request port.AuthorizedRequest,
) (port.AuthorizedResponse, error) {
	if r.err != nil {
		return port.AuthorizedResponse{}, r.err
	}
	httpRequest, err := http.NewRequest(
		request.Method,
		r.baseURL+request.Path,
		bytes.NewReader(request.Body),
	)
	if err != nil {
		return port.AuthorizedResponse{}, err
	}
	for key, values := range request.Header {
		for _, value := range values {
			httpRequest.Header.Add(key, value)
		}
	}
	if r.authorization != "" {
		httpRequest.Header.Set("Authorization", r.authorization)
	}
	response, err := http.DefaultClient.Do(httpRequest)
	if err != nil {
		return port.AuthorizedResponse{}, err
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
	if err != nil {
		return port.AuthorizedResponse{}, err
	}
	return port.AuthorizedResponse{
		StatusCode: response.StatusCode,
		Header:     response.Header,
		Body:       body,
	}, nil
}

func TestCoverageProviderRegistration(t *testing.T) {
	provider := NewProvider()
	if provider == nil {
		t.Fatal("NewProvider returned nil")
	}
	descriptor := provider.Descriptor()
	if descriptor.ID != ProviderID ||
		descriptor.Version != "0.0.0" ||
		descriptor.APIVersion != APIVersion ||
		descriptor.Kind != port.ProviderProblemLoader {
		t.Fatalf("Descriptor() = %+v", descriptor)
	}

	registrar := &pluginsHTTPRegistrar{}
	if err := provider.Register(context.Background(), registrar); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if registrar.calls != 1 {
		t.Fatalf("registration calls = %d, want 1", registrar.calls)
	}
	if registrar.descriptor != descriptor {
		t.Fatalf("registered descriptor = %+v, want %+v", registrar.descriptor, descriptor)
	}
	if registrar.factory == nil {
		t.Fatal("registered factory is nil")
	}

	loader, err := registrar.factory(context.Background(), &recordingRequester{
		response: port.AuthorizedResponse{StatusCode: http.StatusOK, Body: []byte(problemJSON)},
	}, nil)
	if err != nil {
		t.Fatalf("factory: %v", err)
	}
	problem, err := loader.Load(context.Background(), "P1001")
	if err != nil {
		t.Fatalf("Load through registered factory: %v", err)
	}
	if problem.ID != "P1001" || problem.Name != "Sample Problem" {
		t.Fatalf("problem = %+v", problem)
	}

	if err := provider.Register(context.Background(), nil); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("Register(nil registrar) error = %v, want ErrPlugin", err)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	registrar.calls = 0
	if err := provider.Register(canceled, registrar); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("Register(canceled) error = %v, want ErrPlugin", err)
	}
	if registrar.calls != 0 {
		t.Fatalf("canceled Register registered %d times, want 0", registrar.calls)
	}

	registrar.calls = 0
	if err := provider.Register(nil, registrar); err != nil {
		t.Fatalf("Register(nil context) error = %v", err)
	}
	if registrar.calls != 1 {
		t.Fatalf("Register(nil context) calls = %d, want 1", registrar.calls)
	}
}

func TestCoverageNewLoaderContextHandling(t *testing.T) {
	requester := &recordingRequester{
		response: port.AuthorizedResponse{StatusCode: http.StatusOK, Body: []byte(problemJSON)},
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := NewLoader(canceled, requester, nil); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("NewLoader(canceled) error = %v, want ErrPlugin", err)
	}

	loader, err := NewLoader(nil, requester, nil)
	if err != nil {
		t.Fatalf("NewLoader(nil context): %v", err)
	}
	problem, err := loader.Load(nil, "P1001")
	if err != nil {
		t.Fatalf("Load(nil context): %v", err)
	}
	if problem.ID != "P1001" {
		t.Fatalf("problem ID = %q", problem.ID)
	}

	if _, err := loader.Load(canceled, "P1001"); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("Load(canceled) error = %v, want ErrPlugin", err)
	}
}

func TestCoverageLoadRequesterFailure(t *testing.T) {
	requester := &recordingRequester{err: errors.New("transport failure")}
	_, err := newLoader(t, requester).Load(context.Background(), "P1001")
	if !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("error = %v, want ErrPlugin", err)
	}
	if !strings.Contains(err.Error(), "transport failure") {
		t.Fatalf("error = %v, want transport cause", err)
	}
}

func TestCoverageLoadUpstreamStatusMapping(t *testing.T) {
	testCases := []struct {
		name   string
		status int
		want   error
	}{
		{"unauthorized", http.StatusUnauthorized, domain.ErrUnauthenticated},
		{"forbidden", http.StatusForbidden, domain.ErrUnauthenticated},
		{"internal error", http.StatusInternalServerError, domain.ErrMalformedUpstream},
		{"not found", http.StatusNotFound, domain.ErrMalformedUpstream},
		{"bad gateway", http.StatusBadGateway, domain.ErrMalformedUpstream},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			requester := &recordingRequester{response: port.AuthorizedResponse{
				StatusCode: testCase.status,
				Body:       []byte(`{"status":500}`),
			}}
			_, err := newLoader(t, requester).Load(context.Background(), "P1001")
			if !errors.Is(err, testCase.want) {
				t.Fatalf("error = %v, want %v", err, testCase.want)
			}
			if testCase.want == domain.ErrMalformedUpstream && errors.Is(err, domain.ErrUnauthenticated) {
				t.Fatalf("error = %v unexpectedly carries ErrUnauthenticated", err)
			}
		})
	}
}

func TestCoverageLoadEnvelopeDecoding(t *testing.T) {
	jsonHeader := http.Header{"Content-Type": []string{"application/json"}}
	htmlHeader := http.Header{"Content-Type": []string{"TEXT/HTML; charset=utf-8"}}
	testCases := []struct {
		name   string
		header http.Header
		body   string
		want   error
	}{
		{"invalid json", jsonHeader, `{"status":`, domain.ErrMalformedUpstream},
		{"empty body", jsonHeader, ``, domain.ErrMalformedUpstream},
		{"truncated data", jsonHeader, `{"status":200,"data":`, domain.ErrMalformedUpstream},
		{"envelope unauthorized", jsonHeader, `{"status":401}`, domain.ErrUnauthenticated},
		{"envelope forbidden", jsonHeader, `{"status":403}`, domain.ErrUnauthenticated},
		{"envelope server error", jsonHeader, `{"status":500}`, domain.ErrMalformedUpstream},
		{"envelope not found", jsonHeader, `{"status":404}`, domain.ErrMalformedUpstream},
		{"html media type", htmlHeader, `<html></html>`, domain.ErrMalformedUpstream},
		{"html body sniff", jsonHeader, " \r\n\t<html></html>", domain.ErrMalformedUpstream},
		{"missing problem", jsonHeader, `{"status":200,"data":{}}`, domain.ErrMalformedUpstream},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			requester := &recordingRequester{response: port.AuthorizedResponse{
				StatusCode: http.StatusOK,
				Header:     testCase.header,
				Body:       []byte(testCase.body),
			}}
			_, err := newLoader(t, requester).Load(context.Background(), "P1001")
			if !errors.Is(err, testCase.want) {
				t.Fatalf("error = %v, want %v", err, testCase.want)
			}
		})
	}
}

func TestCoverageConvertProblemNameFallback(t *testing.T) {
	payload := &problemPayload{Title: "Title from payload"}
	payload.Content.Description = "Description"
	problem, err := convertProblem("P2000", payload)
	if err != nil {
		t.Fatalf("convertProblem: %v", err)
	}
	if problem.Name != "Title from payload" {
		t.Fatalf("Name = %q, want payload title", problem.Name)
	}

	payload = &problemPayload{}
	payload.Content.Hint = "Hint only"
	problem, err = convertProblem("P2001", payload)
	if err != nil {
		t.Fatalf("convertProblem: %v", err)
	}
	if problem.Name != "P2001" {
		t.Fatalf("Name = %q, want problem ID fallback", problem.Name)
	}

	payload = &problemPayload{Title: "Title from payload"}
	payload.Content.Name = "Content name"
	problem, err = convertProblem("P2002", payload)
	if err != nil {
		t.Fatalf("convertProblem: %v", err)
	}
	if problem.Name != "Content name" {
		t.Fatalf("Name = %q, want content name precedence", problem.Name)
	}
}

func TestCoverageProblemIDValidation(t *testing.T) {
	requester := &recordingRequester{
		response: port.AuthorizedResponse{StatusCode: http.StatusOK, Body: []byte(problemJSON)},
	}
	loader := newLoader(t, requester)

	testCases := []struct {
		name      string
		problemID string
	}{
		{"too long", strings.Repeat("P", maxProblemIDBytes+1)},
		{"invalid utf8", "P1001" + string([]byte{0xff, 0xfe})},
		{"newline", "P1001\n"},
		{"carriage return", "P1001\r"},
		{"delete", "P1001\x7f"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := loader.Load(context.Background(), testCase.problemID)
			if !errors.Is(err, domain.ErrPlugin) {
				t.Fatalf("error = %v, want ErrPlugin", err)
			}
			if errors.Is(err, domain.ErrMalformedUpstream) || errors.Is(err, domain.ErrUnauthenticated) {
				t.Fatalf("error = %v carries an upstream category", err)
			}
		})
	}

	atLimit := strings.Repeat("P", maxProblemIDBytes)
	problem, err := loader.Load(context.Background(), atLimit)
	if err != nil {
		t.Fatalf("Load at ID limit: %v", err)
	}
	if problem.ID != atLimit {
		t.Fatalf("problem ID = %q", problem.ID)
	}
}

func TestCoverageConfigDecoding(t *testing.T) {
	config, err := decodeConfig(nil)
	if err != nil {
		t.Fatalf("decodeConfig(nil): %v", err)
	}
	if config.MaxResponseBytes != defaultMaxResponseBytes {
		t.Fatalf("default bound = %d, want %d", config.MaxResponseBytes, defaultMaxResponseBytes)
	}

	config, err = decodeConfig(port.ProviderConfig{})
	if err != nil || config.MaxResponseBytes != defaultMaxResponseBytes {
		t.Fatalf("decodeConfig(empty) = %+v, %v", config, err)
	}

	config, err = decodeConfig(port.ProviderConfig{"max_response_bytes": json.RawMessage("null")})
	if err != nil {
		t.Fatalf("decodeConfig(null): %v", err)
	}
	if config.MaxResponseBytes != defaultMaxResponseBytes {
		t.Fatalf("null bound = %d, want default", config.MaxResponseBytes)
	}

	if _, err := decodeConfig(port.ProviderConfig{"max_response_bytes": json.RawMessage("{")}); err == nil {
		t.Fatal("decodeConfig accepted an invalid raw value")
	}

	config, err = decodeConfig(port.ProviderConfig{
		"max_response_bytes": json.RawMessage(strconv.FormatInt(maxResponseBytesLimit, 10)),
	})
	if err != nil {
		t.Fatalf("decodeConfig(limit): %v", err)
	}
	if config.MaxResponseBytes != maxResponseBytesLimit {
		t.Fatalf("limit bound = %d, want %d", config.MaxResponseBytes, maxResponseBytesLimit)
	}

	if _, err := decodeConfig(port.ProviderConfig{
		"max_response_bytes": json.RawMessage(strconv.FormatInt(maxResponseBytesLimit+1, 10)),
	}); err == nil {
		t.Fatal("decodeConfig accepted an unreasonably large bound")
	}

	if _, err := decodeConfig(port.ProviderConfig{"max_response_bytes": json.RawMessage("-1")}); err == nil {
		t.Fatal("decodeConfig accepted a negative bound")
	}

	// The default bound is enforced during Load when no configuration is given.
	requester := &recordingRequester{response: port.AuthorizedResponse{
		StatusCode: http.StatusOK,
		Body:       bytes.Repeat([]byte(" "), int(defaultMaxResponseBytes)+1),
	}}
	loader, err := NewLoader(context.Background(), requester, nil)
	if err != nil {
		t.Fatalf("NewLoader(default bound): %v", err)
	}
	if _, err := loader.Load(context.Background(), "P1001"); !errors.Is(err, domain.ErrMalformedUpstream) {
		t.Fatalf("default bound error = %v, want ErrMalformedUpstream", err)
	}
}

func TestCoverageLoadOverHTTP(t *testing.T) {
	const token = "Bearer plugins-token"
	var sawProblemRequest atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %q, want GET", r.Method)
		}
		if got := r.URL.Query().Get("_contentOnly"); got != "1" {
			t.Errorf("_contentOnly = %q, want 1", got)
		}
		if got := r.Header.Get("X-Lentille-Request"); got != "content-only" {
			t.Errorf("X-Lentille-Request = %q", got)
		}
		if got := r.Header.Get("X-Requested-With"); got != "XMLHttpRequest" {
			t.Errorf("X-Requested-With = %q", got)
		}
		if got := r.Header.Get("Accept"); !strings.Contains(got, "application/json") {
			t.Errorf("Accept = %q", got)
		}
		if got := r.Header.Get("Referer"); got != luoguReferer {
			t.Errorf("Referer = %q, want %q", got, luoguReferer)
		}
		if r.Header.Get("Authorization") != token {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"status":401}`)
			return
		}
		switch r.URL.Path {
		case "/problem/P1001":
			sawProblemRequest.Store(true)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, problemJSON)
		case "/problem/HTML":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, "<html></html>")
		case "/problem/SNIFF":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, " \r\n<html></html>")
		case "/problem/MALFORMED":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"status":`)
		case "/problem/ENVELOPE500":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"status":500}`)
		default:
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer server.Close()

	authorized := &pluginsHTTPRequester{baseURL: server.URL, authorization: token}
	loader, err := NewLoader(context.Background(), authorized, nil)
	if err != nil {
		t.Fatalf("NewLoader: %v", err)
	}
	problem, err := loader.Load(context.Background(), "P1001")
	if err != nil {
		t.Fatalf("authorized Load: %v", err)
	}
	if problem.Name != "Sample Problem" || len(problem.Samples) != 1 {
		t.Fatalf("problem = %+v", problem)
	}
	if !sawProblemRequest.Load() {
		t.Fatal("test server never observed the problem request")
	}

	anonymous := &pluginsHTTPRequester{baseURL: server.URL}
	anonymousLoader, err := NewLoader(context.Background(), anonymous, nil)
	if err != nil {
		t.Fatalf("NewLoader(anonymous): %v", err)
	}
	if _, err := anonymousLoader.Load(context.Background(), "P1001"); !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("anonymous error = %v, want ErrUnauthenticated", err)
	}

	testCases := []struct {
		name      string
		problemID string
		want      error
	}{
		{"html media type", "HTML", domain.ErrMalformedUpstream},
		{"html body sniff", "SNIFF", domain.ErrMalformedUpstream},
		{"malformed json", "MALFORMED", domain.ErrMalformedUpstream},
		{"envelope status", "ENVELOPE500", domain.ErrMalformedUpstream},
		{"unknown status", "UNKNOWN", domain.ErrMalformedUpstream},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := loader.Load(context.Background(), testCase.problemID)
			if !errors.Is(err, testCase.want) {
				t.Fatalf("error = %v, want %v", err, testCase.want)
			}
		})
	}
}
