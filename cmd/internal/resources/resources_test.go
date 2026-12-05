package resources

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/haomingbai/lgc/cmd/internal/arguments"
	"github.com/haomingbai/lgc/cmd/internal/configuration"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
	captchacommand "github.com/haomingbai/lgc/plugin/captcha/command"
	captchamultimodal "github.com/haomingbai/lgc/plugin/captcha/multimodal"
	problemhttp "github.com/haomingbai/lgc/plugin/problem/http"
	sessionfile "github.com/haomingbai/lgc/plugin/sessionstore/file"
)

type fakeSolver struct{}

func (fakeSolver) Solve(
	_ context.Context,
	_ domain.CaptchaChallenge,
) (string, error) {
	return "answer", nil
}

type fakeStore struct {
	envelope []byte
	found    bool
}

func (s *fakeStore) Load(
	_ context.Context,
	_ string,
) ([]byte, bool, error) {
	return s.envelope, s.found, nil
}

func (s *fakeStore) Save(_ context.Context, _ string, envelope []byte) error {
	s.envelope = append([]byte(nil), envelope...)
	s.found = true
	return nil
}

func (s *fakeStore) Delete(_ context.Context, _ string) error {
	s.envelope = nil
	s.found = false
	return nil
}

type fakeProblemLoader struct{}

func (fakeProblemLoader) Load(
	_ context.Context,
	problemID string,
) (domain.Problem, error) {
	return domain.Problem{ID: problemID}, nil
}

func captchaDescriptor(id string) port.Descriptor {
	return port.Descriptor{
		ID:         id,
		Version:    "test",
		APIVersion: 1,
		Kind:       port.ProviderCaptcha,
	}
}

func sessionStoreDescriptor(id string) port.Descriptor {
	return port.Descriptor{
		ID:         id,
		Version:    "test",
		APIVersion: 1,
		Kind:       port.ProviderSessionStore,
	}
}

func fakeCaptchaFactory(
	context.Context,
	port.ProviderConfig,
) (port.CaptchaSolver, error) {
	return fakeSolver{}, nil
}

func TestRegistryValidation(t *testing.T) {
	registry := NewRegistry()
	descriptor := captchaDescriptor("test.captcha")

	if err := registry.RegisterCaptcha(descriptor, fakeCaptchaFactory); err != nil {
		t.Fatalf("first registration failed: %v", err)
	}
	if err := registry.RegisterCaptcha(descriptor, fakeCaptchaFactory); err == nil {
		t.Fatal("duplicate registration succeeded")
	} else if !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("duplicate error = %v, want ErrPlugin", err)
	}

	wrongKind := captchaDescriptor("test.wrong-kind")
	wrongKind.Kind = port.ProviderSessionStore
	if err := registry.RegisterCaptcha(wrongKind, fakeCaptchaFactory); err == nil {
		t.Fatal("kind mismatch was accepted")
	}

	wrongVersion := captchaDescriptor("test.wrong-version")
	wrongVersion.APIVersion = 2
	if err := registry.RegisterCaptcha(wrongVersion, fakeCaptchaFactory); err == nil {
		t.Fatal("incompatible API version was accepted")
	}

	emptyID := captchaDescriptor("")
	if err := registry.RegisterCaptcha(emptyID, fakeCaptchaFactory); err == nil {
		t.Fatal("empty provider ID was accepted")
	}

	valid := captchaDescriptor("test.nil-factory")
	if err := registry.RegisterCaptcha(valid, nil); err == nil {
		t.Fatal("nil factory was accepted")
	}
}

func TestBundledRegistry(t *testing.T) {
	registry, err := NewBundledRegistry()
	if err != nil {
		t.Fatalf("NewBundledRegistry returned error: %v", err)
	}
	for _, providerID := range []string{
		captchacommand.ProviderID,
		captchamultimodal.ProviderID,
	} {
		if _, ok := registry.captchaFactory(providerID); !ok {
			t.Fatalf("CAPTCHA provider %q is not registered", providerID)
		}
		if !registry.HasProvider(port.ProviderCaptcha, providerID) || !registry.KnownProvider(providerID) {
			t.Fatalf("catalog missing CAPTCHA provider %q", providerID)
		}
	}
	if _, ok := registry.sessionStoreFactory(sessionfile.ProviderID); !ok {
		t.Fatal("file session store is not registered")
	}
	if !registry.HasProvider(port.ProviderSessionStore, sessionfile.ProviderID) {
		t.Fatal("catalog missing file session store")
	}
	if _, ok := registry.problemLoaderFactory(problemhttp.ProviderID); !ok {
		t.Fatal("HTTP problem loader is not registered")
	}
	if !registry.HasProvider(port.ProviderProblemLoader, problemhttp.ProviderID) {
		t.Fatal("catalog missing HTTP problem loader")
	}
	defaults := registry.DefaultConfigs()
	if _, ok := defaults[captchamultimodal.ProviderID]; !ok {
		t.Fatal("DefaultConfigs missing multimodal defaults")
	}
	if _, ok := defaults[captchacommand.ProviderID]; ok {
		t.Fatal("DefaultConfigs should omit empty command defaults")
	}
	if err := registry.ValidateConfig(captchamultimodal.ProviderID, defaults[captchamultimodal.ProviderID]); err != nil {
		t.Fatalf("ValidateConfig multimodal default failed: %v", err)
	}
	if err := registry.ValidateConfig(captchamultimodal.ProviderID, nil); err == nil {
		t.Fatal("ValidateConfig multimodal nil unexpectedly succeeded")
	}
}

