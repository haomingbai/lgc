package multimodal

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

// captchaMultiRegistrar records the typed factory registered by Provider.
type captchaMultiRegistrar struct {
	descriptor port.Descriptor
	factory    port.CaptchaFactory
	calls      int
}

func (r *captchaMultiRegistrar) RegisterCaptcha(
	descriptor port.Descriptor,
	factory port.CaptchaFactory,
) error {
	r.calls++
	r.descriptor = descriptor
	r.factory = factory
	return nil
}

func (*captchaMultiRegistrar) RegisterSessionStore(port.Descriptor, port.SessionStoreFactory) error {
	return errors.New("unexpected session store registration")
}

func (*captchaMultiRegistrar) RegisterRecordUpdateSource(port.Descriptor, port.RecordUpdateSourceFactory) error {
	return errors.New("unexpected record update registration")
}

func (*captchaMultiRegistrar) RegisterProblemLoader(port.Descriptor, port.ProblemLoaderFactory) error {
	return errors.New("unexpected problem loader registration")
}

// captchaMultiConfig builds a minimal valid configuration with a literal key.
func captchaMultiConfig(endpoint string) map[string]any {
	return map[string]any{
		"endpoint":              endpoint,
		"model":                 "test-model",
		"api_key":               "test-key",
		"timeout":               "5s",
		"max_response_bytes":    int64(1 << 16),
		"max_answer_bytes":      64,
		"max_output_tokens":     32,
		"max_transport_retries": 0,
	}
}

func TestCoverageRegisterNilRegistrar(t *testing.T) {
	err := NewProvider().Register(context.Background(), nil)
	if !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("error = %v, want ErrPlugin", err)
	}
	if !strings.Contains(err.Error(), "registrar is nil") {
		t.Fatalf("error = %v, want registrar diagnostic", err)
	}
}

func TestCoverageRegisterDescriptorAndFactory(t *testing.T) {
	provider := NewProvider()
	descriptor := provider.Descriptor()
	if descriptor.ID != ProviderID || descriptor.APIVersion != APIVersion ||
		descriptor.Kind != port.ProviderCaptcha {
		t.Fatalf("descriptor = %+v", descriptor)
	}

	registrar := &captchaMultiRegistrar{}
	if err := provider.Register(nil, registrar); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if registrar.calls != 1 {
		t.Fatalf("registration calls = %d, want 1", registrar.calls)
	}
	if registrar.descriptor.ID != ProviderID {
		t.Fatalf("registered descriptor = %+v", registrar.descriptor)
	}
	if registrar.factory == nil {
		t.Fatal("registered factory is nil")
	}

	solver, err := registrar.factory(context.Background(), testConfig(t, captchaMultiConfig(
		"https://example.com/chat/completions",
	)))
	if err != nil {
		t.Fatalf("factory: %v", err)
	}
	if solver == nil {
		t.Fatal("factory returned a nil solver")
	}
}

func TestCoverageRegisterRejectsCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	registrar := &captchaMultiRegistrar{}
	err := NewProvider().Register(ctx, registrar)
	if !errors.Is(err, domain.ErrPlugin) || !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want ErrPlugin and context canceled", err)
	}
	if registrar.calls != 0 {
		t.Fatalf("registration calls = %d, want 0", registrar.calls)
	}
}

func TestCoverageNewSolverRejectsCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := NewSolver(ctx, testConfig(t, captchaMultiConfig("https://example.com/chat")))
	if !errors.Is(err, domain.ErrPlugin) || !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want ErrPlugin and context canceled", err)
	}
}

