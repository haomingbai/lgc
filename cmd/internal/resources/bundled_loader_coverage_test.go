package resources

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/haomingbai/lgc/cmd/internal/arguments"
	"github.com/haomingbai/lgc/cmd/internal/configuration"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

func TestCoverageOpenSessionStoreFailures(t *testing.T) {
	generator := NewGenerator(NewRegistry())
	ctx := context.Background()

	if _, err := generator.openSessionStore(ctx, configuration.Configuration{}); err == nil ||
		!strings.Contains(err.Error(), "no session store is selected") {
		t.Fatalf("empty selection error = %v", err)
	}
	if _, err := generator.openSessionStore(
		ctx,
		configuration.Configuration{
			Plugins: configuration.PluginSelection{SessionStore: "ghost"},
		},
	); err == nil || !strings.Contains(err.Error(), "unknown provider") {
		t.Fatalf("unknown provider error = %v", err)
	}

	failing := NewRegistry()
	if err := failing.RegisterSessionStore(
		cmdCovDescriptor("test.fail", port.ProviderSessionStore),
		func(context.Context, port.ProviderConfig) (port.SessionStore, error) {
			return nil, errors.New("open failed")
		},
	); err != nil {
		t.Fatalf("register failing store: %v", err)
	}
	_, err := NewGenerator(failing).openSessionStore(
		ctx,
		configuration.Configuration{
			SessionDir: t.TempDir(),
			Plugins:    configuration.PluginSelection{SessionStore: "test.fail"},
		},
	)
	if err == nil || !errors.Is(err, domain.ErrPlugin) ||
		!strings.Contains(err.Error(), "open failed") {
		t.Fatalf("factory error = %v", err)
	}

	empty := NewRegistry()
	if err := empty.RegisterSessionStore(
		cmdCovDescriptor("test.empty", port.ProviderSessionStore),
		func(context.Context, port.ProviderConfig) (port.SessionStore, error) {
			return nil, nil
		},
	); err != nil {
		t.Fatalf("register nil store: %v", err)
	}
	_, err = NewGenerator(empty).openSessionStore(
		ctx,
		configuration.Configuration{
			SessionDir: t.TempDir(),
			Plugins:    configuration.PluginSelection{SessionStore: "test.empty"},
		},
	)
	if err == nil || !strings.Contains(err.Error(), "factory returned no store") {
		t.Fatalf("nil store error = %v", err)
	}
}

func TestCoverageOpenSessionStoreRootPolicy(t *testing.T) {
	sessionDirectory := t.TempDir()
	ctx := context.Background()

	cases := []struct {
		name     string
		configs  map[string]port.ProviderConfig
		wantRoot string
	}{
		{
			name:     "missing provider config uses the session directory",
			configs:  nil,
			wantRoot: sessionDirectory,
		},
		{
			name: "null root uses the session directory",
			configs: map[string]port.ProviderConfig{
				"test.store": {"root": json.RawMessage(`null`)},
			},
			wantRoot: sessionDirectory,
		},
		{
			name: "blank string root uses the session directory",
			configs: map[string]port.ProviderConfig{
				"test.store": {"root": json.RawMessage(`""`)},
			},
			wantRoot: sessionDirectory,
		},
		{
			name: "explicit root is preserved",
			configs: map[string]port.ProviderConfig{
				"test.store": {"root": json.RawMessage(`"/explicit/root"`)},
			},
			wantRoot: "/explicit/root",
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			registry := NewRegistry()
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

			store, err := NewGenerator(registry).openSessionStore(
				ctx,
				configuration.Configuration{
					SessionDir:   sessionDirectory,
					PluginConfig: testCase.configs,
					Plugins:      configuration.PluginSelection{SessionStore: "test.store"},
				},
			)
			if err != nil {
				t.Fatalf("open store failed: %v", err)
			}
			if store == nil {
				t.Fatal("open store returned nil")
			}
			var root string
			if err := json.Unmarshal(captured["root"], &root); err != nil {
				t.Fatalf("decode root: %v", err)
			}
			if root != testCase.wantRoot {
				t.Fatalf("root = %q, want %q", root, testCase.wantRoot)
			}
		})
	}
}

