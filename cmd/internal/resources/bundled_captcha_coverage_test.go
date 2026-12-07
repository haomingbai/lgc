package resources

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/haomingbai/lgc/cmd/internal/configuration"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

type cmdCovEndlessReader struct{}

func (cmdCovEndlessReader) Read(buffer []byte) (int, error) {
	for index := range buffer {
		buffer[index] = 'x'
	}
	return len(buffer), nil
}

type cmdCovErrorReader struct{}

func (cmdCovErrorReader) Read([]byte) (int, error) {
	return 0, errors.New("injected read failure")
}

func TestCoverageCloneProviderConfig(t *testing.T) {
	if cloned := cloneProviderConfig(nil); cloned != nil {
		t.Fatalf("clone of nil = %v, want nil", cloned)
	}

	source := port.ProviderConfig{"key": json.RawMessage(`"value"`)}
	cloned := cloneProviderConfig(source)
	if string(cloned["key"]) != `"value"` {
		t.Fatalf("cloned value = %s", cloned["key"])
	}
	cloned["key"][0] = 'X'
	if string(source["key"]) != `"value"` {
		t.Fatal("clone shares storage with the source")
	}
}

func TestCoverageResolveCaptchaProviderConfigEdges(t *testing.T) {
	resolved, err := resolveCaptchaProviderConfig(nil)
	if err != nil {
		t.Fatalf("nil configuration returned error: %v", err)
	}
	if resolved == nil || len(resolved) != 0 {
		t.Fatalf("nil configuration resolved to %v, want an empty map", resolved)
	}

	invalidKeyType := port.ProviderConfig{"api_key": json.RawMessage(`123`)}
	_, err = resolveCaptchaProviderConfig(invalidKeyType)
	if err == nil || !errors.Is(err, domain.ErrPlugin) ||
		!strings.Contains(err.Error(), "api_key must be a string") {
		t.Fatalf("numeric api_key error = %v", err)
	}

	blankKey := port.ProviderConfig{"api_key": json.RawMessage(`"   "`)}
	resolved, err = resolveCaptchaProviderConfig(blankKey)
	if err != nil {
		t.Fatalf("blank literal api_key returned error: %v", err)
	}
	var blank string
	if err := json.Unmarshal(resolved["api_key"], &blank); err != nil {
		t.Fatalf("decode blank api_key: %v", err)
	}
	if strings.TrimSpace(blank) != "" {
		t.Fatalf("blank api_key = %q", blank)
	}

	nullKey := port.ProviderConfig{"api_key": json.RawMessage(`null`)}
	if _, err := resolveCaptchaProviderConfig(nullKey); err != nil {
		t.Fatalf("null api_key returned error: %v", err)
	}

	invalidReferenceType := port.ProviderConfig{
		"api_key_ref": json.RawMessage(`42`),
	}
	_, err = resolveCaptchaProviderConfig(invalidReferenceType)
	if err == nil || !strings.Contains(err.Error(), "api_key_ref must be a string") {
		t.Fatalf("numeric api_key_ref error = %v", err)
	}

	for _, reference := range []string{`"env:"`, `"env:1BAD"`, `"env:bad-name"`} {
		config := port.ProviderConfig{"api_key_ref": json.RawMessage(reference)}
		_, err := resolveCaptchaProviderConfig(config)
		if err == nil || !errors.Is(err, domain.ErrPlugin) ||
			!strings.Contains(err.Error(), "invalid environment variable name") {
			t.Fatalf("reference %s error = %v", reference, err)
		}
	}
}

func TestCoverageIsBlankJSONString(t *testing.T) {
	for _, raw := range []string{"", "   ", "null", `""`} {
		if !isBlankJSONString(json.RawMessage(raw)) {
			t.Fatalf("%q was not blank", raw)
		}
	}
	for _, raw := range []string{`"value"`, `" "`, "0"} {
		if isBlankJSONString(json.RawMessage(raw)) {
			t.Fatalf("%q was reported blank", raw)
		}
	}
}

func TestCoverageOpenCaptchaFailures(t *testing.T) {
	generator := NewGenerator(NewRegistry())
	ctx := context.Background()

	if _, err := generator.openCaptcha(ctx, configuration.Configuration{}, ""); err == nil ||
		!strings.Contains(err.Error(), "no CAPTCHA provider is selected") {
		t.Fatalf("empty selection error = %v", err)
	}
	if _, err := generator.openCaptcha(ctx, configuration.Configuration{}, "ghost"); err == nil ||
		!strings.Contains(err.Error(), "unknown provider") {
		t.Fatalf("unknown provider error = %v", err)
	}

	registry := NewRegistry()
	if err := registry.RegisterCaptcha(
		cmdCovDescriptor("test.captcha", port.ProviderCaptcha),
		func(context.Context, port.ProviderConfig) (port.CaptchaSolver, error) {
			return nil, errors.New("factory exploded")
		},
	); err != nil {
		t.Fatalf("register failing factory: %v", err)
	}
	generator = NewGenerator(registry)
	_, err := generator.openCaptcha(
		ctx,
		configuration.Configuration{},
		"test.captcha",
	)
	if err == nil || !errors.Is(err, domain.ErrPlugin) ||
		!strings.Contains(err.Error(), "factory exploded") {
		t.Fatalf("factory error = %v", err)
	}

	nilRegistry := NewRegistry()
	if err := nilRegistry.RegisterCaptcha(
		cmdCovDescriptor("test.nil", port.ProviderCaptcha),
		func(context.Context, port.ProviderConfig) (port.CaptchaSolver, error) {
			return nil, nil
		},
	); err != nil {
		t.Fatalf("register nil factory: %v", err)
	}
	_, err = NewGenerator(nilRegistry).openCaptcha(
		ctx,
		configuration.Configuration{},
		"test.nil",
	)
	if err == nil || !strings.Contains(err.Error(), "factory returned no solver") {
		t.Fatalf("nil solver error = %v", err)
	}
}