func TestCoverageProviderValidateAndDefaultConfig(t *testing.T) {
	provider := NewProvider()
	defaults := provider.DefaultConfig()
	if defaults == nil {
		t.Fatal("DefaultConfig() returned nil")
	}

	const envName = "LGC_CAPTCHA_API_KEY"
	previous, present := os.LookupEnv(envName)
	_ = os.Unsetenv(envName)
	t.Cleanup(func() {
		if present {
			_ = os.Setenv(envName, previous)
			return
		}
		_ = os.Unsetenv(envName)
	})

	// DefaultConfig must validate cleanly even when the referenced secret env var is unset.
	if err := provider.ValidateConfig(defaults); err != nil {
		t.Fatalf("ValidateConfig(DefaultConfig()): %v", err)
	}

	decoded, err := decodeConfig(defaults)
	if err != nil {
		t.Fatalf("decodeConfig(DefaultConfig()): %v", err)
	}
	if decoded.Endpoint != defaultBaseURL+defaultChatPath ||
		decoded.BaseURL != defaultBaseURL ||
		decoded.Model != defaultModel ||
		decoded.APIKeyRef != defaultAPIKeyRef ||
		decoded.Timeout != defaultTimeout ||
		decoded.MaxResponseBytes != defaultResponseBytes ||
		decoded.MaxAnswerBytes != defaultAnswerBytes ||
		decoded.MaxOutputTokens != defaultOutputTokens ||
		decoded.MaxTransportRetries != defaultTransportRetries ||
		!decoded.DisableThinking {
		t.Fatalf("decoded defaults = %+v", decoded)
	}

	// ValidateConfig allows omitted timeout and literal api_key.
	if err := provider.ValidateConfig(testConfig(t, map[string]any{
		"endpoint": "https://example.com/chat",
		"model":    "test-model",
		"api_key":  "literal-key",
	})); err != nil {
		t.Fatalf("ValidateConfig(omitted timeout): %v", err)
	}

	invalidCases := []struct {
		name   string
		config port.ProviderConfig
		want   string
	}{
		{
			name:   "nil config",
			config: nil,
			want:   "endpoint is required",
		},
		{
			name: "missing credentials",
			config: testConfig(t, map[string]any{
				"endpoint": "https://example.com/chat",
				"model":    "test-model",
			}),
			want: "either api_key or api_key_ref is required",
		},
		{
			name: "empty literal api_key",
			config: testConfig(t, map[string]any{
				"endpoint": "https://example.com/chat",
				"model":    "test-model",
				"api_key":  "   ",
			}),
			want: "api_key must not be empty",
		},
		{
			name: "invalid api_key_ref",
			config: testConfig(t, map[string]any{
				"endpoint":    "https://example.com/chat",
				"model":       "test-model",
				"api_key_ref": "env:1BAD",
			}),
			want: "api_key_ref must be a secret reference",
		},
		{
			name: "zero timeout",
			config: testConfig(t, map[string]any{
				"endpoint": "https://example.com/chat",
				"model":    "test-model",
				"api_key":  "literal",
				"timeout":  "0s",
			}),
			want: "timeout must be a positive duration",
		},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			err := provider.ValidateConfig(tc.config)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ValidateConfig() error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestCoverageDecodeEmptyConfig(t *testing.T) {
	if _, err := decodeConfig(nil); err == nil ||
		!strings.Contains(err.Error(), "endpoint is required") {
		t.Fatalf("decodeConfig(nil) error = %v, want endpoint diagnostic", err)
	}
	if _, err := NewSolver(context.Background(), nil); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("NewSolver(nil config) error = %v, want ErrPlugin", err)
	}
}

func TestCoverageDecodeInvalidRawConfig(t *testing.T) {
	config := port.ProviderConfig{"endpoint": json.RawMessage("not-json")}
	if _, err := decodeConfig(config); err == nil ||
		!strings.Contains(err.Error(), "encode provider configuration") {
		t.Fatalf("decodeConfig error = %v, want encode diagnostic", err)
	}
}

func TestCoverageConfigRejectsInvalidDocuments(t *testing.T) {
	base := func() map[string]any {
		return map[string]any{
			"endpoint": "https://example.com/chat",
			"model":    "test-model",
			"api_key":  "test-key",
			"timeout":  "5s",
		}
	}
	cases := []struct {
		name   string
		mutate func(map[string]any)
		want   string
	}{
		{"malformed timeout", func(v map[string]any) { v["timeout"] = "soon" }, "invalid duration"},
		{"numeric timeout", func(v map[string]any) { v["timeout"] = 5 }, "duration must be a string"},
		{"huge response bound", func(v map[string]any) { v["max_response_bytes"] = int64(maxResponseBytesLimit + 1) }, "max_response_bytes is unreasonably large"},
		{"huge answer bound", func(v map[string]any) { v["max_answer_bytes"] = maxAnswerBytesLimit + 1 }, "max_answer_bytes is unreasonably large"},
		{"huge token bound", func(v map[string]any) { v["max_output_tokens"] = maxOutputTokensLimit + 1 }, "max_output_tokens is unreasonably large"},
		{"negative retries", func(v map[string]any) { v["max_transport_retries"] = -1 }, "max_transport_retries must not be negative"},
		{"huge retries", func(v map[string]any) { v["max_transport_retries"] = maxTransportRetriesCap + 1 }, "max_transport_retries is unreasonably large"},
		{"unparsable endpoint", func(v map[string]any) { v["endpoint"] = "http://[::1" }, "endpoint is not a valid URL"},
		{"hostless endpoint", func(v map[string]any) { v["endpoint"] = "https://" }, "endpoint must include a host"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			values := base()
			testCase.mutate(values)
			_, err := NewSolver(context.Background(), testConfig(t, values))
			if !errors.Is(err, domain.ErrPlugin) {
				t.Fatalf("error = %v, want ErrPlugin", err)
			}
			if !strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("error = %v, want %q", err, testCase.want)
			}
		})
	}
}

