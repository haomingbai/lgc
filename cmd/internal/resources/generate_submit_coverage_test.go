package resources

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/haomingbai/lgc/cmd/internal/arguments"
	"github.com/haomingbai/lgc/cmd/internal/configuration"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

func TestCoverageGenerateSubmitNoNetworkIO(t *testing.T) {
	registry := NewRegistry()
	store := &cmdCovStore{envelope: cmdCovSessionEnvelope(t), found: true}
	cmdCovRegisterStore(t, registry, "test.store", store)

	// Assert that generateSubmit performs zero network calls by failing on any HTTP hit.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected HTTP request during Generate: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)

	invocation := cmdCovSubmitInvocation("int main() {}")
	invocation.Language = "C++20"
	invocation.LanguageSet = true
	invocation.Wait = false
	invocation.WaitSet = true

	bundle, err := NewGenerator(registry).Generate(
		context.Background(),
		invocation,
		cmdCovSubmitConfig(
			server.URL,
			t.TempDir(),
			configuration.PluginSelection{SessionStore: "test.store"},
			nil,
		),
	)
	if err != nil {
		t.Fatalf("submit generation failed: %v", err)
	}
	if bundle.Submit == nil {
		t.Fatal("submit plan is nil")
	}
	if bundle.Submit.SourceText != "int main() {}" {
		t.Fatalf("source text = %q", bundle.Submit.SourceText)
	}
	if bundle.Submit.Language != "C++20" || bundle.Submit.Wait {
		t.Fatalf("submit plan language/wait = %q / %v", bundle.Submit.Language, bundle.Submit.Wait)
	}
	if bundle.Submit.Session == nil || bundle.Submit.Catalog == nil ||
		bundle.Submit.CatalogLoader == nil {
		t.Fatalf("submit bundle is incomplete: %+v", bundle.Submit)
	}
	if bundle.Submit.SessionStore != store {
		t.Fatalf("session store = %v, want the registered fake", bundle.Submit.SessionStore)
	}
	if store.loads != 1 {
		t.Fatalf("store loads = %d, want 1", store.loads)
	}
	if err := bundle.Close(); err != nil {
		t.Fatalf("close failed: %v", err)
	}
	if store.closes != 1 {
		t.Fatalf("store close count = %d, want 1", store.closes)
	}
}

func TestCoverageGenerateSubmitWithCaptcha(t *testing.T) {
	registry := NewRegistry()
	store := &cmdCovStore{envelope: cmdCovSessionEnvelope(t), found: true}
	cmdCovRegisterStore(t, registry, "test.store", store)
	solver := &cmdCovSolver{}
	if err := registry.RegisterCaptcha(
		cmdCovDescriptor("test.captcha", port.ProviderCaptcha),
		func(context.Context, port.ProviderConfig) (port.CaptchaSolver, error) {
			return solver, nil
		},
	); err != nil {
		t.Fatalf("register CAPTCHA: %v", err)
	}

	bundle, err := NewGenerator(registry).Generate(
		context.Background(),
		cmdCovSubmitInvocation("int main() {}"),
		cmdCovSubmitConfig(
			"https://example.test",
			t.TempDir(),
			configuration.PluginSelection{
				SessionStore: "test.store",
				Captcha:      "test.captcha",
			},
			nil,
		),
	)
	if err != nil {
		t.Fatalf("submit generation with CAPTCHA failed: %v", err)
	}
	if bundle.Submit.CaptchaSolver != solver {
		t.Fatalf("CAPTCHA solver = %v, want the registered fake", bundle.Submit.CaptchaSolver)
	}
	if err := bundle.Close(); err != nil {
		t.Fatalf("close failed: %v", err)
	}
	if solver.closes != 1 {
		t.Fatalf("solver close count = %d, want 1", solver.closes)
	}
}

