package file

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

// pluginsFileRegistrar records typed session-store registrations.
type pluginsFileRegistrar struct {
	descriptor port.Descriptor
	factory    port.SessionStoreFactory
	calls      int
}

func (*pluginsFileRegistrar) RegisterCaptcha(port.Descriptor, port.CaptchaFactory) error {
	return errors.New("unexpected captcha registration")
}

func (*pluginsFileRegistrar) RegisterRecordUpdateSource(port.Descriptor, port.RecordUpdateSourceFactory) error {
	return errors.New("unexpected record update registration")
}

func (*pluginsFileRegistrar) RegisterProblemLoader(port.Descriptor, port.ProblemLoaderFactory) error {
	return errors.New("unexpected problem loader registration")
}

func (r *pluginsFileRegistrar) RegisterSessionStore(
	descriptor port.Descriptor,
	factory port.SessionStoreFactory,
) error {
	r.calls++
	r.descriptor = descriptor
	r.factory = factory
	return nil
}

// pluginsFileStagedContext reports nil until failFrom Err calls have happened,
// then reports the configured error. It makes the second context check in a
// store operation observable without any real cancellation timing.
type pluginsFileStagedContext struct {
	context.Context
	calls    int
	failFrom int
	err      error
}

func (c *pluginsFileStagedContext) Err() error {
	c.calls++
	if c.calls >= c.failFrom {
		return c.err
	}
	return nil
}

func TestCoverageFileStoreRegistration(t *testing.T) {
	provider := NewProvider()
	if provider == nil {
		t.Fatal("NewProvider returned nil")
	}
	descriptor := provider.Descriptor()
	if descriptor.ID != ProviderID ||
		descriptor.Version != "0.0.0" ||
		descriptor.APIVersion != APIVersion ||
		descriptor.Kind != port.ProviderSessionStore {
		t.Fatalf("Descriptor() = %+v", descriptor)
	}

	registrar := &pluginsFileRegistrar{}
	if err := provider.Register(context.Background(), registrar); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if registrar.calls != 1 {
		t.Fatalf("registration calls = %d, want 1", registrar.calls)
	}
	if registrar.descriptor != descriptor {
		t.Fatalf("registered descriptor = %+v, want %+v", registrar.descriptor, descriptor)
	}
	if registrar.factory == nil {
		t.Fatal("registered factory is nil")
	}

	root := filepath.Join(t.TempDir(), "registered")
	store, err := registrar.factory(context.Background(), testConfig(t, map[string]any{"root": root}))
	if err != nil {
		t.Fatalf("factory: %v", err)
	}
	if err := store.Save(context.Background(), "default", []byte("envelope")); err != nil {
		t.Fatalf("Save through registered factory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "default.json")); err != nil {
		t.Fatalf("registered store did not persist the envelope: %v", err)
	}

	if err := provider.Register(context.Background(), nil); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("Register(nil registrar) error = %v, want ErrPlugin", err)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	registrar.calls = 0
	if err := provider.Register(canceled, registrar); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("Register(canceled) error = %v, want ErrPlugin", err)
	}
	if registrar.calls != 0 {
		t.Fatalf("canceled Register registered %d times, want 0", registrar.calls)
	}

	registrar.calls = 0
	if err := provider.Register(nil, registrar); err != nil {
		t.Fatalf("Register(nil context) error = %v", err)
	}
	if registrar.calls != 1 {
		t.Fatalf("Register(nil context) calls = %d, want 1", registrar.calls)
	}
}

func TestCoverageFileStoreRootSelection(t *testing.T) {
	base := t.TempDir()
	fallbackRoot := filepath.Join(base, "fallback")
	configuredRoot := filepath.Join(base, "configured")
	ctx := context.Background()

	store, err := NewStoreWithRoot(ctx, nil, fallbackRoot)
	if err != nil {
		t.Fatalf("NewStoreWithRoot(fallback): %v", err)
	}
	if err := store.Save(ctx, "default", []byte("fallback-envelope")); err != nil {
		t.Fatalf("Save(fallback): %v", err)
	}
	if _, err := os.Stat(filepath.Join(fallbackRoot, "default.json")); err != nil {
		t.Fatalf("fallback root was not used: %v", err)
	}

	store, err = NewStoreWithRoot(
		ctx,
		testConfig(t, map[string]any{"root": configuredRoot}),
		fallbackRoot,
	)
	if err != nil {
		t.Fatalf("NewStoreWithRoot(configured): %v", err)
	}
	if err := store.Save(ctx, "default", []byte("configured-envelope")); err != nil {
		t.Fatalf("Save(configured): %v", err)
	}
	if _, err := os.Stat(filepath.Join(configuredRoot, "default.json")); err != nil {
		t.Fatalf("configured root was not used: %v", err)
	}

	nilContextRoot := filepath.Join(base, "nil-context")
	store, err = NewStore(nil, testConfig(t, map[string]any{"root": nilContextRoot}))
	if err != nil {
		t.Fatalf("NewStore(nil context): %v", err)
	}
	if err := store.Save(ctx, "default", []byte("nil-context-envelope")); err != nil {
		t.Fatalf("Save(nil context store): %v", err)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := NewStore(canceled, nil); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("NewStore(canceled) error = %v, want ErrPlugin", err)
	}

	if _, err := NewStore(ctx, testConfig(t, map[string]any{"root": "bad\x00root"})); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("NewStore(NUL root) error = %v, want ErrPlugin", err)
	}
	if _, err := NewStoreWithRoot(ctx, nil, "bad\x00fallback"); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("NewStoreWithRoot(NUL fallback) error = %v, want ErrPlugin", err)
	}
}