func TestCoverageConfigDefaultsWhenOmitted(t *testing.T) {
	config, err := decodeConfig(testConfig(t, map[string]any{
		"endpoint": "https://example.com/chat",
		"model":    "test-model",
		"api_key":  "test-key",
		"timeout":  "5s",
	}))
	if err != nil {
		t.Fatalf("decodeConfig: %v", err)
	}
	if config.MaxResponseBytes != defaultResponseBytes {
		t.Fatalf("MaxResponseBytes = %d", config.MaxResponseBytes)
	}
	if config.MaxAnswerBytes != defaultAnswerBytes {
		t.Fatalf("MaxAnswerBytes = %d", config.MaxAnswerBytes)
	}
	if config.MaxOutputTokens != defaultOutputTokens {
		t.Fatalf("MaxOutputTokens = %d", config.MaxOutputTokens)
	}
	if config.MaxTransportRetries != 0 {
		t.Fatalf("MaxTransportRetries = %d, want default 0", config.MaxTransportRetries)
	}
	if !config.DisableThinking || !config.JSONResponse {
		t.Fatalf("default flags = thinking %v json %v, want both true",
			config.DisableThinking, config.JSONResponse)
	}
}

func TestCoverageResolveAPIKeyRules(t *testing.T) {
	base := func() map[string]any {
		return map[string]any{
			"endpoint": "https://example.com/chat",
			"model":    "test-model",
			"timeout":  "5s",
		}
	}
	cases := []struct {
		name   string
		mutate func(map[string]any)
		want   string
	}{
		{"missing reference", func(map[string]any) {}, "api_key_ref is required when api_key is not provided"},
		{"wrong scheme", func(v map[string]any) { v["api_key_ref"] = "vault:key" }, "api_key_ref must use the env:NAME form"},
		{"empty name", func(v map[string]any) { v["api_key_ref"] = "env:" }, "api_key_ref must name a valid environment variable"},
		{"name with space", func(v map[string]any) { v["api_key_ref"] = "env:A B" }, "api_key_ref must name a valid environment variable"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			values := base()
			testCase.mutate(values)
			_, err := NewSolver(context.Background(), testConfig(t, values))
			if !errors.Is(err, domain.ErrPlugin) {
				t.Fatalf("error = %v, want ErrPlugin", err)
			}
			if !strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("error = %v, want %q", err, testCase.want)
			}
		})
	}
}

func TestCoverageResolveAPIKeyEnvironmentValues(t *testing.T) {
	const name = "LGC_CAPTCHA_COVERAGE_API_KEY"
	t.Setenv(name, "   ")
	values := map[string]any{
		"endpoint":    "https://example.com/chat",
		"model":       "test-model",
		"api_key_ref": "env:" + name,
		"timeout":     "5s",
	}
	_, err := NewSolver(context.Background(), testConfig(t, values))
	if !errors.Is(err, domain.ErrPlugin) || !strings.Contains(err.Error(), "is empty") {
		t.Fatalf("blank variable error = %v, want empty diagnostic", err)
	}

	t.Setenv(name, "resolved-secret")
	solver, err := NewSolver(context.Background(), testConfig(t, values))
	if err != nil {
		t.Fatalf("NewSolver with populated variable: %v", err)
	}
	if solver == nil {
		t.Fatal("NewSolver returned a nil solver")
	}
}

func TestCoverageResolveAPIKeyPrefersLiteral(t *testing.T) {
	t.Setenv("LGC_CAPTCHA_COVERAGE_IGNORED_KEY", "environment-value")
	values := map[string]any{
		"endpoint":    "https://example.com/chat",
		"model":       "test-model",
		"api_key":     "literal-value",
		"api_key_ref": "env:LGC_CAPTCHA_COVERAGE_IGNORED_KEY",
		"timeout":     "5s",
	}
	solver, err := NewSolver(context.Background(), testConfig(t, values))
	if err != nil {
		t.Fatalf("NewSolver: %v", err)
	}
	concrete, ok := solver.(*Solver)
	if !ok {
		t.Fatalf("solver type = %T", solver)
	}
	if concrete.config.APIKey != "literal-value" {
		t.Fatalf("API key = %q, want literal-value", concrete.config.APIKey)
	}
}

func TestCoverageResolveAPIKeyMissingEnvironment(t *testing.T) {
	const name = "LGC_CAPTCHA_COVERAGE_UNSET_API_KEY"
	previous, present := os.LookupEnv(name)
	if err := os.Unsetenv(name); err != nil {
		t.Fatalf("unset environment: %v", err)
	}
	t.Cleanup(func() {
		if present {
			_ = os.Setenv(name, previous)
			return
		}
		_ = os.Unsetenv(name)
	})

	values := map[string]any{
		"endpoint":    "https://example.com/chat",
		"model":       "test-model",
		"api_key_ref": "env:" + name,
		"timeout":     "5s",
	}
	_, err := NewSolver(context.Background(), testConfig(t, values))
	if !errors.Is(err, domain.ErrPlugin) || !strings.Contains(err.Error(), name) {
		t.Fatalf("error = %v, want missing %s diagnostic", err, name)
	}
}