func TestCoverageOpenProblemLoaderFailures(t *testing.T) {
	generator := NewGenerator(NewRegistry())
	ctx := context.Background()

	if _, err := generator.openProblemLoader(
		ctx,
		configuration.Configuration{},
		nil,
	); err == nil || !strings.Contains(err.Error(), "no problem loader is selected") {
		t.Fatalf("empty selection error = %v", err)
	}
	if _, err := generator.openProblemLoader(
		ctx,
		configuration.Configuration{
			Plugins: configuration.PluginSelection{ProblemLoader: "ghost"},
		},
		nil,
	); err == nil || !strings.Contains(err.Error(), "unknown provider") {
		t.Fatalf("unknown provider error = %v", err)
	}

	failing := NewRegistry()
	if err := failing.RegisterProblemLoader(
		cmdCovDescriptor("test.fail", port.ProviderProblemLoader),
		func(
			context.Context,
			port.AuthorizedRequester,
			port.ProviderConfig,
		) (port.ProblemLoader, error) {
			return nil, errors.New("loader open failed")
		},
	); err != nil {
		t.Fatalf("register failing loader: %v", err)
	}
	_, err := NewGenerator(failing).openProblemLoader(
		ctx,
		configuration.Configuration{
			Plugins: configuration.PluginSelection{ProblemLoader: "test.fail"},
		},
		nil,
	)
	if err == nil || !errors.Is(err, domain.ErrPlugin) ||
		!strings.Contains(err.Error(), "loader open failed") {
		t.Fatalf("factory error = %v", err)
	}

	empty := NewRegistry()
	if err := empty.RegisterProblemLoader(
		cmdCovDescriptor("test.empty", port.ProviderProblemLoader),
		func(
			context.Context,
			port.AuthorizedRequester,
			port.ProviderConfig,
		) (port.ProblemLoader, error) {
			return nil, nil
		},
	); err != nil {
		t.Fatalf("register nil loader: %v", err)
	}
	_, err = NewGenerator(empty).openProblemLoader(
		ctx,
		configuration.Configuration{
			Plugins: configuration.PluginSelection{ProblemLoader: "test.empty"},
		},
		nil,
	)
	if err == nil || !strings.Contains(err.Error(), "factory returned no loader") {
		t.Fatalf("nil loader error = %v", err)
	}
}

func TestCoverageOpenProblemLoaderPassesRequester(t *testing.T) {
	registry := NewRegistry()
	requester := cmdCovRequester{}
	var received port.AuthorizedRequester
	var receivedConfig port.ProviderConfig
	if err := registry.RegisterProblemLoader(
		cmdCovDescriptor("test.loader", port.ProviderProblemLoader),
		func(
			_ context.Context,
			authorized port.AuthorizedRequester,
			providerConfig port.ProviderConfig,
		) (port.ProblemLoader, error) {
			received = authorized
			receivedConfig = providerConfig
			return cmdCovLoader{}, nil
		},
	); err != nil {
		t.Fatalf("register loader: %v", err)
	}

	loader, err := NewGenerator(registry).openProblemLoader(
		context.Background(),
		configuration.Configuration{
			Plugins: configuration.PluginSelection{ProblemLoader: "test.loader"},
		},
		requester,
	)
	if err != nil {
		t.Fatalf("open loader failed: %v", err)
	}
	if loader == nil {
		t.Fatal("open loader returned nil")
	}
	if received != requester {
		t.Fatalf("factory requester = %v, want the supplied requester", received)
	}
	if receivedConfig != nil {
		t.Fatalf("provider configuration = %v, want nil", receivedConfig)
	}
}

func TestCoverageReadSourceValidation(t *testing.T) {
	generator := &Generator{}

	_, err := generator.readSource(arguments.Invocation{
		SourcePath:    filepath.Join(t.TempDir(), "absent.cpp"),
		SourcePathSet: true,
	})
	if err == nil || !errors.Is(err, domain.ErrUsage) ||
		!strings.Contains(err.Error(), "read source file") {
		t.Fatalf("missing file error = %v", err)
	}

	if _, err := generator.readSource(arguments.Invocation{
		SourceStdin: true,
	}); err == nil ||
		!errors.Is(err, domain.ErrUsage) ||
		!strings.Contains(err.Error(), "standard input is not available") {
		t.Fatalf("nil stdin error = %v", err)
	}

	generator = &Generator{stdin: cmdCovErrorReader{}}
	if _, err := generator.readSource(arguments.Invocation{
		SourceStdin: true,
	}); err == nil ||
		!errors.Is(err, domain.ErrUsage) ||
		!strings.Contains(err.Error(), "injected read failure") {
		t.Fatalf("read error = %v", err)
	}

	generator = &Generator{stdin: io.LimitReader(cmdCovEndlessReader{}, maxSourceBytes+1)}
	if _, err := generator.readSource(arguments.Invocation{
		SourceStdin: true,
	}); err == nil ||
		!strings.Contains(err.Error(), "input exceeds") {
		t.Fatalf("oversized stdin error = %v", err)
	}

	generator = &Generator{stdin: strings.NewReader("ignored")}
	source, err := generator.readSource(arguments.Invocation{
		SourceCode:    "",
		SourceCodeSet: true,
	})
	if err != nil || source != "" {
		t.Fatalf("empty code source = %q, %v", source, err)
	}
}

func TestCoverageReadFileBounded(t *testing.T) {
	if _, err := readFileBounded(
		filepath.Join(t.TempDir(), "missing.cpp"),
		100,
	); err == nil {
		t.Fatal("missing file was accepted")
	}

	directory := t.TempDir()
	if _, err := readFileBounded(directory, 100); err == nil {
		t.Fatal("directory read was accepted")
	}

	path := filepath.Join(t.TempDir(), "main.cpp")
	if err := os.WriteFile(path, []byte("0123456789"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	_, err := readFileBounded(path, 4)
	if err == nil || !strings.Contains(err.Error(), "source file exceeds 4 bytes") {
		t.Fatalf("oversized file error = %v", err)
	}

	data, err := readFileBounded(path, 10)
	if err != nil || string(data) != "0123456789" {
		t.Fatalf("bounded read = %q, %v", data, err)
	}
}
