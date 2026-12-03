package multimodal

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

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

func baseConfig(endpoint string) map[string]any {
	return map[string]any{
		"endpoint":              endpoint,
		"model":                 "test-model",
		"api_key_ref":           "env:LGC_TEST_API_KEY",
		"timeout":               "5s",
		"max_response_bytes":    1 << 16,
		"max_answer_bytes":      64,
		"max_output_tokens":     32,
		"max_transport_retries": 1,
		"disable_thinking":      true,
	}
}

func newSolver(t *testing.T, values map[string]any) port.CaptchaSolver {
	t.Helper()
	solver, err := NewSolver(context.Background(), testConfig(t, values))
	if err != nil {
		t.Fatalf("NewSolver: %v", err)
	}
	return solver
}

func challenge() domain.CaptchaChallenge {
	return domain.CaptchaChallenge{
		Kind:      domain.CaptchaLogin,
		MediaType: "image/jpeg",
		Image:     []byte{0xff, 0xd8, 0xff, 0xe0},
	}
}

func chatReply(content string) string {
	encoded, _ := json.Marshal(content)
	return `{"choices":[{"message":{"content":` + string(encoded) + `}}]}`
}

func TestSolveSendsOpenAIRequest(t *testing.T) {
	t.Setenv("LGC_TEST_API_KEY", "test-secret")
	var (
		mu       sync.Mutex
		auth     string
		body     map[string]any
		requests int
	)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		mu.Lock()
		requests++
		auth = request.Header.Get("Authorization")
		_ = json.NewDecoder(request.Body).Decode(&body)
		mu.Unlock()
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(chatReply(`{"answer":"a1b2"}`)))
	}))
	defer server.Close()

	solver := newSolver(t, baseConfig(server.URL+"/chat/completions"))
	answer, err := solver.Solve(context.Background(), challenge())
	if err != nil {
		t.Fatalf("Solve: %v", err)
	}
	if answer != "a1b2" {
		t.Fatalf("answer = %q", answer)
	}
	mu.Lock()
	capturedAuth, capturedBody, capturedRequests := auth, body, requests
	mu.Unlock()
	if capturedAuth != "Bearer test-secret" {
		t.Fatalf("Authorization = %q", capturedAuth)
	}
	if capturedRequests != 1 {
		t.Fatalf("requests = %d, want 1", capturedRequests)
	}

	if got := capturedBody["model"]; got != "test-model" {
		t.Errorf("model = %v", got)
	}
	if got := capturedBody["max_tokens"]; got != float64(32) {
		t.Errorf("max_tokens = %v", got)
	}
	thinking, ok := capturedBody["thinking"].(map[string]any)
	if !ok || thinking["type"] != "disabled" {
		t.Errorf("thinking = %v", capturedBody["thinking"])
	}

	messages, ok := body["messages"].([]any)
	if !ok || len(messages) != 1 {
		t.Fatalf("messages = %v", body["messages"])
	}
	message := messages[0].(map[string]any)
	if message["role"] != "user" {
		t.Errorf("role = %v", message["role"])
	}
	parts := message["content"].([]any)
	if len(parts) != 2 {
		t.Fatalf("content parts = %d", len(parts))
	}
	textPart := parts[0].(map[string]any)
	if textPart["type"] != "text" || !strings.Contains(textPart["text"].(string), "CAPTCHA") {
		t.Errorf("text part = %v", textPart)
	}
	imagePart := parts[1].(map[string]any)
	if imagePart["type"] != "image_url" {
		t.Errorf("image part type = %v", imagePart["type"])
	}
	dataURI := imagePart["image_url"].(map[string]any)["url"].(string)
	const prefix = "data:image/jpeg;base64,"
	if !strings.HasPrefix(dataURI, prefix) {
		t.Fatalf("image URL does not use a JPEG data URI")
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(dataURI, prefix))
	if err != nil {
		t.Fatalf("decode image: %v", err)
	}
	if string(decoded) != string(challenge().Image) {
		t.Fatalf("image bytes changed in transit")
	}
}

func TestSolveSingleLineFallback(t *testing.T) {
	t.Setenv("LGC_TEST_API_KEY", "test-secret")
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte(chatReply("x9y8")))
	}))
	defer server.Close()

	answer, err := newSolver(t, baseConfig(server.URL)).Solve(context.Background(), challenge())
	if err != nil {
		t.Fatalf("Solve: %v", err)
	}
	if answer != "x9y8" {
		t.Fatalf("answer = %q", answer)
	}
}

