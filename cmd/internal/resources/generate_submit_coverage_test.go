package resources

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/haomingbai/lgc/cmd/internal/arguments"
	"github.com/haomingbai/lgc/cmd/internal/configuration"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

func TestCoverageGenerateSubmitRuntime(t *testing.T) {
	registry := NewRegistry()
	store := &cmdCovStore{envelope: cmdCovSessionEnvelope(t), found: true}
	cmdCovRegisterStore(t, registry, "test.store", store)
	server := cmdCovRuntimeServer(t, http.StatusOK, cmdCovFullRoutes)

	bundle, err := NewGenerator(registry).Generate(
		context.Background(),
		cmdCovSubmitInvocation("int main() {}"),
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
	if bundle.SourceText != "int main() {}" {
		t.Fatalf("source text = %q", bundle.SourceText)
	}
	if bundle.LuoguSession == nil || bundle.Catalog == nil ||
		bundle.SubmissionBuilder == nil || bundle.SubmissionExecutor == nil ||
		bundle.JudgeObserver == nil {
		t.Fatalf("submit bundle is incomplete: %+v", bundle)
	}
	if bundle.SessionStore != store {
		t.Fatalf("session store = %v, want the registered fake", bundle.SessionStore)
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
	server := cmdCovRuntimeServer(t, http.StatusOK, cmdCovFullRoutes)

	bundle, err := NewGenerator(registry).Generate(
		context.Background(),
		cmdCovSubmitInvocation("int main() {}"),
		cmdCovSubmitConfig(
			server.URL,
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
	if bundle.Captcha != solver {
		t.Fatalf("CAPTCHA solver = %v, want the registered fake", bundle.Captcha)
	}
	if err := bundle.Close(); err != nil {
		t.Fatalf("close failed: %v", err)
	}
	if solver.closes != 1 {
		t.Fatalf("solver close count = %d, want 1", solver.closes)
	}
}

func TestCoverageGenerateSubmitRouteFallback(t *testing.T) {
	registry := NewRegistry()
	store := &cmdCovStore{envelope: cmdCovSessionEnvelope(t), found: true}
	cmdCovRegisterStore(t, registry, "test.store", store)
	server := cmdCovRuntimeServer(t, http.StatusOK, cmdCovPartialRoutes)

	bundle, err := NewGenerator(registry).Generate(
		context.Background(),
		cmdCovSubmitInvocation("int main() {}"),
		cmdCovSubmitConfig(
			server.URL,
			t.TempDir(),
			configuration.PluginSelection{SessionStore: "test.store"},
			nil,
		),
	)
	if err != nil {
		t.Fatalf("submit generation with fallback routes failed: %v", err)
	}
	if bundle.SubmissionExecutor == nil || bundle.JudgeObserver == nil {
		t.Fatalf("fallback submit bundle is incomplete: %+v", bundle)
	}
	if err := bundle.Close(); err != nil {
		t.Fatalf("close failed: %v", err)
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

	t.Run("secret resolution failure", func(t *testing.T) {
		registry := NewRegistry()
		store := &cmdCovStore{envelope: cmdCovSessionEnvelope(t), found: true}
		cmdCovRegisterStore(t, registry, "test.store", store)
		if err := registry.RegisterCaptcha(
			cmdCovDescriptor("test.captcha", port.ProviderCaptcha),
			cmdCovCaptchaFactory,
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
					"test.captcha": {"api_key": json.RawMessage(`7`)},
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

	t.Run("runtime config unauthorized", func(t *testing.T) {
		registry := NewRegistry()
		store := &cmdCovStore{envelope: cmdCovSessionEnvelope(t), found: true}
		cmdCovRegisterStore(t, registry, "test.store", store)
		server := cmdCovRuntimeServer(t, http.StatusUnauthorized, ``)
		_, err := NewGenerator(registry).Generate(
			context.Background(),
			cmdCovSubmitInvocation("code"),
			cmdCovSubmitConfig(
				server.URL,
				t.TempDir(),
				configuration.PluginSelection{SessionStore: "test.store"},
				nil,
			),
		)
		if err == nil || !errors.Is(err, domain.ErrUnauthenticated) {
			t.Fatalf("error = %v, want ErrUnauthenticated", err)
		}
	})

	t.Run("runtime config server failure", func(t *testing.T) {
		registry := NewRegistry()
		store := &cmdCovStore{envelope: cmdCovSessionEnvelope(t), found: true}
		cmdCovRegisterStore(t, registry, "test.store", store)
		server := cmdCovRuntimeServer(t, http.StatusInternalServerError, ``)
		_, err := NewGenerator(registry).Generate(
			context.Background(),
			cmdCovSubmitInvocation("code"),
			cmdCovSubmitConfig(
				server.URL,
				t.TempDir(),
				configuration.PluginSelection{SessionStore: "test.store"},
				nil,
			),
		)
		if err == nil || !errors.Is(err, domain.ErrMalformedUpstream) {
			t.Fatalf("error = %v, want ErrMalformedUpstream", err)
		}
	})

	t.Run("runtime config malformed body", func(t *testing.T) {
		registry := NewRegistry()
		store := &cmdCovStore{envelope: cmdCovSessionEnvelope(t), found: true}
		cmdCovRegisterStore(t, registry, "test.store", store)
		server := cmdCovRuntimeServer(t, http.StatusOK, `{"route":`)
		_, err := NewGenerator(registry).Generate(
			context.Background(),
			cmdCovSubmitInvocation("code"),
			cmdCovSubmitConfig(
				server.URL,
				t.TempDir(),
				configuration.PluginSelection{SessionStore: "test.store"},
				nil,
			),
		)
		if err == nil || !errors.Is(err, domain.ErrMalformedUpstream) {
			t.Fatalf("error = %v, want ErrMalformedUpstream", err)
		}
	})
}
