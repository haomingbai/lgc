package resources

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/haomingbai/lgc/cmd/internal/configuration"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

func TestCoverageGenerateSubmitRecordUpdate(t *testing.T) {
	newBundle := func(t *testing.T, updateID string) (*ExecutionResources, *cmdCovUpdateSource) {
		t.Helper()
		registry := NewRegistry()
		store := &cmdCovStore{envelope: cmdCovSessionEnvelope(t), found: true}
		cmdCovRegisterStore(t, registry, "test.store", store)
		server := cmdCovRuntimeServer(t, http.StatusOK, cmdCovFullRoutes)
		bundle, err := NewGenerator(registry).Generate(
			context.Background(),
			cmdCovSubmitInvocation("code"),
			cmdCovSubmitConfig(
				server.URL,
				t.TempDir(),
				configuration.PluginSelection{
					SessionStore: "test.store",
					RecordUpdate: updateID,
				},
				nil,
			),
		)
		if err != nil {
			t.Fatalf("submit generation with update %q failed: %v", updateID, err)
		}
		return bundle, nil
	}

	t.Run("unregistered source falls back", func(t *testing.T) {
		bundle, _ := newBundle(t, "missing.update")
		if bundle.RecordUpdateSource != nil {
			t.Fatal("unregistered update source was selected")
		}
		if err := bundle.Close(); err != nil {
			t.Fatalf("close failed: %v", err)
		}
	})

	t.Run("factory failure", func(t *testing.T) {
		registry := NewRegistry()
		store := &cmdCovStore{envelope: cmdCovSessionEnvelope(t), found: true}
		cmdCovRegisterStore(t, registry, "test.store", store)
		if err := registry.RegisterRecordUpdateSource(
			cmdCovDescriptor("test.update", port.ProviderRecordUpdate),
			func(
				context.Context,
				port.AuthorizedRequester,
				port.ProviderConfig,
			) (port.RecordUpdateSource, error) {
				return nil, errors.New("update factory failed")
			},
		); err != nil {
			t.Fatalf("register update source: %v", err)
		}
		server := cmdCovRuntimeServer(t, http.StatusOK, cmdCovFullRoutes)
		_, err := NewGenerator(registry).Generate(
			context.Background(),
			cmdCovSubmitInvocation("code"),
			cmdCovSubmitConfig(
				server.URL,
				t.TempDir(),
				configuration.PluginSelection{
					SessionStore: "test.store",
					RecordUpdate: "test.update",
				},
				nil,
			),
		)
		if err == nil || !errors.Is(err, domain.ErrPlugin) ||
			!strings.Contains(err.Error(), "update factory failed") {
			t.Fatalf("error = %v, want ErrPlugin", err)
		}
	})

	t.Run("nil factory result", func(t *testing.T) {
		registry := NewRegistry()
		store := &cmdCovStore{envelope: cmdCovSessionEnvelope(t), found: true}
		cmdCovRegisterStore(t, registry, "test.store", store)
		if err := registry.RegisterRecordUpdateSource(
			cmdCovDescriptor("test.update", port.ProviderRecordUpdate),
			func(
				context.Context,
				port.AuthorizedRequester,
				port.ProviderConfig,
			) (port.RecordUpdateSource, error) {
				return nil, nil
			},
		); err != nil {
			t.Fatalf("register update source: %v", err)
		}
		server := cmdCovRuntimeServer(t, http.StatusOK, cmdCovFullRoutes)
		bundle, err := NewGenerator(registry).Generate(
			context.Background(),
			cmdCovSubmitInvocation("code"),
			cmdCovSubmitConfig(
				server.URL,
				t.TempDir(),
				configuration.PluginSelection{
					SessionStore: "test.store",
					RecordUpdate: "test.update",
				},
				nil,
			),
		)
		if err != nil {
			t.Fatalf("nil update source generation failed: %v", err)
		}
		if bundle.RecordUpdateSource != nil {
			t.Fatal("nil update source was stored")
		}
		if err := bundle.Close(); err != nil {
			t.Fatalf("close failed: %v", err)
		}
	})

	t.Run("selected source is tracked and closed", func(t *testing.T) {
		registry := NewRegistry()
		store := &cmdCovStore{envelope: cmdCovSessionEnvelope(t), found: true}
		cmdCovRegisterStore(t, registry, "test.store", store)
		update := &cmdCovUpdateSource{}
		if err := registry.RegisterRecordUpdateSource(
			cmdCovDescriptor("test.update", port.ProviderRecordUpdate),
			func(
				context.Context,
				port.AuthorizedRequester,
				port.ProviderConfig,
			) (port.RecordUpdateSource, error) {
				return update, nil
			},
		); err != nil {
			t.Fatalf("register update source: %v", err)
		}
		server := cmdCovRuntimeServer(t, http.StatusOK, cmdCovFullRoutes)
		bundle, err := NewGenerator(registry).Generate(
			context.Background(),
			cmdCovSubmitInvocation("code"),
			cmdCovSubmitConfig(
				server.URL,
				t.TempDir(),
				configuration.PluginSelection{
					SessionStore: "test.store",
					RecordUpdate: "test.update",
				},
				nil,
			),
		)
		if err != nil {
			t.Fatalf("selected update source generation failed: %v", err)
		}
		if bundle.RecordUpdateSource != update {
			t.Fatalf("update source = %v, want the registered fake", bundle.RecordUpdateSource)
		}
		if err := bundle.Close(); err != nil {
			t.Fatalf("close failed: %v", err)
		}
		if update.closes != 1 {
			t.Fatalf("update source close count = %d, want 1", update.closes)
		}
	})
}
