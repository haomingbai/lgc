package resources

import (
	"context"
	"testing"
	"time"

	"github.com/haomingbai/lgc/cmd/internal/arguments"
	"github.com/haomingbai/lgc/cmd/internal/configuration"
	"github.com/haomingbai/lgc/lib/port"
	"github.com/haomingbai/lgc/lib/session"
)

func cmdCovSessionEnvelope(t *testing.T) []byte {
	t.Helper()
	value, err := session.NewSession(session.SessionOptions{
		BaseURL: "https://snapshot.example",
	})
	if err != nil {
		t.Fatalf("create snapshot session: %v", err)
	}
	t.Cleanup(func() {
		_ = value.Close()
	})
	envelope, err := session.EncodeSessionSnapshot(value.Snapshot())
	if err != nil {
		t.Fatalf("encode snapshot: %v", err)
	}
	return envelope
}

func cmdCovSubmitConfig(
	baseURL string,
	sessionDirectory string,
	plugins configuration.PluginSelection,
	providerConfigs map[string]port.ProviderConfig,
) configuration.Configuration {
	return configuration.Configuration{
		Profile:        "default",
		BaseURL:        baseURL,
		RequestTimeout: 2 * time.Second,
		JudgeTimeout:   2 * time.Second,
		PollInterval:   10 * time.Millisecond,
		SessionDir:     sessionDirectory,
		Plugins:        plugins,
		PluginConfig:   providerConfigs,
	}
}

func cmdCovSubmitInvocation(source string) arguments.Invocation {
	return arguments.Invocation{
		Command:       arguments.CommandSubmit,
		ProblemID:     "P1001",
		ProblemIDSet:  true,
		Language:      "C++20",
		LanguageSet:   true,
		SourceCode:    source,
		SourceCodeSet: true,
	}
}

func cmdCovRegisterStore(
	t *testing.T,
	registry *Registry,
	id string,
	store port.SessionStore,
) {
	t.Helper()
	if err := registry.RegisterSessionStore(
		cmdCovDescriptor(id, port.ProviderSessionStore),
		func(context.Context, port.ProviderConfig) (port.SessionStore, error) {
			return store, nil
		},
	); err != nil {
		t.Fatalf("register session store %s: %v", id, err)
	}
}

func cmdCovRegisterLoader(
	t *testing.T,
	registry *Registry,
	id string,
	loader port.ProblemLoader,
) {
	t.Helper()
	if err := registry.RegisterProblemLoader(
		cmdCovDescriptor(id, port.ProviderProblemLoader),
		func(
			context.Context,
			port.AuthorizedRequester,
			port.ProviderConfig,
		) (port.ProblemLoader, error) {
			return loader, nil
		},
	); err != nil {
		t.Fatalf("register problem loader %s: %v", id, err)
	}
}