func TestGenerateStaticCommands(t *testing.T) {
	generator := NewGenerator(NewBundledRegistry2(t))
	configPath := filepath.Join(t.TempDir(), "config.json")
	for _, command := range []arguments.Command{
		arguments.CommandHelp,
		arguments.CommandVersion,
		arguments.CommandConfigInit,
		arguments.CommandConfigShow,
		arguments.CommandConfigPath,
	} {
		bundle, err := generator.Generate(
			context.Background(),
			arguments.Invocation{Command: command},
			configuration.Configuration{Path: configPath},
		)
		if err != nil {
			t.Fatalf("%s generation failed: %v", command, err)
		}
		if bundle.Login != nil || bundle.Submit != nil || bundle.Problem != nil {
			t.Fatalf("%s unexpectedly populated live command plans", command)
		}
		if err := bundle.Close(); err != nil {
			t.Fatalf("%s close failed: %v", command, err)
		}
		if err := bundle.Close(); err != nil {
			t.Fatalf("%s second close failed: %v", command, err)
		}
	}
}

func NewBundledRegistry2(t *testing.T) *Registry {
	t.Helper()
	registry, err := NewBundledRegistry()
	if err != nil {
		t.Fatalf("NewBundledRegistry returned error: %v", err)
	}
	return registry
}

func TestGenerateSubmitRequiresSavedSession(t *testing.T) {
	registry := NewRegistry()
	store := &fakeStore{}
	if err := registry.RegisterSessionStore(
		sessionStoreDescriptor("test.store"),
		func(context.Context, port.ProviderConfig) (port.SessionStore, error) {
			return store, nil
		},
	); err != nil {
		t.Fatalf("register store: %v", err)
	}

	_, err := NewGenerator(registry).Generate(
		context.Background(),
		arguments.Invocation{
			Command:       arguments.CommandSubmit,
			ProblemID:     "P1001",
			ProblemIDSet:  true,
			SourceCode:    "int main() {}",
			SourceCodeSet: true,
		},
		configuration.Configuration{
			Profile:    "default",
			BaseURL:    "https://example.test",
			SessionDir: t.TempDir(),
			Plugins: configuration.PluginSelection{
				SessionStore: "test.store",
			},
		},
	)
	if err == nil || !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("error = %v, want ErrUnauthenticated", err)
	}
}

func TestGenerateLoginCreatesSession(t *testing.T) {
	registry := NewRegistry()
	store := &fakeStore{}
	if err := registry.RegisterCaptcha(
		captchaDescriptor("test.captcha"),
		fakeCaptchaFactory,
	); err != nil {
		t.Fatalf("register captcha: %v", err)
	}
	if err := registry.RegisterSessionStore(
		sessionStoreDescriptor("test.store"),
		func(context.Context, port.ProviderConfig) (port.SessionStore, error) {
			return store, nil
		},
	); err != nil {
		t.Fatalf("register store: %v", err)
	}

	bundle, err := NewGenerator(registry).Generate(
		context.Background(),
		arguments.Invocation{
			Command:    arguments.CommandLogin,
			Account:    "cli-user",
			AccountSet: true,
		},
		configuration.Configuration{
			Profile:        "default",
			BaseURL:        "https://example.test",
			RequestTimeout: 5 * time.Second,
			CaptchaRetries: 0,
			SessionDir:     t.TempDir(),
			Plugins: configuration.PluginSelection{
				Captcha:      "test.captcha",
				SessionStore: "test.store",
			},
		},
	)
	if err != nil {
		t.Fatalf("login generation failed: %v", err)
	}
	if bundle.Login == nil || bundle.Login.SessionStore == nil || bundle.Login.Session == nil {
		t.Fatalf("login bundle is incomplete: %+v", bundle)
	}
	if bundle.Login.Account != "cli-user" {
		t.Fatalf("login account = %q, want cli-user", bundle.Login.Account)
	}
	if err := bundle.Close(); err != nil {
		t.Fatalf("close failed: %v", err)
	}
}

