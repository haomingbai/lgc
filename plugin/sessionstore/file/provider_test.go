package file

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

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

func newTestStore(t *testing.T, root string) port.SessionStore {
	t.Helper()
	store, err := NewStore(context.Background(), testConfig(t, map[string]any{"root": root}))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	return store
}

func TestSaveLoadRoundTrip(t *testing.T) {
	root := filepath.Join(t.TempDir(), "sessions")
	store := newTestStore(t, root)
	envelope := []byte(`{"version":1,"secret":"opaque"}`)

	if err := store.Save(context.Background(), "default", envelope); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, present, err := store.Load(context.Background(), "default")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !present {
		t.Fatal("Load reported absence")
	}
	if string(loaded) != string(envelope) {
		t.Fatalf("Load = %q, want %q", loaded, envelope)
	}

	fileInfo, err := os.Stat(filepath.Join(root, "default.json"))
	if err != nil {
		t.Fatalf("stat envelope: %v", err)
	}
	if mode := fileInfo.Mode().Perm(); mode != 0o600 {
		t.Fatalf("envelope mode = %o, want 600", mode)
	}
	rootInfo, err := os.Stat(root)
	if err != nil {
		t.Fatalf("stat root: %v", err)
	}
	if mode := rootInfo.Mode().Perm(); mode != 0o700 {
		t.Fatalf("root mode = %o, want 700", mode)
	}
}

func TestSaveReplacesAtomically(t *testing.T) {
	root := t.TempDir()
	store := newTestStore(t, root)
	ctx := context.Background()

	if err := store.Save(ctx, "default", []byte("first")); err != nil {
		t.Fatalf("first Save: %v", err)
	}
	if err := store.Save(ctx, "default", []byte("second")); err != nil {
		t.Fatalf("second Save: %v", err)
	}
	loaded, present, err := store.Load(ctx, "default")
	if err != nil || !present {
		t.Fatalf("Load: %v, present=%v", err, present)
	}
	if string(loaded) != "second" {
		t.Fatalf("Load = %q, want replacement", loaded)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("root has %d entries, want only the envelope", len(entries))
	}
}

func TestLoadMissing(t *testing.T) {
	store := newTestStore(t, t.TempDir())
	envelope, present, err := store.Load(context.Background(), "default")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if present || envelope != nil {
		t.Fatalf("Load = %v, %v; want nil, false", envelope, present)
	}
}

func TestDeleteIdempotent(t *testing.T) {
	root := t.TempDir()
	store := newTestStore(t, root)
	ctx := context.Background()
	if err := store.Save(ctx, "default", []byte("secret")); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := store.Delete(ctx, "default"); err != nil {
		t.Fatalf("first Delete: %v", err)
	}
	if err := store.Delete(ctx, "default"); err != nil {
		t.Fatalf("second Delete: %v", err)
	}
	if _, present, err := store.Load(ctx, "default"); err != nil || present {
		t.Fatalf("Load after Delete = present %v, err %v", present, err)
	}
}

func TestProfileValidation(t *testing.T) {
	store := newTestStore(t, t.TempDir())
	for _, profile := range []string{"", ".", "..", "a/b", `a\b`, "../escape", "with space", "0123456789012345678901234567890123456789012345678901234567890123456789"} {
		if _, _, err := store.Load(context.Background(), profile); !errors.Is(err, domain.ErrPlugin) {
			t.Errorf("Load(%q) error = %v, want ErrPlugin", profile, err)
		}
		if err := store.Save(context.Background(), profile, []byte("x")); !errors.Is(err, domain.ErrPlugin) {
			t.Errorf("Save(%q) error = %v, want ErrPlugin", profile, err)
		}
	}
}

func TestConfigStrict(t *testing.T) {
	if _, err := NewStore(context.Background(), testConfig(t, map[string]any{"unknown": true})); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("unknown field error = %v, want ErrPlugin", err)
	}
}

func TestDefaultRoot(t *testing.T) {
	stateHome := t.TempDir()
	home := t.TempDir()
	localAppData := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("HOME", home)
	t.Setenv("LOCALAPPDATA", localAppData)
	store, err := NewStore(context.Background(), nil)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	if err := store.Save(context.Background(), "default", []byte("snapshot")); err != nil {
		t.Fatalf("Save: %v", err)
	}
	var path string
	switch runtime.GOOS {
	case "windows":
		path = filepath.Join(localAppData, "lgc", "sessions", "default.json")
	case "darwin":
		path = filepath.Join(
			home,
			"Library",
			"Application Support",
			"lgc",
			"sessions",
			"default.json",
		)
	default:
		path = filepath.Join(stateHome, "lgc", "sessions", "default.json")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("default envelope missing at %s: %v", path, err)
	}
}

func TestCancelledContext(t *testing.T) {
	store := newTestStore(t, t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := store.Load(ctx, "default"); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("Load canceled error = %v, want ErrPlugin", err)
	}
	if err := store.Save(ctx, "default", []byte("x")); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("Save canceled error = %v, want ErrPlugin", err)
	}
}
