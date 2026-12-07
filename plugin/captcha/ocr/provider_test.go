package ocr

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

type fakeRegistrar struct {
	descriptor port.Descriptor
	factory    port.CaptchaFactory
	err        error
}

func (f *fakeRegistrar) RegisterCaptcha(descriptor port.Descriptor, factory port.CaptchaFactory) error {
	if f.err != nil {
		return f.err
	}
	f.descriptor = descriptor
	f.factory = factory
	return nil
}

func (*fakeRegistrar) RegisterSessionStore(port.Descriptor, port.SessionStoreFactory) error {
	return nil
}

func (*fakeRegistrar) RegisterRecordUpdateSource(port.Descriptor, port.RecordUpdateSourceFactory) error {
	return nil
}

func (*fakeRegistrar) RegisterProblemLoader(port.Descriptor, port.ProblemLoaderFactory) error {
	return nil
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

func baseConfig(endpoint string) map[string]any {
	return map[string]any{
		"endpoint":              endpoint,
		"purpose":               "text_recognition",
		"api_key":               "test-secret",
		"timeout":               "5s",
		"max_response_bytes":    1 << 16,
		"max_answer_bytes":      64,
		"max_transport_retries": 1,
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

func ocrReply(text string) string {
	encoded, _ := json.Marshal(text)
	return `{"id":"ocr-1","object":"ocr.result","created":1700000000,"purpose":"text_recognition","page_count":1,"pages":[{"index":0,"text":` + string(encoded) + `,"finish_reason":"stop"}]}`
}

func TestProviderDescriptorRegisterAndDefaults(t *testing.T) {
	provider := NewProvider()
	descriptor := provider.Descriptor()
	if descriptor.ID != ProviderID || descriptor.Kind != port.ProviderCaptcha || descriptor.APIVersion != APIVersion {
		t.Fatalf("unexpected descriptor: %+v", descriptor)
	}

	defaults := provider.DefaultConfig()
	if err := provider.ValidateConfig(defaults); err != nil {
		t.Fatalf("ValidateConfig(DefaultConfig) = %v", err)
	}

	if err := provider.Register(context.Background(), nil); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("Register(nil) = %v, want ErrPlugin", err)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := provider.Register(canceled, &fakeRegistrar{}); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("Register(canceled) = %v, want ErrPlugin", err)
	}

	reg := &fakeRegistrar{}
	if err := provider.Register(context.Background(), reg); err != nil {
		t.Fatalf("Register = %v", err)
	}
	if reg.descriptor.ID != ProviderID || reg.factory == nil {
		t.Fatalf("unexpected registration: %+v", reg)
	}
}

func TestSolveSendsMultipartOCRRequest(t *testing.T) {
	var (
		mu          sync.Mutex
		auth        string
		purpose     string
		filename    string
		fileContent []byte
		requests    int
	)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		mu.Lock()
		requests++
		auth = request.Header.Get("Authorization")
		if err := request.ParseMultipartForm(1 << 20); err != nil {
			mu.Unlock()
			t.Errorf("ParseMultipartForm: %v", err)
			http.Error(writer, "bad multipart", http.StatusBadRequest)
			return
		}
		purpose = request.FormValue("purpose")
		file, header, err := request.FormFile("file")
		if err != nil {
			mu.Unlock()
			t.Errorf("FormFile: %v", err)
			http.Error(writer, "missing file", http.StatusBadRequest)
			return
		}
		filename = header.Filename
		fileContent, _ = io.ReadAll(file)
		_ = file.Close()
		mu.Unlock()

		writer.Header().Set("Content-Type", "application/json")
		// Include leading keep-alive newlines as documented by DeepSeek OCR.
		_, _ = writer.Write([]byte("\n\n" + ocrReply("  a1b2 \n")))
	}))
	defer server.Close()

	solver := newSolver(t, baseConfig(server.URL+"/v1/tools/ocr"))
	answer, err := solver.Solve(context.Background(), challenge())
	if err != nil {
		t.Fatalf("Solve: %v", err)
	}
	if answer != "a1b2" {
		t.Fatalf("answer = %q, want %q", answer, "a1b2")
	}

	mu.Lock()
	defer mu.Unlock()
	if auth != "Bearer test-secret" {
		t.Fatalf("Authorization = %q", auth)
	}
	if requests != 1 {
		t.Fatalf("requests = %d, want 1", requests)
	}
	if purpose != "text_recognition" {
		t.Fatalf("purpose = %q, want text_recognition", purpose)
	}
	if filename != "challenge.jpg" {
		t.Fatalf("filename = %q, want challenge.jpg", filename)
	}
	if string(fileContent) != string(challenge().Image) {
		t.Fatalf("fileContent = %v, want %v", fileContent, challenge().Image)
	}
}