func TestCoverageOpenCaptchaResolvesSecret(t *testing.T) {
	const variable = "LGC_COV_CAPTCHA_KEY"
	t.Setenv(variable, "coverage-secret")

	registry := NewRegistry()
	var captured port.ProviderConfig
	if err := registry.RegisterCaptcha(
		cmdCovDescriptor("test.captcha", port.ProviderCaptcha),
		func(_ context.Context, providerConfig port.ProviderConfig) (port.CaptchaSolver, error) {
			captured = providerConfig
			return &cmdCovSolver{}, nil
		},
	); err != nil {
		t.Fatalf("register CAPTCHA: %v", err)
	}

	solver, err := NewGenerator(registry).openCaptcha(
		context.Background(),
		configuration.Configuration{
			PluginConfig: map[string]port.ProviderConfig{
				"test.captcha": {
					"api_key_ref": json.RawMessage(`"env:` + variable + `"`),
					"model":       json.RawMessage(`"model"`),
				},
			},
		},
		"test.captcha",
	)
	if err != nil {
		t.Fatalf("open CAPTCHA failed: %v", err)
	}
	if solver == nil {
		t.Fatal("open CAPTCHA returned a nil solver")
	}
	var key string
	if err := json.Unmarshal(captured["api_key"], &key); err != nil {
		t.Fatalf("decode injected api_key: %v", err)
	}
	if key != "coverage-secret" {
		t.Fatalf("injected api_key = %q", key)
	}

	var nilConfig port.ProviderConfig = nil
	if err := registry.RegisterCaptcha(
		cmdCovDescriptor("test.noconfig", port.ProviderCaptcha),
		func(_ context.Context, providerConfig port.ProviderConfig) (port.CaptchaSolver, error) {
			nilConfig = providerConfig
			return &cmdCovSolver{}, nil
		},
	); err != nil {
		t.Fatalf("register second CAPTCHA: %v", err)
	}
	if _, err := NewGenerator(registry).openCaptcha(
		context.Background(),
		configuration.Configuration{},
		"test.noconfig",
	); err != nil {
		t.Fatalf("open CAPTCHA without provider config failed: %v", err)
	}
	if nilConfig == nil {
		t.Fatal("factory received a nil provider configuration")
	}
}

type roundRobinTestSolver struct {
	answer string
}

func (s *roundRobinTestSolver) Solve(context.Context, domain.CaptchaChallenge) (string, error) {
	return s.answer, nil
}

func TestRoundRobinCaptchaSolverAlternates(t *testing.T) {
	registry := NewRegistry()
	if err := registry.RegisterCaptcha(
		cmdCovDescriptor("test.first", port.ProviderCaptcha),
		func(context.Context, port.ProviderConfig) (port.CaptchaSolver, error) {
			return &roundRobinTestSolver{answer: "first"}, nil
		},
	); err != nil {
		t.Fatalf("register first: %v", err)
	}
	if err := registry.RegisterCaptcha(
		cmdCovDescriptor("test.second", port.ProviderCaptcha),
		func(context.Context, port.ProviderConfig) (port.CaptchaSolver, error) {
			return &roundRobinTestSolver{answer: "second"}, nil
		},
	); err != nil {
		t.Fatalf("register second: %v", err)
	}
	bundle := &ExecutionResources{}
	defer func() { _ = bundle.Close() }()
	solver, err := NewGenerator(registry).openConfiguredCaptcha(
		context.Background(),
		configuration.Configuration{
			CaptchaStrategy:  configuration.CaptchaStrategyRoundRobin,
			CaptchaProviders: []string{"test.first", "test.second"},
		},
		bundle,
	)
	if err != nil {
		t.Fatalf("openConfiguredCaptcha: %v", err)
	}
	got1, err := solver.Solve(context.Background(), domain.CaptchaChallenge{})
	if err != nil || got1 != "first" {
		t.Fatalf("first Solve = %q, %v", got1, err)
	}
	got2, err := solver.Solve(context.Background(), domain.CaptchaChallenge{})
	if err != nil || got2 != "second" {
		t.Fatalf("second Solve = %q, %v", got2, err)
	}
	got3, err := solver.Solve(context.Background(), domain.CaptchaChallenge{})
	if err != nil || got3 != "first" {
		t.Fatalf("third Solve = %q, %v", got3, err)
	}
}
