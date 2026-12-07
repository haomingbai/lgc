package multimodal

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
	"github.com/haomingbai/lgc/plugin/internal/pluginutil"
)

func TestSolveSendsResponsesRequest(t *testing.T) {
	t.Parallel()

	var capturedPath string
	var capturedAuth string
	var capturedBody responsesRequest

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		capturedAuth = r.Header.Get("Authorization")
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		if err := json.Unmarshal(raw, &capturedBody); err != nil {
			t.Fatalf("decode responses body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{
			"output": [
				{"type": "reasoning", "content": [{"type": "reasoning_text", "text": "thinking"}]},
				{"type": "message", "content": [{"type": "output_text", "text": "{\"answer\":\"r3sp\"}"}]}
			]
		}`)
	}))
	defer server.Close()

	solver, err := NewSolver(context.Background(), port.ProviderConfig{
		"base_url": pluginutil.MarshalRaw(server.URL),
		"api":      pluginutil.MarshalRaw(APIResponses),
		"model":    pluginutil.MarshalRaw("deepseek-flash"),
		"api_key":  pluginutil.MarshalRaw("secret-key"),
		"timeout":  pluginutil.MarshalRaw("5s"),
	})
	if err != nil {
		t.Fatalf("NewSolver: %v", err)
	}

	answer, err := solver.Solve(context.Background(), domain.CaptchaChallenge{
		Image:     []byte("fake-jpeg"),
		MediaType: "image/jpeg",
	})
	if err != nil {
		t.Fatalf("Solve: %v", err)
	}
	if answer != "r3sp" {
		t.Fatalf("answer = %q, want r3sp", answer)
	}
	if capturedPath != "/responses" {
		t.Fatalf("path = %q, want /responses", capturedPath)
	}
	if capturedAuth != "Bearer secret-key" {
		t.Fatalf("Authorization = %q, want Bearer secret-key", capturedAuth)
	}
	if capturedBody.Reasoning == nil || capturedBody.Reasoning.Effort != "none" {
		t.Fatalf("reasoning = %+v, want effort=none", capturedBody.Reasoning)
	}
	if capturedBody.Text == nil || capturedBody.Text.Format.Type != "json_object" {
		t.Fatalf("text = %+v, want json_object", capturedBody.Text)
	}
	if len(capturedBody.Input) != 1 || len(capturedBody.Input[0].Content) != 2 {
		t.Fatalf("input = %+v, want 1 message with 2 content parts", capturedBody.Input)
	}
	if capturedBody.Input[0].Content[1].Type != "input_image" ||
		!strings.HasPrefix(capturedBody.Input[0].Content[1].ImageURL, "data:image/jpeg;base64,") {
		t.Fatalf("image content = %+v", capturedBody.Input[0].Content[1])
	}
}

func TestSolveSendsAnthropicsRequest(t *testing.T) {
	t.Parallel()

	var capturedPath string
	var capturedKey string
	var capturedVersion string
	var capturedBody anthropicRequest

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		capturedKey = r.Header.Get("x-api-key")
		capturedVersion = r.Header.Get("anthropic-version")
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		if err := json.Unmarshal(raw, &capturedBody); err != nil {
			t.Fatalf("decode anthropic body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{
			"content": [
				{"type": "thinking", "thinking": "hmm"},
				{"type": "text", "text": "{\"answer\":\"anth\"}"}
			]
		}`)
	}))
	defer server.Close()

	solver, err := NewSolver(context.Background(), port.ProviderConfig{
		"base_url": pluginutil.MarshalRaw(server.URL),
		"api":      pluginutil.MarshalRaw(APIAnthropics),
		"model":    pluginutil.MarshalRaw("claude-sonnet"),
		"api_key":  pluginutil.MarshalRaw("anth-key"),
		"timeout":  pluginutil.MarshalRaw("5s"),
	})
	if err != nil {
		t.Fatalf("NewSolver: %v", err)
	}

	answer, err := solver.Solve(context.Background(), domain.CaptchaChallenge{
		Image:     []byte("fake-png"),
		MediaType: "image/png",
	})
	if err != nil {
		t.Fatalf("Solve: %v", err)
	}
	if answer != "anth" {
		t.Fatalf("answer = %q, want anth", answer)
	}
	if capturedPath != "/v1/messages" {
		t.Fatalf("path = %q, want /v1/messages", capturedPath)
	}
	if capturedKey != "anth-key" {
		t.Fatalf("x-api-key = %q, want anth-key", capturedKey)
	}
	if capturedVersion != anthropicAPIVersion {
		t.Fatalf("anthropic-version = %q, want %q", capturedVersion, anthropicAPIVersion)
	}
	if capturedBody.Thinking == nil || capturedBody.Thinking.Type != "disabled" {
		t.Fatalf("thinking = %+v, want disabled", capturedBody.Thinking)
	}
	if len(capturedBody.Messages) != 1 || len(capturedBody.Messages[0].Content) != 2 {
		t.Fatalf("messages = %+v, want 1 message with 2 content parts", capturedBody.Messages)
	}
	imgPart := capturedBody.Messages[0].Content[0]
	if imgPart.Type != "image" || imgPart.Source == nil || imgPart.Source.MediaType != "image/png" {
		t.Fatalf("image part = %+v", imgPart)
	}
}