func TestSolveStripsSpacesBeforeCheckingMaxAnswerBytes(t *testing.T) {
	text := "  a 1 b 2  "
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(ocrReply(text)))
	}))
	defer server.Close()

	cfg := baseConfig(server.URL)
	cfg["max_answer_bytes"] = 4
	solver := newSolver(t, cfg)

	answer, err := solver.Solve(context.Background(), challenge())
	if err != nil {
		t.Fatalf("Solve(%q) = %v", text, err)
	}
	if answer != "a1b2" {
		t.Fatalf("answer = %q, want a1b2", answer)
	}

	text = "  a 1 b 2 c  "
	if _, err := solver.Solve(context.Background(), challenge()); !errors.Is(err, domain.ErrCaptchaRequired) {
		t.Fatalf("oversized Solve(%q) = %v, want ErrCaptchaRequired", text, err)
	}
}

func TestSolveWithBaseURLAndTruncatedFinishReason(t *testing.T) {
	var gotPath string
	finishReason := "stop"
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		gotPath = request.URL.Path
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"pages":[{"index":0,"text":"ab12","finish_reason":"` + finishReason + `"}]}`))
	}))
	defer server.Close()

	cfg := map[string]any{
		"base_url": server.URL + "/",
		"api_key":  "test-secret",
		"timeout":  "5s",
	}
	solver := newSolver(t, cfg)
	ans, err := solver.Solve(context.Background(), challenge())
	if err != nil || ans != "ab12" {
		t.Fatalf("Solve = %q, %v", ans, err)
	}
	if gotPath != "/v1/tools/ocr" {
		t.Fatalf("path = %q, want /v1/tools/ocr", gotPath)
	}

	finishReason = "length"
	if _, err := solver.Solve(context.Background(), challenge()); !errors.Is(err, domain.ErrCaptchaRequired) {
		t.Fatalf("truncated finish_reason err = %v, want ErrCaptchaRequired", err)
	}
}

func TestSolveRetriesTransientStatus(t *testing.T) {
	attempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		attempts++
		if attempts == 1 {
			http.Error(writer, "rate limited", http.StatusTooManyRequests)
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(ocrReply("xyz9")))
	}))
	defer server.Close()

	solver := newSolver(t, baseConfig(server.URL))
	answer, err := solver.Solve(context.Background(), challenge())
	if err != nil {
		t.Fatalf("Solve: %v", err)
	}
	if answer != "xyz9" || attempts != 2 {
		t.Fatalf("answer=%q attempts=%d", answer, attempts)
	}
}

func TestSolveErrors(t *testing.T) {
	t.Run("non-retryable status", func(t *testing.T) {
		attempts := 0
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
			attempts++
			http.Error(writer, "bad request", http.StatusBadRequest)
		}))
		defer server.Close()
		solver := newSolver(t, baseConfig(server.URL))
		_, err := solver.Solve(context.Background(), challenge())
		if !errors.Is(err, domain.ErrCaptchaRequired) || attempts != 1 {
			t.Fatalf("err=%v attempts=%d", err, attempts)
		}
	})

	t.Run("exhausted retries", func(t *testing.T) {
		attempts := 0
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
			attempts++
			http.Error(writer, "unavailable", http.StatusServiceUnavailable)
		}))
		defer server.Close()
		solver := newSolver(t, baseConfig(server.URL))
		_, err := solver.Solve(context.Background(), challenge())
		if !errors.Is(err, domain.ErrCaptchaRequired) || attempts != 2 || !strings.Contains(err.Error(), "2 attempt(s)") {
			t.Fatalf("err=%v attempts=%d", err, attempts)
		}
	})

	t.Run("malformed json", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
			_, _ = writer.Write([]byte("{not-json"))
		}))
		defer server.Close()
		solver := newSolver(t, baseConfig(server.URL))
		if _, err := solver.Solve(context.Background(), challenge()); !errors.Is(err, domain.ErrCaptchaRequired) {
			t.Fatalf("err=%v", err)
		}
	})

	t.Run("no pages", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
			_, _ = writer.Write([]byte(`{"pages":[]}`))
		}))
		defer server.Close()
		solver := newSolver(t, baseConfig(server.URL))
		if _, err := solver.Solve(context.Background(), challenge()); !errors.Is(err, domain.ErrCaptchaRequired) {
			t.Fatalf("err=%v", err)
		}
	})

	t.Run("multiple pages", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
			_, _ = writer.Write([]byte(`{"pages":[{"index":0,"text":"ab"},{"index":1,"text":"cd"}]}`))
		}))
		defer server.Close()
		solver := newSolver(t, baseConfig(server.URL))
		if _, err := solver.Solve(context.Background(), challenge()); !errors.Is(err, domain.ErrCaptchaRequired) {
			t.Fatalf("err=%v", err)
		}
	})

	t.Run("oversized response", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
			_, _ = writer.Write([]byte(ocrReply(strings.Repeat("a", 200))))
		}))
		defer server.Close()
		cfg := baseConfig(server.URL)
		cfg["max_response_bytes"] = 32
		solver := newSolver(t, cfg)
		if _, err := solver.Solve(context.Background(), challenge()); !errors.Is(err, domain.ErrCaptchaRequired) {
			t.Fatalf("err=%v", err)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			select {
			case <-time.After(200 * time.Millisecond):
				_, _ = writer.Write([]byte(ocrReply("abcd")))
			case <-request.Context().Done():
			}
		}))
		defer server.Close()
		cfg := baseConfig(server.URL)
		cfg["timeout"] = "20ms"
		solver := newSolver(t, cfg)
		if _, err := solver.Solve(context.Background(), challenge()); !errors.Is(err, domain.ErrCaptchaRequired) {
			t.Fatalf("err=%v", err)
		}
	})

	t.Run("nil context and invalid challenges", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
			_, _ = writer.Write([]byte(ocrReply("abcd")))
		}))
		defer server.Close()
		solver := newSolver(t, baseConfig(server.URL))

		// nil context should still succeed
		ans, err := solver.Solve(nil, challenge()) //nolint:staticcheck
		if err != nil || ans != "abcd" {
			t.Fatalf("Solve(nil) = %q, %v", ans, err)
		}

		// empty image
		if _, err := solver.Solve(context.Background(), domain.CaptchaChallenge{MediaType: "image/png"}); !errors.Is(err, domain.ErrCaptchaRequired) {
			t.Fatalf("empty image err = %v", err)
		}
		// oversized image
		if _, err := solver.Solve(context.Background(), domain.CaptchaChallenge{
			MediaType: "image/png",
			Image:     make([]byte, maxChallengeImageBytes+1),
		}); !errors.Is(err, domain.ErrCaptchaRequired) {
			t.Fatalf("oversized image err = %v", err)
		}
		// missing media type
		if _, err := solver.Solve(context.Background(), domain.CaptchaChallenge{Image: []byte{1}}); !errors.Is(err, domain.ErrCaptchaRequired) {
			t.Fatalf("missing media type err = %v", err)
		}
		// invalid media type
		if _, err := solver.Solve(context.Background(), domain.CaptchaChallenge{MediaType: "invalid/", Image: []byte{1}}); !errors.Is(err, domain.ErrCaptchaRequired) {
			t.Fatalf("invalid media type err = %v", err)
		}
		// non-image media type
		if _, err := solver.Solve(context.Background(), domain.CaptchaChallenge{MediaType: "application/pdf", Image: []byte{1}}); !errors.Is(err, domain.ErrCaptchaRequired) {
			t.Fatalf("non-image media type err = %v", err)
		}
	})
}

func TestConfigValidationAndOpenErrors(t *testing.T) {
	provider := NewProvider()

	t.Run("literal api_key", func(t *testing.T) {
		cfg := baseConfig("https://api.deepseek.com/v1/tools/ocr")
		cfg["api_key"] = "literal-secret"
		if err := provider.ValidateConfig(testConfig(t, cfg)); err != nil {
			t.Fatalf("ValidateConfig = %v", err)
		}
		solver, err := NewSolver(context.Background(), testConfig(t, cfg))
		if err != nil || solver == nil {
			t.Fatalf("NewSolver = %v, %v", solver, err)
		}
	})

	t.Run("canceled open context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := NewSolver(ctx, testConfig(t, baseConfig("https://api.deepseek.com/v1/tools/ocr"))); !errors.Is(err, domain.ErrPlugin) {
			t.Fatalf("NewSolver(canceled) = %v", err)
		}
	})

	invalidConfigs := []struct {
		name   string
		mutate func(map[string]any)
	}{
		{"unknown field", func(m map[string]any) { m["extra"] = true }},
		{"missing endpoint", func(m map[string]any) { m["endpoint"] = "" }},
		{"invalid endpoint url", func(m map[string]any) { m["endpoint"] = "://bad" }},
		{"endpoint missing host", func(m map[string]any) { m["endpoint"] = "https:///path" }},
		{"endpoint embedded creds", func(m map[string]any) { m["endpoint"] = "https://user:pass@example.com/ocr" }},
		{"non-https non-loopback", func(m map[string]any) { m["endpoint"] = "http://example.com/ocr" }},
		{"unsupported scheme", func(m map[string]any) { m["endpoint"] = "ftp://example.com/ocr" }},
		{"invalid purpose", func(m map[string]any) { m["purpose"] = "other" }},
		{"non-positive timeout", func(m map[string]any) { m["timeout"] = "0s" }},
		{"non-positive max_response_bytes", func(m map[string]any) { m["max_response_bytes"] = 0 }},
		{"oversized max_response_bytes", func(m map[string]any) { m["max_response_bytes"] = maxResponseBytesLimit + 1 }},
		{"non-positive max_answer_bytes", func(m map[string]any) { m["max_answer_bytes"] = 0 }},
		{"oversized max_answer_bytes", func(m map[string]any) { m["max_answer_bytes"] = maxAnswerBytesLimit + 1 }},
		{"negative max_transport_retries", func(m map[string]any) { m["max_transport_retries"] = -1 }},
		{"oversized max_transport_retries", func(m map[string]any) { m["max_transport_retries"] = maxTransportRetriesCap + 1 }},
		{"whitespace api_key", func(m map[string]any) { m["api_key"] = "  " }},
		{"removed api_key_ref rejected", func(m map[string]any) { m["api_key_ref"] = "env:LGC_TEST_API_KEY" }},
	}

	for _, tc := range invalidConfigs {
		t.Run("validate "+tc.name, func(t *testing.T) {
			cfg := baseConfig("https://api.deepseek.com/v1/tools/ocr")
			tc.mutate(cfg)
			if err := provider.ValidateConfig(testConfig(t, cfg)); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}

	t.Run("missing timeout in NewSolver vs ValidateConfig", func(t *testing.T) {
		cfg := baseConfig("https://api.deepseek.com/v1/tools/ocr")
		delete(cfg, "timeout")
		if err := provider.ValidateConfig(testConfig(t, cfg)); err != nil {
			t.Fatalf("ValidateConfig without timeout = %v", err)
		}
		if _, err := NewSolver(context.Background(), testConfig(t, cfg)); !errors.Is(err, domain.ErrPlugin) {
			t.Fatalf("NewSolver without timeout = %v, want ErrPlugin", err)
		}
	})

	t.Run("missing or empty api_key fails NewSolver", func(t *testing.T) {
		cfg := baseConfig("https://api.deepseek.com/v1/tools/ocr")
		delete(cfg, "api_key")
		if err := provider.ValidateConfig(testConfig(t, cfg)); err != nil {
			t.Fatalf("ValidateConfig without api_key = %v", err)
		}
		if _, err := NewSolver(context.Background(), testConfig(t, cfg)); !errors.Is(err, domain.ErrPlugin) {
			t.Fatalf("missing api_key = %v, want ErrPlugin", err)
		}

		cfg["api_key"] = "  "
		if _, err := NewSolver(context.Background(), testConfig(t, cfg)); !errors.Is(err, domain.ErrPlugin) {
			t.Fatalf("whitespace api_key = %v, want ErrPlugin", err)
		}
	})
}

func TestImageFilenameAndHelpers(t *testing.T) {
	cases := map[string]string{
		"image/png":     "challenge.png",
		"image/jpeg":    "challenge.jpg",
		"image/webp":    "challenge.webp",
		"image/gif":     "challenge.gif",
		"image/bmp":     "challenge.bmp",
		"image/tiff":    "challenge.tiff",
		"image/svg+xml": "challenge.bin",
	}
	for mediaType, want := range cases {
		if got := imageFilename(mediaType); got != want {
			t.Errorf("imageFilename(%q) = %q, want %q", mediaType, got, want)
		}
	}
	if !isLoopbackHost("localhost") || !isLoopbackHost("127.0.0.1") || isLoopbackHost("example.com") {
		t.Fatal("unexpected isLoopbackHost behavior")
	}
}
