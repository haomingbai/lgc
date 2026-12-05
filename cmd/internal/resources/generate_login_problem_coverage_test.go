package resources

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/haomingbai/lgc/cmd/internal/arguments"
	"github.com/haomingbai/lgc/cmd/internal/configuration"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

func TestCoverageGenerateLoginPaths(t *testing.T) {
	t.Run("missing captcha selection", func(t *testing.T) {
		registry := NewRegistry()
		cmdCovRegisterStore(t, registry, "test.store", &cmdCovStore{})
		_, err := NewGenerator(registry).Generate(
			context.Background(),
			arguments.Invocation{Command: arguments.CommandLogin},
			configuration.Configuration{
				BaseURL:    "https://example.test",
				SessionDir: t.TempDir(),
				Plugins:    configuration.PluginSelection{SessionStore: "test.store"},
			},
		)
		if err == nil || !errors.Is(err, domain.ErrPlugin) ||
			!strings.Contains(err.Error(), "no CAPTCHA provider is selected") {
			t.Fatalf("error = %v, want missing CAPTCHA", err)
		}
	})

	t.Run("missing session store selection", func(t *testing.T) {
		registry := NewRegistry()
		if err := registry.RegisterCaptcha(
			cmdCovDescriptor("test.captcha", port.ProviderCaptcha),
			cmdCovCaptchaFactory,
		); err != nil {
			t.Fatalf("register CAPTCHA: %v", err)
		}
		_, err := NewGenerator(registry).Generate(
			context.Background(),
			arguments.Invocation{Command: arguments.CommandLogin},
			configuration.Configuration{
				BaseURL:    "https://example.test",
				SessionDir: t.TempDir(),
				Plugins:    configuration.PluginSelection{Captcha: "test.captcha"},
			},
		)
		if err == nil || !errors.Is(err, domain.ErrPlugin) ||
			!strings.Contains(err.Error(), "no session store is selected") {
			t.Fatalf("error = %v, want missing store", err)
		}
	})

	t.Run("captcha factory failure", func(t *testing.T) {
		registry := NewRegistry()
		if err := registry.RegisterCaptcha(
			cmdCovDescriptor("test.captcha", port.ProviderCaptcha),
			func(context.Context, port.ProviderConfig) (port.CaptchaSolver, error) {
				return nil, errors.New("captcha factory failed")
			},
		); err != nil {
			t.Fatalf("register CAPTCHA: %v", err)
		}
		cmdCovRegisterStore(t, registry, "test.store", &cmdCovStore{})
		_, err := NewGenerator(registry).Generate(
			context.Background(),
			arguments.Invocation{Command: arguments.CommandLogin},
			configuration.Configuration{
				BaseURL:    "https://example.test",
				SessionDir: t.TempDir(),
				Plugins: configuration.PluginSelection{
					Captcha:      "test.captcha",
					SessionStore: "test.store",
				},
			},
		)
		if err == nil || !errors.Is(err, domain.ErrPlugin) ||
			!strings.Contains(err.Error(), "captcha factory failed") {
			t.Fatalf("error = %v, want factory failure", err)
		}
	})

	t.Run("captcha factory returns nil", func(t *testing.T) {
		registry := NewRegistry()
		if err := registry.RegisterCaptcha(
			cmdCovDescriptor("test.captcha", port.ProviderCaptcha),
			func(context.Context, port.ProviderConfig) (port.CaptchaSolver, error) {
				return nil, nil
			},
		); err != nil {
			t.Fatalf("register CAPTCHA: %v", err)
		}
		cmdCovRegisterStore(t, registry, "test.store", &cmdCovStore{})
		_, err := NewGenerator(registry).Generate(
			context.Background(),
			arguments.Invocation{Command: arguments.CommandLogin},
			configuration.Configuration{
				BaseURL:    "https://example.test",
				SessionDir: t.TempDir(),
				Plugins: configuration.PluginSelection{
					Captcha:      "test.captcha",
					SessionStore: "test.store",
				},
			},
		)
		if err == nil || !strings.Contains(err.Error(), "factory returned no solver") {
			t.Fatalf("error = %v, want nil solver", err)
		}
	})

	t.Run("success applies the session root", func(t *testing.T) {
		sessionDirectory := t.TempDir()
		registry := NewRegistry()
		if err := registry.RegisterCaptcha(
			cmdCovDescriptor("test.captcha", port.ProviderCaptcha),
			cmdCovCaptchaFactory,
		); err != nil {
			t.Fatalf("register CAPTCHA: %v", err)
		}
		var captured port.ProviderConfig
		if err := registry.RegisterSessionStore(
			cmdCovDescriptor("test.store", port.ProviderSessionStore),
			func(_ context.Context, providerConfig port.ProviderConfig) (port.SessionStore, error) {
				captured = providerConfig
				return &cmdCovStore{}, nil
			},
		); err != nil {
			t.Fatalf("register store: %v", err)
		}
		bundle, err := NewGenerator(registry).Generate(
			context.Background(),
			arguments.Invocation{Command: arguments.CommandLogin},
			configuration.Configuration{
				BaseURL:        "https://example.test",
				RequestTimeout: 2 * time.Second,
				SessionDir:     sessionDirectory,
				Account:        "alice",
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
		if bundle.Login.Account != "alice" {
			t.Fatalf("account = %q, want alice", bundle.Login.Account)
		}
		var root string
		if err := json.Unmarshal(captured["root"], &root); err != nil {
			t.Fatalf("decode session root: %v", err)
		}
		if root != sessionDirectory {
			t.Fatalf("session root = %q, want %q", root, sessionDirectory)
		}
		if err := bundle.Close(); err != nil {
			t.Fatalf("close failed: %v", err)
		}
	})
}

func TestCoverageGenerateProblemPaths(t *testing.T) {
	loader := cmdCovLoader{}

	t.Run("anonymous without a session store", func(t *testing.T) {
		registry := NewRegistry()
		cmdCovRegisterLoader(t, registry, "test.loader", loader)
		bundle, err := NewGenerator(registry).Generate(
			context.Background(),
			arguments.Invocation{Command: arguments.CommandProblem, ProblemID: "P1001"},
			configuration.Configuration{
				BaseURL:    "https://example.test",
				SessionDir: t.TempDir(),
				Plugins:    configuration.PluginSelection{ProblemLoader: "test.loader"},
			},
		)
		if err != nil {
			t.Fatalf("anonymous problem generation failed: %v", err)
		}
		if bundle.Problem == nil || bundle.Problem.Loader == nil || bundle.Problem.ProblemID != "P1001" {
			t.Fatalf("anonymous problem bundle is incomplete: %+v", bundle)
		}
		if err := bundle.Close(); err != nil {
			t.Fatalf("close failed: %v", err)
		}
	})

	t.Run("session load failure", func(t *testing.T) {
		registry := NewRegistry()
		cmdCovRegisterStore(t, registry, "test.store", &cmdCovStore{
			loadErr: errors.New("load failed"),
		})
		cmdCovRegisterLoader(t, registry, "test.loader", loader)
		_, err := NewGenerator(registry).Generate(
			context.Background(),
			arguments.Invocation{Command: arguments.CommandProblem},
			configuration.Configuration{
				BaseURL:    "https://example.test",
				SessionDir: t.TempDir(),
				Plugins: configuration.PluginSelection{
					SessionStore:  "test.store",
					ProblemLoader: "test.loader",
				},
			},
		)
		if err == nil || !errors.Is(err, domain.ErrPlugin) {
			t.Fatalf("error = %v, want ErrPlugin", err)
		}
	})

	t.Run("corrupt session envelope", func(t *testing.T) {
		registry := NewRegistry()
		cmdCovRegisterStore(t, registry, "test.store", &cmdCovStore{
			envelope: []byte(`{"version":99}`),
			found:    true,
		})
		cmdCovRegisterLoader(t, registry, "test.loader", loader)
		_, err := NewGenerator(registry).Generate(
			context.Background(),
			arguments.Invocation{Command: arguments.CommandProblem},
			configuration.Configuration{
				BaseURL:    "https://example.test",
				SessionDir: t.TempDir(),
				Plugins: configuration.PluginSelection{
					SessionStore:  "test.store",
					ProblemLoader: "test.loader",
				},
			},
		)
		if err == nil || !errors.Is(err, domain.ErrUnauthenticated) {
			t.Fatalf("error = %v, want ErrUnauthenticated", err)
		}
	})

	t.Run("session restore failure", func(t *testing.T) {
		registry := NewRegistry()
		cmdCovRegisterStore(t, registry, "test.store", &cmdCovStore{
			envelope: cmdCovSessionEnvelope(t),
			found:    true,
		})
		cmdCovRegisterLoader(t, registry, "test.loader", loader)
		_, err := NewGenerator(registry).Generate(
			context.Background(),
			arguments.Invocation{Command: arguments.CommandProblem},
			configuration.Configuration{
				BaseURL:    "ftp://invalid.example",
				SessionDir: t.TempDir(),
				Plugins: configuration.PluginSelection{
					SessionStore:  "test.store",
					ProblemLoader: "test.loader",
				},
			},
		)
		if err == nil || !errors.Is(err, domain.ErrUnauthenticated) ||
			!strings.Contains(err.Error(), "restore session") {
			t.Fatalf("error = %v, want restore failure", err)
		}
	})

	t.Run("restored session", func(t *testing.T) {
		registry := NewRegistry()
		cmdCovRegisterStore(t, registry, "test.store", &cmdCovStore{
			envelope: cmdCovSessionEnvelope(t),
			found:    true,
		})
		cmdCovRegisterLoader(t, registry, "test.loader", loader)
		bundle, err := NewGenerator(registry).Generate(
			context.Background(),
			arguments.Invocation{Command: arguments.CommandProblem},
			configuration.Configuration{
				BaseURL:    "https://example.test",
				SessionDir: t.TempDir(),
				Plugins: configuration.PluginSelection{
					SessionStore:  "test.store",
					ProblemLoader: "test.loader",
				},
			},
		)
		if err != nil {
			t.Fatalf("restored problem generation failed: %v", err)
		}
		if bundle.Problem == nil || bundle.Problem.Loader == nil {
			t.Fatalf("restored problem bundle is incomplete: %+v", bundle)
		}
		if err := bundle.Close(); err != nil {
			t.Fatalf("close failed: %v", err)
		}
	})

	loaderFailures := []struct {
		name  string
		setup func(t *testing.T, registry *Registry)
		want  string
	}{
		{
			name:  "no loader selected",
			setup: func(*testing.T, *Registry) {},
			want:  "no problem loader is selected",
		},
		{
			name:  "unknown loader",
			setup: func(*testing.T, *Registry) {},
			want:  "unknown provider",
		},
		{
			name: "factory failure",
			setup: func(t *testing.T, registry *Registry) {
				t.Helper()
				if err := registry.RegisterProblemLoader(
					cmdCovDescriptor("test.loader", port.ProviderProblemLoader),
					func(
						context.Context,
						port.AuthorizedRequester,
						port.ProviderConfig,
					) (port.ProblemLoader, error) {
						return nil, errors.New("loader factory failed")
					},
				); err != nil {
					t.Fatalf("register loader: %v", err)
				}
			},
			want: "loader factory failed",
		},
		{
			name: "nil loader",
			setup: func(t *testing.T, registry *Registry) {
				t.Helper()
				if err := registry.RegisterProblemLoader(
					cmdCovDescriptor("test.loader", port.ProviderProblemLoader),
					func(
						context.Context,
						port.AuthorizedRequester,
						port.ProviderConfig,
					) (port.ProblemLoader, error) {
						return nil, nil
					},
				); err != nil {
					t.Fatalf("register loader: %v", err)
				}
			},
			want: "factory returned no loader",
		},
	}
	selected := []string{"", "ghost", "test.loader", "test.loader"}

	for index, testCase := range loaderFailures {
		testCase := testCase
		selection := selected[index]
		t.Run(testCase.name, func(t *testing.T) {
			registry := NewRegistry()
			testCase.setup(t, registry)
			_, err := NewGenerator(registry).Generate(
				context.Background(),
				arguments.Invocation{Command: arguments.CommandProblem},
				configuration.Configuration{
					BaseURL:    "https://example.test",
					SessionDir: t.TempDir(),
					Plugins:    configuration.PluginSelection{ProblemLoader: selection},
				},
			)
			if err == nil || !errors.Is(err, domain.ErrPlugin) ||
				!strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("error = %v, want %q", err, testCase.want)
			}
		})
	}
}

func TestCoverageGenerateConfigCommandsErrors(t *testing.T) {
	generator := NewGenerator(NewBundledRegistry2(t))

	// Invalid raw JSON causes configuration.Encode to fail in config show.
	_, err := generator.Generate(
		context.Background(),
		arguments.Invocation{Command: arguments.CommandConfigShow},
		configuration.Configuration{
			PluginConfig: map[string]port.ProviderConfig{
				"bad": {"x": json.RawMessage(`{`)},
			},
		},
	)
	if err == nil {
		t.Fatal("config show with malformed raw JSON succeeded")
	}

	// Missing config environment fails default path resolution for init and path.
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "APPDATA", "USERPROFILE"} {
		t.Setenv(name, "")
	}
	for _, command := range []arguments.Command{
		arguments.CommandConfigInit,
		arguments.CommandConfigPath,
	} {
		if _, err := generator.Generate(
			context.Background(),
			arguments.Invocation{Command: command},
			configuration.Configuration{},
		); !errors.Is(err, domain.ErrUsage) {
			t.Fatalf("%s without path env error = %v, want ErrUsage", command, err)
		}
	}
}