func TestGenerateProblemAnonymous(t *testing.T) {
	registry := NewRegistry()
	store := &fakeStore{}
	if err := registry.RegisterSessionStore(
		sessionStoreDescriptor("test.store"),
		func(context.Context, port.ProviderConfig) (port.SessionStore, error) {
			return store, nil
		},
	); err != nil {
		t.Fatalf("register store: %v", err)
	}
	if err := registry.RegisterProblemLoader(
		port.Descriptor{
			ID:         "test.loader",
			Version:    "test",
			APIVersion: 1,
			Kind:       port.ProviderProblemLoader,
		},
		func(
			context.Context,
			port.AuthorizedRequester,
			port.ProviderConfig,
		) (port.ProblemLoader, error) {
			return fakeProblemLoader{}, nil
		},
	); err != nil {
		t.Fatalf("register loader: %v", err)
	}

	bundle, err := NewGenerator(registry).Generate(
		context.Background(),
		arguments.Invocation{
			Command:      arguments.CommandProblem,
			ProblemID:    "P1001",
			ProblemIDSet: true,
			RawProblem:   true,
		},
		configuration.Configuration{
			Profile:    "default",
			BaseURL:    "https://example.test",
			SessionDir: t.TempDir(),
			Plugins: configuration.PluginSelection{
				SessionStore:  "test.store",
				ProblemLoader: "test.loader",
			},
		},
	)
	if err != nil {
		t.Fatalf("problem generation failed: %v", err)
	}
	if bundle.Problem == nil || bundle.Problem.Loader == nil || bundle.Problem.ProblemID != "P1001" {
		t.Fatalf("problem bundle is incomplete: %+v", bundle)
	}
	if !bundle.OutputJSON {
		t.Fatal("problem --raw should set OutputJSON")
	}
	if err := bundle.Close(); err != nil {
		t.Fatalf("close failed: %v", err)
	}
}

func TestReadSourceExactlyOnce(t *testing.T) {
	generator := &Generator{stdin: strings.NewReader("stdin source")}
	source, err := generator.readSource(arguments.Invocation{SourceStdin: true})
	if err != nil || source != "stdin source" {
		t.Fatalf("stdin source = %q, err = %v", source, err)
	}

	source, err = generator.readSource(arguments.Invocation{
		SourceCode:    "code source",
		SourceCodeSet: true,
	})
	if err != nil || source != "code source" {
		t.Fatalf("code source = %q, err = %v", source, err)
	}

	path := filepath.Join(t.TempDir(), "main.cpp")
	if err := os.WriteFile(path, []byte("file source"), 0o600); err != nil {
		t.Fatalf("write source file: %v", err)
	}
	source, err = generator.readSource(arguments.Invocation{
		SourcePath:    path,
		SourcePathSet: true,
	})
	if err != nil || source != "file source" {
		t.Fatalf("file source = %q, err = %v", source, err)
	}

	if _, err := generator.readSource(arguments.Invocation{}); err == nil {
		t.Fatal("missing source input was accepted")
	}
}

func TestResolveCaptchaProviderConfig(t *testing.T) {
	t.Setenv("LGC_TEST_CAPTCHA_KEY", "resolved-secret")
	providerConfig := port.ProviderConfig{
		"api_key_ref": json.RawMessage(`"env:LGC_TEST_CAPTCHA_KEY"`),
		"model":       json.RawMessage(`"model-name"`),
	}
	resolved, err := resolveCaptchaProviderConfig(providerConfig)
	if err != nil {
		t.Fatalf("resolveCaptchaProviderConfig returned error: %v", err)
	}
	var apiKey string
	if err := json.Unmarshal(resolved["api_key"], &apiKey); err != nil {
		t.Fatalf("decode resolved api_key: %v", err)
	}
	if apiKey != "resolved-secret" {
		t.Fatalf("api_key = %q", apiKey)
	}
	if _, present := providerConfig["api_key"]; present {
		t.Fatal("source provider configuration was mutated")
	}

	literal := port.ProviderConfig{
		"api_key":     json.RawMessage(`"literal-secret"`),
		"api_key_ref": json.RawMessage(`"env:LGC_TEST_CAPTCHA_KEY_MISSING"`),
	}
	resolved, err = resolveCaptchaProviderConfig(literal)
	if err != nil {
		t.Fatalf("literal api_key returned error: %v", err)
	}
	if err := json.Unmarshal(resolved["api_key"], &apiKey); err != nil {
		t.Fatalf("decode literal api_key: %v", err)
	}
	if apiKey != "literal-secret" {
		t.Fatalf("literal api_key = %q", apiKey)
	}

	missing := port.ProviderConfig{
		"api_key_ref": json.RawMessage(`"env:LGC_TEST_CAPTCHA_KEY_MISSING"`),
	}
	_, err = resolveCaptchaProviderConfig(missing)
	if err == nil || !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("missing variable error = %v, want ErrPlugin", err)
	}
	if !strings.Contains(err.Error(), "LGC_TEST_CAPTCHA_KEY_MISSING") {
		t.Fatalf("error does not name the missing variable: %v", err)
	}

	t.Setenv("LGC_TEST_CAPTCHA_BLANK", "   ")
	blank := port.ProviderConfig{
		"api_key_ref": json.RawMessage(`"env:LGC_TEST_CAPTCHA_BLANK"`),
	}
	if _, err := resolveCaptchaProviderConfig(blank); err == nil || !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("blank variable error = %v, want ErrPlugin", err)
	}

	unsupported := port.ProviderConfig{
		"api_key_ref": json.RawMessage(`"file:/tmp/key"`),
	}
	if _, err := resolveCaptchaProviderConfig(unsupported); err == nil {
		t.Fatal("unsupported secret reference scheme was accepted")
	}
}