func TestCoverageGenerateSubmitFailures(t *testing.T) {
	const untrustedBaseURL = "https://example.test"

	t.Run("no session store selected", func(t *testing.T) {
		_, err := NewGenerator(NewRegistry()).Generate(
			context.Background(),
			cmdCovSubmitInvocation("code"),
			cmdCovSubmitConfig(untrustedBaseURL, t.TempDir(), configuration.PluginSelection{}, nil),
		)
		if err == nil || !errors.Is(err, domain.ErrPlugin) ||
			!strings.Contains(err.Error(), "no session store is selected") {
			t.Fatalf("error = %v, want ErrPlugin", err)
		}
	})

	t.Run("unknown session store", func(t *testing.T) {
		_, err := NewGenerator(NewRegistry()).Generate(
			context.Background(),
			cmdCovSubmitInvocation("code"),
			cmdCovSubmitConfig(
				untrustedBaseURL,
				t.TempDir(),
				configuration.PluginSelection{SessionStore: "ghost"},
				nil,
			),
		)
		if err == nil || !errors.Is(err, domain.ErrPlugin) ||
			!strings.Contains(err.Error(), "unknown provider") {
			t.Fatalf("error = %v, want unknown provider", err)
		}
	})

	t.Run("session load failure", func(t *testing.T) {
		registry := NewRegistry()
		store := &cmdCovStore{loadErr: errors.New("disk failure")}
		cmdCovRegisterStore(t, registry, "test.store", store)
		_, err := NewGenerator(registry).Generate(
			context.Background(),
			cmdCovSubmitInvocation("code"),
			cmdCovSubmitConfig(
				untrustedBaseURL,
				t.TempDir(),
				configuration.PluginSelection{SessionStore: "test.store"},
				nil,
			),
		)
		if err == nil || !errors.Is(err, domain.ErrPlugin) ||
			!strings.Contains(err.Error(), "disk failure") {
			t.Fatalf("error = %v, want ErrPlugin", err)
		}
		if store.closes != 1 {
			t.Fatalf("store close count = %d, want 1", store.closes)
		}
	})

	t.Run("corrupt session envelope", func(t *testing.T) {
		registry := NewRegistry()
		store := &cmdCovStore{envelope: []byte("not-json"), found: true}
		cmdCovRegisterStore(t, registry, "test.store", store)
		_, err := NewGenerator(registry).Generate(
			context.Background(),
			cmdCovSubmitInvocation("code"),
			cmdCovSubmitConfig(
				untrustedBaseURL,
				t.TempDir(),
				configuration.PluginSelection{SessionStore: "test.store"},
				nil,
			),
		)
		if err == nil || !errors.Is(err, domain.ErrUnauthenticated) {
			t.Fatalf("error = %v, want ErrUnauthenticated", err)
		}
	})

	t.Run("missing source input", func(t *testing.T) {
		registry := NewRegistry()
		store := &cmdCovStore{envelope: cmdCovSessionEnvelope(t), found: true}
		cmdCovRegisterStore(t, registry, "test.store", store)
		_, err := NewGenerator(registry).Generate(
			context.Background(),
			arguments.Invocation{
				Command:       arguments.CommandSubmit,
				ProblemID:     "P1001",
				ProblemIDSet:  true,
				SourcePath:    t.TempDir() + "/absent.cpp",
				SourcePathSet: true,
			},
			cmdCovSubmitConfig(
				untrustedBaseURL,
				t.TempDir(),
				configuration.PluginSelection{SessionStore: "test.store"},
				nil,
			),
		)
		if err == nil || !errors.Is(err, domain.ErrUsage) {
			t.Fatalf("error = %v, want ErrUsage", err)
		}
	})

	t.Run("captcha open failure", func(t *testing.T) {
		registry := NewRegistry()
		store := &cmdCovStore{envelope: cmdCovSessionEnvelope(t), found: true}
		cmdCovRegisterStore(t, registry, "test.store", store)
		if err := registry.RegisterCaptcha(
			cmdCovDescriptor("test.captcha", port.ProviderCaptcha),
			func(context.Context, port.ProviderConfig) (port.CaptchaSolver, error) {
				return nil, errors.New("api_key is required")
			},
		); err != nil {
			t.Fatalf("register CAPTCHA: %v", err)
		}
		_, err := NewGenerator(registry).Generate(
			context.Background(),
			cmdCovSubmitInvocation("code"),
			cmdCovSubmitConfig(
				untrustedBaseURL,
				t.TempDir(),
				configuration.PluginSelection{
					SessionStore: "test.store",
					Captcha:      "test.captcha",
				},
				map[string]port.ProviderConfig{
					"test.captcha": {"api_key": json.RawMessage(`""`)},
				},
			),
		)
		if err == nil || !errors.Is(err, domain.ErrPlugin) {
			t.Fatalf("error = %v, want ErrPlugin", err)
		}
	})

	t.Run("session restore failure", func(t *testing.T) {
		registry := NewRegistry()
		store := &cmdCovStore{envelope: cmdCovSessionEnvelope(t), found: true}
		cmdCovRegisterStore(t, registry, "test.store", store)
		_, err := NewGenerator(registry).Generate(
			context.Background(),
			cmdCovSubmitInvocation("code"),
			cmdCovSubmitConfig(
				"ftp://invalid.example",
				t.TempDir(),
				configuration.PluginSelection{SessionStore: "test.store"},
				nil,
			),
		)
		if err == nil || !errors.Is(err, domain.ErrUnauthenticated) ||
			!strings.Contains(err.Error(), "restore session") {
			t.Fatalf("error = %v, want restore failure", err)
		}
	})

	t.Run("missing language without source extension", func(t *testing.T) {
		registry := NewRegistry()
		store := &cmdCovStore{envelope: cmdCovSessionEnvelope(t), found: true}
		cmdCovRegisterStore(t, registry, "test.store", store)
		_, err := NewGenerator(registry).Generate(
			context.Background(),
			arguments.Invocation{
				Command:       arguments.CommandSubmit,
				ProblemID:     "P1001",
				ProblemIDSet:  true,
				SourceCode:    "int main() {}",
				SourceCodeSet: true,
			},
			cmdCovSubmitConfig(
				untrustedBaseURL,
				t.TempDir(),
				configuration.PluginSelection{SessionStore: "test.store"},
				nil,
			),
		)
		if err == nil || !errors.Is(err, domain.ErrUsage) ||
			!strings.Contains(err.Error(), "submit requires a language") {
			t.Fatalf("error = %v, want ErrUsage", err)
		}
	})

	t.Run("missing language with extensionless source file", func(t *testing.T) {
		registry := NewRegistry()
		store := &cmdCovStore{envelope: cmdCovSessionEnvelope(t), found: true}
		cmdCovRegisterStore(t, registry, "test.store", store)
		sourcePath := filepath.Join(t.TempDir(), "Makefile")
		if err := os.WriteFile(sourcePath, []byte("all:\n"), 0o600); err != nil {
			t.Fatalf("write source file: %v", err)
		}
		_, err := NewGenerator(registry).Generate(
			context.Background(),
			arguments.Invocation{
				Command:       arguments.CommandSubmit,
				ProblemID:     "P1001",
				ProblemIDSet:  true,
				SourcePath:    sourcePath,
				SourcePathSet: true,
			},
			cmdCovSubmitConfig(
				untrustedBaseURL,
				t.TempDir(),
				configuration.PluginSelection{SessionStore: "test.store"},
				nil,
			),
		)
		if err == nil || !errors.Is(err, domain.ErrUsage) ||
			!strings.Contains(err.Error(), "submit requires a language") {
			t.Fatalf("error = %v, want ErrUsage", err)
		}
	})
}

