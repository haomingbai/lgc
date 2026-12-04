package multimodal

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/haomingbai/lgc/lib/domain"
)

func TestCoverageSolveNilContext(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte(chatReply(`{"answer":"a1b2"}`)))
	}))
	defer server.Close()

	solver := newSolver(t, captchaMultiConfig(server.URL))
	answer, err := solver.Solve(nil, challenge())
	if err != nil {
		t.Fatalf("Solve: %v", err)
	}
	if answer != "a1b2" {
		t.Fatalf("answer = %q, want a1b2", answer)
	}
}

func TestCoverageSolveRejectsOversizedChallenge(t *testing.T) {
	values := captchaMultiConfig("https://example.com/chat")
	solver := newSolver(t, values)
	_, err := solver.Solve(context.Background(), domain.CaptchaChallenge{
		MediaType: "image/jpeg",
		Image:     make([]byte, maxChallengeImageBytes+1),
	})
	if !errors.Is(err, domain.ErrCaptchaRequired) {
		t.Fatalf("error = %v, want ErrCaptchaRequired", err)
	}
	if !strings.Contains(err.Error(), "exceeds the supported bound") {
		t.Fatalf("error = %v, want bound diagnostic", err)
	}
}

func TestCoverageSolveRequestOptions(t *testing.T) {
	var (
		mu   sync.Mutex
		body map[string]any
	)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		decoded := map[string]any{}
		_ = json.NewDecoder(request.Body).Decode(&decoded)
		mu.Lock()
		body = decoded
		mu.Unlock()
		_, _ = writer.Write([]byte(chatReply(`{"answer":"a1b2"}`)))
	}))
	defer server.Close()

	values := captchaMultiConfig(server.URL)
	values["disable_thinking"] = false
	values["json_response"] = false
	values["prompt"] = "custom transcription instructions"
	answer, err := newSolver(t, values).Solve(context.Background(), challenge())
	if err != nil {
		t.Fatalf("Solve: %v", err)
	}
	if answer != "a1b2" {
		t.Fatalf("answer = %q, want a1b2", answer)
	}

	mu.Lock()
	captured := body
	mu.Unlock()
	if _, present := captured["thinking"]; present {
		t.Fatalf("thinking = %v, want omitted", captured["thinking"])
	}
	if _, present := captured["response_format"]; present {
		t.Fatalf("response_format = %v, want omitted", captured["response_format"])
	}
	messages, ok := captured["messages"].([]any)
	if !ok || len(messages) != 1 {
		t.Fatalf("messages = %v", captured["messages"])
	}
	message := messages[0].(map[string]any)
	parts := message["content"].([]any)
	textPart := parts[0].(map[string]any)
	if textPart["text"] != "custom transcription instructions" {
		t.Fatalf("prompt = %v", textPart["text"])
	}
}

func TestCoverageSolveConnectionFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	endpoint := server.URL
	server.Close()

	_, err := newSolver(t, captchaMultiConfig(endpoint)).Solve(context.Background(), challenge())
	if !errors.Is(err, domain.ErrCaptchaRequired) {
		t.Fatalf("error = %v, want ErrCaptchaRequired", err)
	}
	if !strings.Contains(err.Error(), "model request failed") {
		t.Fatalf("error = %v, want request diagnostic", err)
	}
	if !strings.Contains(err.Error(), "after 1 attempt(s)") {
		t.Fatalf("error = %v, want attempt count", err)
	}
}

func TestCoverageSolveCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	values := captchaMultiConfig("https://example.com/chat")
	values["max_transport_retries"] = 2
	_, err := newSolver(t, values).Solve(ctx, challenge())
	if !errors.Is(err, domain.ErrCaptchaRequired) || !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want ErrCaptchaRequired and context canceled", err)
	}
}

func TestCoverageSolveTimeoutDuringResponseRead(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Length", "1024")
		_, _ = writer.Write([]byte("{"))
		writer.(http.Flusher).Flush()
		<-request.Context().Done()
	}))
	defer server.Close()

	values := captchaMultiConfig(server.URL)
	values["timeout"] = "100ms"
	values["max_transport_retries"] = 2
	_, err := newSolver(t, values).Solve(context.Background(), challenge())
	if !errors.Is(err, domain.ErrCaptchaRequired) {
		t.Fatalf("error = %v, want ErrCaptchaRequired", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want context deadline", err)
	}
}

func TestCoverageSolveResponseReadFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Length", "1024")
		_, _ = writer.Write([]byte("{"))
	}))
	defer server.Close()

	_, err := newSolver(t, captchaMultiConfig(server.URL)).Solve(context.Background(), challenge())
	if !errors.Is(err, domain.ErrCaptchaRequired) {
		t.Fatalf("error = %v, want ErrCaptchaRequired", err)
	}
	if !strings.Contains(err.Error(), "model response read failed") {
		t.Fatalf("error = %v, want read diagnostic", err)
	}
}

func TestCoverageSolveMalformedResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte("not-json"))
	}))
	defer server.Close()

	_, err := newSolver(t, captchaMultiConfig(server.URL)).Solve(context.Background(), challenge())
	if !errors.Is(err, domain.ErrCaptchaRequired) {
		t.Fatalf("error = %v, want ErrCaptchaRequired", err)
	}
	if !strings.Contains(err.Error(), "malformed") {
		t.Fatalf("error = %v, want malformed diagnostic", err)
	}
}

func TestCoverageSolveEmptyChoices(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte(`{"choices":[]}`))
	}))
	defer server.Close()

	_, err := newSolver(t, captchaMultiConfig(server.URL)).Solve(context.Background(), challenge())
	if !errors.Is(err, domain.ErrCaptchaRequired) {
		t.Fatalf("error = %v, want ErrCaptchaRequired", err)
	}
	if !strings.Contains(err.Error(), "no choices") {
		t.Fatalf("error = %v, want choices diagnostic", err)
	}
}

func TestCoverageSolveMultipleChoices(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte(
			`{"choices":[{"message":{"content":"a1"}},{"message":{"content":"b2"}}]}`,
		))
	}))
	defer server.Close()

	_, err := newSolver(t, captchaMultiConfig(server.URL)).Solve(context.Background(), challenge())
	if !errors.Is(err, domain.ErrCaptchaRequired) {
		t.Fatalf("error = %v, want ErrCaptchaRequired", err)
	}
	if !strings.Contains(err.Error(), "multiple choices") {
		t.Fatalf("error = %v, want choices diagnostic", err)
	}
}

func TestCoverageSolveRetryBackoffDeadline(t *testing.T) {
	var (
		mu       sync.Mutex
		requests int
	)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		requests++
		mu.Unlock()
		writer.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	values := captchaMultiConfig(server.URL)
	values["timeout"] = "50ms"
	values["max_transport_retries"] = 2
	_, err := newSolver(t, values).Solve(context.Background(), challenge())
	if !errors.Is(err, domain.ErrCaptchaRequired) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want ErrCaptchaRequired and deadline", err)
	}
	mu.Lock()
	captured := requests
	mu.Unlock()
	if captured != 1 {
		t.Fatalf("requests = %d, want 1 (retry aborted by deadline)", captured)
	}
}

func TestCoverageSolveRejectsBlankAnswerField(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte(chatReply(`{"answer":"   "}`)))
	}))
	defer server.Close()

	_, err := newSolver(t, captchaMultiConfig(server.URL)).Solve(context.Background(), challenge())
	if !errors.Is(err, domain.ErrCaptchaRequired) {
		t.Fatalf("error = %v, want ErrCaptchaRequired", err)
	}
	if !strings.Contains(err.Error(), "usable answer object") {
		t.Fatalf("error = %v, want answer diagnostic", err)
	}
}

func TestCoverageSolveRejectsBlankLineFallback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte(chatReply("ab\n\ncd")))
	}))
	defer server.Close()

	_, err := newSolver(t, captchaMultiConfig(server.URL)).Solve(context.Background(), challenge())
	if !errors.Is(err, domain.ErrCaptchaRequired) {
		t.Fatalf("error = %v, want ErrCaptchaRequired", err)
	}
	if !strings.Contains(err.Error(), "multiple lines") {
		t.Fatalf("error = %v, want line diagnostic", err)
	}
}