func TestDecodeResponsesAndAnthropicEdgeCases(t *testing.T) {
	t.Parallel()

	text, err := decodeResponsesResponse([]byte(`{"output_text":"{\"answer\":\"fbk1\"}"}`))
	if err != nil || text != `{"answer":"fbk1"}` {
		t.Fatalf("decodeResponsesResponse fallback = (%q, %v)", text, err)
	}
	for _, raw := range [][]byte{
		[]byte(`{invalid`),
		[]byte(`{"output":[{"type":"reasoning","content":[{"type":"reasoning_text","text":"only"}]}]}`),
	} {
		if _, err := decodeResponsesResponse(raw); err == nil {
			t.Fatalf("decodeResponsesResponse(%s) unexpectedly succeeded", raw)
		}
	}

	for _, raw := range [][]byte{
		[]byte(`{invalid`),
		[]byte(`{"content":[{"type":"thinking","thinking":"only"}]}`),
	} {
		if _, err := decodeAnthropicResponse(raw); err == nil {
			t.Fatalf("decodeAnthropicResponse(%s) unexpectedly succeeded", raw)
		}
	}
}

func TestResponsesAndAnthropicsHTTPErrors(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	for _, api := range []string{APIResponses, APIAnthropics} {
		solver, err := NewSolver(context.Background(), port.ProviderConfig{
			"base_url": pluginutil.MarshalRaw(server.URL),
			"api":      pluginutil.MarshalRaw(api),
			"model":    pluginutil.MarshalRaw("test-model"),
			"api_key":  pluginutil.MarshalRaw("secret-key"),
			"timeout":  pluginutil.MarshalRaw("5s"),
		})
		if err != nil {
			t.Fatalf("NewSolver(%s): %v", api, err)
		}
		if _, err := solver.Solve(context.Background(), domain.CaptchaChallenge{
			Image:     []byte("img"),
			MediaType: "image/png",
		}); err == nil {
			t.Fatalf("Solve(%s) succeeded on HTTP 400", api)
		}
	}
}

func TestResolveEndpointVariantsAndValidation(t *testing.T) {
	t.Parallel()

	cases := []struct {
		baseURL string
		api     string
		want    string
	}{
		{"https://api.deepseek.com", APIChatCompletions, "https://api.deepseek.com/chat/completions"},
		{"https://api.deepseek.com/", APIResponses, "https://api.deepseek.com/responses"},
		{"https://api.deepseek.com", APIAnthropics, "https://api.deepseek.com/anthropic/v1/messages"},
		{"https://api.deepseek.com/anthropic", APIAnthropics, "https://api.deepseek.com/anthropic/v1/messages"},
		{"https://api.anthropic.com", APIAnthropics, "https://api.anthropic.com/v1/messages"},
		{"https://proxy.example.com/v1", APIAnthropics, "https://proxy.example.com/v1/messages"},
	}
	for _, tc := range cases {
		if got := resolveEndpoint(tc.baseURL, tc.api); got != tc.want {
			t.Errorf("resolveEndpoint(%q, %q) = %q, want %q", tc.baseURL, tc.api, got, tc.want)
		}
	}

	provider := NewProvider()
	if err := provider.ValidateConfig(port.ProviderConfig{
		"base_url": pluginutil.MarshalRaw("https://api.deepseek.com"),
		"api":      pluginutil.MarshalRaw("unknown_api"),
		"model":    pluginutil.MarshalRaw("deepseek-flash"),
		"api_key":  pluginutil.MarshalRaw("key"),
	}); err == nil {
		t.Fatal("ValidateConfig accepted unsupported api")
	}

	if err := provider.ValidateConfig(port.ProviderConfig{
		"endpoint": pluginutil.MarshalRaw("https://api.deepseek.com/chat/completions"),
		"base_url": pluginutil.MarshalRaw("http://remote.example.com"),
		"model":    pluginutil.MarshalRaw("deepseek-flash"),
		"api_key":  pluginutil.MarshalRaw("key"),
	}); err == nil {
		t.Fatal("ValidateConfig accepted non-HTTPS base_url alongside endpoint")
	}

	if _, err := newModelProvider(Config{API: "bad"}, http.DefaultClient); err == nil {
		t.Fatal("newModelProvider accepted unsupported api")
	}
}

type stubModelProvider struct {
	rawText string
}

func (s stubModelProvider) Recognize(context.Context, ImageRequest) (string, bool, error) {
	return s.rawText, false, nil
}

func TestSolverDecoupledModelProvider(t *testing.T) {
	t.Parallel()

	solver := &Solver{
		config: Config{
			Timeout:        time.Second,
			MaxAnswerBytes: 32,
		},
		modelProvider: stubModelProvider{rawText: `{"answer":"xy12"}`},
	}
	answer, err := solver.Solve(context.Background(), domain.CaptchaChallenge{
		Image:     []byte("img"),
		MediaType: "image/png",
	})
	if err != nil || answer != "xy12" {
		t.Fatalf("Solve = (%q, %v), want (xy12, nil)", answer, err)
	}
}