func TestCoverageFileStoreValidateAndDefaultConfig(t *testing.T) {
	provider := NewProvider()
	defaults := provider.DefaultConfig()
	if defaults == nil {
		t.Fatal("DefaultConfig() returned nil")
	}
	if string(defaults["root"]) != `""` {
		t.Fatalf("DefaultConfig()[root] = %s, want empty JSON string", defaults["root"])
	}
	if err := provider.ValidateConfig(defaults); err != nil {
		t.Fatalf("ValidateConfig(DefaultConfig()): %v", err)
	}
	if err := provider.ValidateConfig(nil); err != nil {
		t.Fatalf("ValidateConfig(nil): %v", err)
	}
	if err := provider.ValidateConfig(testConfig(t, map[string]any{"root": "bad\x00root"})); err == nil {
		t.Fatal("ValidateConfig accepted NUL byte in root")
	}
	if err := provider.ValidateConfig(testConfig(t, map[string]any{"unknown": true})); err == nil {
		t.Fatal("ValidateConfig accepted unknown field")
	}

	// syncDirectory is best-effort and must ignore missing directories.
	syncDirectory(filepath.Join(t.TempDir(), "does-not-exist"))
}

func TestCoverageFileStoreDefaultRootFailure(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "")
	if _, err := NewStore(context.Background(), nil); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("NewStore without HOME error = %v, want ErrPlugin", err)
	}
}

func TestCoverageFileStoreRejectsUnresolvableRoot(t *testing.T) {
	if runtime.GOOS == "darwin" {
		// Darwin still resolves the path of a removed working directory, so
		// filepath.Abs cannot be made to fail this way.
		t.Skip("deleted working directories stay resolvable on macOS")
	}
	original, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	directory := t.TempDir()
	if err := os.Chdir(directory); err != nil {
		t.Fatalf("Chdir: %v", err)
	}
	defer func() {
		if err := os.Chdir(original); err != nil {
			t.Fatalf("restore working directory: %v", err)
		}
	}()
	if err := os.Remove(directory); err != nil {
		t.Fatalf("remove working directory: %v", err)
	}
	if _, err := NewStore(
		context.Background(),
		testConfig(t, map[string]any{"root": "relative-sessions"}),
	); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("NewStore(relative root, deleted cwd) error = %v, want ErrPlugin", err)
	}
}

func TestCoverageFileStoreLoadFailures(t *testing.T) {
	root := t.TempDir()
	store := newTestStore(t, root)
	ctx := context.Background()

	blocked := filepath.Join(root, "blocked.json")
	if err := os.Mkdir(blocked, 0o700); err != nil {
		t.Fatalf("create blocking directory: %v", err)
	}
	envelope, present, err := store.Load(ctx, "blocked")
	if !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("Load(directory) error = %v, want ErrPlugin", err)
	}
	if present {
		t.Fatal("Load(directory) reported presence")
	}
	if envelope != nil {
		t.Fatalf("Load(directory) envelope = %q, want nil", envelope)
	}

	if err := store.Save(ctx, "saved", []byte("payload")); err != nil {
		t.Fatalf("Save(saved): %v", err)
	}
	staged := &pluginsFileStagedContext{
		Context:  context.Background(),
		failFrom: 2,
		err:      context.Canceled,
	}
	envelope, present, err = store.Load(staged, "saved")
	if !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("Load(staged context) error = %v, want ErrPlugin", err)
	}
	if present || envelope != nil {
		t.Fatalf("Load(staged context) = %q, %v; want nil, false", envelope, present)
	}
}

func TestCoverageFileStoreSaveRootFailure(t *testing.T) {
	base := t.TempDir()
	rootFile := filepath.Join(base, "not-a-directory")
	if err := os.WriteFile(rootFile, []byte("occupied"), 0o600); err != nil {
		t.Fatalf("create root file: %v", err)
	}
	store := newTestStore(t, rootFile)
	if err := store.Save(context.Background(), "default", []byte("payload")); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("Save(file root) error = %v, want ErrPlugin", err)
	}
}