func TestSolveRejectsInvalidModelOutputs(t *testing.T) {
	t.Setenv("LGC_TEST_API_KEY", "test-secret")
	cases := map[string]string{
		"prose":        "The answer is a1b2",
		"multiline":    "a1b2\nc3d4",
		"extra field":  `{"answer":"a1b2","confidence":1}`,
		"non-json obj": `{answer: a1b2}`,
		"empty":        "   ",
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
				_, _ = writer.Write([]byte(chatReply(content)))
			}))
			defer server.Close()
			values := baseConfig(server.URL)
			values["max_transport_retries"] = 0
			if _, err := newSolver(t, values).Solve(context.Background(), challenge()); !errors.Is(err, domain.ErrCaptchaRequired) {
				t.Fatalf("error = %v, want ErrCaptchaRequired", err)
			}
		})
	}
}

func TestSolveAcceptsExplicitAnswerWithDecoration(t *testing.T) {
	t.Setenv("LGC_TEST_API_KEY", "test-secret")
	cases := map[string]string{
		"code fence": "```json\n{\"answer\":\"a1b2\"}\n```",
		"trailing":   `{"answer":"a1b2"} extra`,
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
				_, _ = writer.Write([]byte(chatReply(content)))
			}))
			defer server.Close()
			values := baseConfig(server.URL)
			values["max_transport_retries"] = 0
			answer, err := newSolver(t, values).Solve(context.Background(), challenge())
			if err != nil {
				t.Fatalf("Solve: %v", err)
			}
			if answer != "a1b2" {
				t.Fatalf("answer = %q, want a1b2", answer)
			}
		})
	}
}

func TestSolveRetriesTransientStatus(t *testing.T) {
	t.Setenv("LGC_TEST_API_KEY", "test-secret")
	var (
		mu       sync.Mutex
		requests int
	)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		requests++
		current := requests
		mu.Unlock()
		if current == 1 {
			writer.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = writer.Write([]byte(chatReply("a1b2")))
	}))
	defer server.Close()

	answer, err := newSolver(t, baseConfig(server.URL)).Solve(context.Background(), challenge())
	if err != nil {
		t.Fatalf("Solve: %v", err)
	}
	mu.Lock()
	capturedRequests := requests
	mu.Unlock()
	if answer != "a1b2" || capturedRequests != 2 {
		t.Fatalf("answer = %q, requests = %d", answer, capturedRequests)
	}
}

func TestSolveStopsAfterRetryBound(t *testing.T) {
	t.Setenv("LGC_TEST_API_KEY", "test-secret")
	var (
		mu       sync.Mutex
		requests int
	)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		requests++
		mu.Unlock()
		writer.WriteHeader(http.StatusBadGateway)
	}))
	defer server.Close()

	if _, err := newSolver(t, baseConfig(server.URL)).Solve(context.Background(), challenge()); !errors.Is(err, domain.ErrCaptchaRequired) {
		t.Fatalf("error = %v, want ErrCaptchaRequired", err)
	}
	mu.Lock()
	capturedRequests := requests
	mu.Unlock()
	if capturedRequests != 2 {
		t.Fatalf("requests = %d, want 2", capturedRequests)
	}
}

func TestSolveDoesNotRetryAuthenticationFailure(t *testing.T) {
	t.Setenv("LGC_TEST_API_KEY", "test-secret")
	var (
		mu       sync.Mutex
		requests int
	)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		requests++
		mu.Unlock()
		writer.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	if _, err := newSolver(t, baseConfig(server.URL)).Solve(context.Background(), challenge()); !errors.Is(err, domain.ErrCaptchaRequired) {
		t.Fatalf("error = %v, want ErrCaptchaRequired", err)
	}
	mu.Lock()
	capturedRequests := requests
	mu.Unlock()
	if capturedRequests != 1 {
		t.Fatalf("requests = %d, want 1", capturedRequests)
	}
}

func TestSolveRejectsRedirects(t *testing.T) {
	t.Setenv("LGC_TEST_API_KEY", "test-secret")
	var (
		mu       sync.Mutex
		targeted int
	)
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		mu.Lock()
		targeted++
		mu.Unlock()
	}))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		http.Redirect(writer, request, target.URL, http.StatusFound)
	}))
	defer server.Close()

	if _, err := newSolver(t, baseConfig(server.URL)).Solve(context.Background(), challenge()); !errors.Is(err, domain.ErrCaptchaRequired) {
		t.Fatalf("error = %v, want ErrCaptchaRequired", err)
	}
	mu.Lock()
	capturedTargeted := targeted
	mu.Unlock()
	if capturedTargeted != 0 {
		t.Fatalf("redirect was followed")
	}
}