func TestCoverageGenerateSubmitSourceExtensionAllowsOmittedLanguage(t *testing.T) {
	registry := NewRegistry()
	store := &cmdCovStore{envelope: cmdCovSessionEnvelope(t), found: true}
	cmdCovRegisterStore(t, registry, "test.store", store)

	sourcePath := filepath.Join(t.TempDir(), "main.cpp")
	if err := os.WriteFile(sourcePath, []byte("int main() {}"), 0o600); err != nil {
		t.Fatalf("write source file: %v", err)
	}

	bundle, err := NewGenerator(registry).Generate(
		context.Background(),
		arguments.Invocation{
			Command:       arguments.CommandSubmit,
			ProblemID:     "P1001",
			ProblemIDSet:  true,
			SourcePath:    sourcePath,
			SourcePathSet: true,
		},
		cmdCovSubmitConfig(
			"https://example.test",
			t.TempDir(),
			configuration.PluginSelection{SessionStore: "test.store"},
			nil,
		),
	)
	if err != nil {
		t.Fatalf("Generate returned error: %v", err)
	}
	defer func() { _ = bundle.Close() }()
	if bundle.Submit.Language != "" {
		t.Fatalf("Language = %q, want empty", bundle.Submit.Language)
	}
	if bundle.Submit.SourcePath != sourcePath {
		t.Fatalf("SourcePath = %q, want %q", bundle.Submit.SourcePath, sourcePath)
	}
	if bundle.Submit.SourceText != "int main() {}" {
		t.Fatalf("SourceText = %q", bundle.Submit.SourceText)
	}
}