func TestCoverageFileStoreSaveContextFailureCleansTemporaryFile(t *testing.T) {
	root := t.TempDir()
	store := newTestStore(t, root)
	staged := &pluginsFileStagedContext{
		Context:  context.Background(),
		failFrom: 2,
		err:      context.Canceled,
	}
	if err := store.Save(staged, "default", []byte("payload")); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("Save(staged context) error = %v, want ErrPlugin", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 0 {
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		t.Fatalf("temporary file leaked after failed Save: %v", names)
	}
}

func TestCoverageFileStoreSaveRenameFailure(t *testing.T) {
	root := t.TempDir()
	store := newTestStore(t, root)
	target := filepath.Join(root, "default.json")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatalf("create blocking target: %v", err)
	}
	if err := store.Save(context.Background(), "default", []byte("payload")); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("Save over directory error = %v, want ErrPlugin", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".") {
			t.Fatalf("temporary file leaked after failed rename: %s", entry.Name())
		}
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("blocking target disappeared: %v", err)
	}
}

func TestCoverageFileStoreDeleteFailures(t *testing.T) {
	root := t.TempDir()
	store := newTestStore(t, root)
	ctx := context.Background()

	if err := store.Delete(ctx, "bad/name"); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("Delete(invalid profile) error = %v, want ErrPlugin", err)
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := store.Delete(canceled, "default"); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("Delete(canceled) error = %v, want ErrPlugin", err)
	}

	blocked := filepath.Join(root, "blocked.json")
	if err := os.Mkdir(blocked, 0o700); err != nil {
		t.Fatalf("create blocking directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(blocked, "keep"), []byte("x"), 0o600); err != nil {
		t.Fatalf("populate blocking directory: %v", err)
	}
	if err := store.Delete(ctx, "blocked"); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("Delete(non-empty directory) error = %v, want ErrPlugin", err)
	}
	if _, err := os.Stat(filepath.Join(blocked, "keep")); err != nil {
		t.Fatalf("Delete removed blocking contents: %v", err)
	}
}

func TestCoverageFileStoreConfigDecoding(t *testing.T) {
	config, err := decodeConfig(nil)
	if err != nil {
		t.Fatalf("decodeConfig(nil): %v", err)
	}
	if config.Root != "" {
		t.Fatalf("decodeConfig(nil).Root = %q, want empty", config.Root)
	}

	if _, err := decodeConfig(port.ProviderConfig{"root": json.RawMessage("{")}); err == nil {
		t.Fatal("decodeConfig accepted an invalid raw value")
	}
	if _, err := NewStore(
		context.Background(),
		port.ProviderConfig{"root": json.RawMessage("{")},
	); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("NewStore(invalid raw config) error = %v, want ErrPlugin", err)
	}
}

func TestCoverageFileStoreProfileBoundaries(t *testing.T) {
	root := t.TempDir()
	store := newTestStore(t, root)
	ctx := context.Background()

	atLimit := strings.Repeat("a", 64)
	if err := store.Save(ctx, atLimit, []byte("payload")); err != nil {
		t.Fatalf("Save(64-byte profile): %v", err)
	}
	loaded, present, err := store.Load(ctx, atLimit)
	if err != nil || !present || string(loaded) != "payload" {
		t.Fatalf("Load(64-byte profile) = %q, %v, %v", loaded, present, err)
	}
	if err := store.Delete(ctx, atLimit); err != nil {
		t.Fatalf("Delete(64-byte profile): %v", err)
	}

	tooLong := strings.Repeat("a", 65)
	if _, _, err := store.Load(ctx, tooLong); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("Load(65-byte profile) error = %v, want ErrPlugin", err)
	}
	if err := store.Save(ctx, tooLong, []byte("x")); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("Save(65-byte profile) error = %v, want ErrPlugin", err)
	}
	if err := store.Delete(ctx, tooLong); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("Delete(65-byte profile) error = %v, want ErrPlugin", err)
	}

	for _, profile := range []string{"a.b_c-1", "A1", "-", "_", "0"} {
		if err := store.Save(ctx, profile, []byte(profile)); err != nil {
			t.Fatalf("Save(%q): %v", profile, err)
		}
		if got, present, err := store.Load(ctx, profile); err != nil || !present || string(got) != profile {
			t.Fatalf("Load(%q) = %q, %v, %v", profile, got, present, err)
		}
		if err := store.Delete(ctx, profile); err != nil {
			t.Fatalf("Delete(%q): %v", profile, err)
		}
	}

	for _, profile := range []string{".", ".."} {
		if err := store.Delete(ctx, profile); !errors.Is(err, domain.ErrPlugin) {
			t.Fatalf("Delete(%q) error = %v, want ErrPlugin", profile, err)
		}
	}
}

func TestCoverageFileStoreReplacementKeepsPermissions(t *testing.T) {
	root := t.TempDir()
	store := newTestStore(t, root)
	ctx := context.Background()
	for _, payload := range []string{"first", "second", "third"} {
		if err := store.Save(ctx, "default", []byte(payload)); err != nil {
			t.Fatalf("Save(%q): %v", payload, err)
		}
	}
	info, err := os.Stat(filepath.Join(root, "default.json"))
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("envelope mode = %o, want 600", mode)
	}
	loaded, present, err := store.Load(ctx, "default")
	if err != nil || !present || string(loaded) != "third" {
		t.Fatalf("Load = %q, %v, %v", loaded, present, err)
	}
}