func TestSolveRejectsOversizedResponse(t *testing.T) {
	t.Setenv("LGC_TEST_API_KEY", "test-secret")
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte(chatReply("a1b2")))
	}))
	defer server.Close()
	values := baseConfig(server.URL)
	values["max_response_bytes"] = 16
	if _, err := newSolver(t, values).Solve(context.Background(), challenge()); !errors.Is(err, domain.ErrCaptchaRequired) {
		t.Fatalf("error = %v, want ErrCaptchaRequired", err)
	}
}

func TestInjectedAPIKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if got := request.Header.Get("Authorization"); got != "Bearer injected-key" {
			t.Errorf("Authorization = %q", got)
		}
		_, _ = writer.Write([]byte(chatReply("a1b2")))
	}))
	defer server.Close()
	values := baseConfig(server.URL)
	delete(values, "api_key_ref")
	values["api_key"] = "injected-key"
	if _, err := newSolver(t, values).Solve(context.Background(), challenge()); err != nil {
		t.Fatalf("Solve: %v", err)
	}
}

func TestMissingSecretNamesVariable(t *testing.T) {
	const name = "LGC_TEST_MISSING_CAPTCHA_KEY"
	previous, present := os.LookupEnv(name)
	_ = os.Unsetenv(name)
	t.Cleanup(func() {
		if present {
			_ = os.Setenv(name, previous)
			return
		}
		_ = os.Unsetenv(name)
	})
	values := baseConfig("https://example.invalid/chat/completions")
	values["api_key_ref"] = "env:" + name
	_, err := NewSolver(context.Background(), testConfig(t, values))
	if !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("error = %v, want ErrPlugin", err)
	}
	if !strings.Contains(err.Error(), name) {
		t.Fatalf("error does not name the environment variable: %v", err)
	}
}

func TestEndpointValidation(t *testing.T) {
	base := func(endpoint string) map[string]any {
		values := baseConfig(endpoint)
		values["api_key"] = "x"
		return values
	}
	for _, endpoint := range []string{
		"",
		"http://example.com/chat",
		"ftp://example.com/chat",
		"https://user:pass@example.com/chat",
		"not a url",
	} {
		if _, err := NewSolver(context.Background(), testConfig(t, base(endpoint))); !errors.Is(err, domain.ErrPlugin) {
			t.Errorf("endpoint %q: error = %v, want ErrPlugin", endpoint, err)
		}
	}
	for _, endpoint := range []string{
		"https://example.com/chat",
		"http://127.0.0.1:1234/chat",
		"http://localhost:1234/chat",
	} {
		if _, err := NewSolver(context.Background(), testConfig(t, base(endpoint))); err != nil {
			t.Errorf("endpoint %q: error = %v", endpoint, err)
		}
	}
}

func TestConfigValidation(t *testing.T) {
	cases := []map[string]any{
		{"endpoint": "https://example.com/x", "model": "m", "timeout": "5s", "unknown": 1, "api_key": "k"},
		{"model": "m", "timeout": "5s", "api_key": "k"},
		{"endpoint": "https://example.com/x", "timeout": "5s", "api_key": "k"},
		{"endpoint": "https://example.com/x", "model": "m", "api_key": "k"},
		{"endpoint": "https://example.com/x", "model": "m", "timeout": "5s", "api_key": "k", "max_response_bytes": 0},
		{"endpoint": "https://example.com/x", "model": "m", "timeout": "5s", "api_key": "k", "max_answer_bytes": -1},
		{"endpoint": "https://example.com/x", "model": "m", "timeout": "5s", "api_key": "k", "max_output_tokens": 0},
		{"endpoint": "https://example.com/x", "model": "m", "timeout": "5s", "api_key": "k", "max_transport_retries": -1},
	}
	for index, values := range cases {
		if _, err := NewSolver(context.Background(), testConfig(t, values)); !errors.Is(err, domain.ErrPlugin) {
			t.Errorf("case %d: error = %v, want ErrPlugin", index, err)
		}
	}
}

func TestEmptyChallengeRejected(t *testing.T) {
	values := baseConfig("https://example.com/x")
	values["api_key"] = "k"
	solver := newSolver(t, values)
	if _, err := solver.Solve(context.Background(), domain.CaptchaChallenge{MediaType: "image/jpeg"}); !errors.Is(err, domain.ErrCaptchaRequired) {
		t.Fatalf("error = %v, want ErrCaptchaRequired", err)
	}
	if _, err := solver.Solve(context.Background(), domain.CaptchaChallenge{Image: []byte{1}}); !errors.Is(err, domain.ErrCaptchaRequired) {
		t.Fatalf("missing media type error = %v, want ErrCaptchaRequired", err)
	}
}
