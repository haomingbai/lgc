package resources

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/haomingbai/lgc/cmd/internal/arguments"
	"github.com/haomingbai/lgc/cmd/internal/configuration"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

type cmdCovCloser struct {
	err    error
	closed int
}

func (c *cmdCovCloser) Close() error {
	c.closed++
	return c.err
}

type cmdCovStore struct {
	envelope  []byte
	found     bool
	loadErr   error
	saveErr   error
	deleteErr error
	loads     int
	deletes   []string
	closes    int
	closeErr  error
}

func (s *cmdCovStore) Load(_ context.Context, _ string) ([]byte, bool, error) {
	s.loads++
	return s.envelope, s.found, s.loadErr
}

func (s *cmdCovStore) Save(_ context.Context, _ string, envelope []byte) error {
	s.envelope = append([]byte(nil), envelope...)
	s.found = true
	return s.saveErr
}

func (s *cmdCovStore) Delete(_ context.Context, profile string) error {
	s.deletes = append(s.deletes, profile)
	return s.deleteErr
}

func (s *cmdCovStore) Close() error {
	s.closes++
	return s.closeErr
}

type cmdCovSolver struct {
	solveErr error
	closes   int
}

func (s *cmdCovSolver) Solve(_ context.Context, _ domain.CaptchaChallenge) (string, error) {
	return "answer", s.solveErr
}

func (s *cmdCovSolver) Close() error {
	s.closes++
	return nil
}

type cmdCovLoader struct {
	loadErr error
}

func (l cmdCovLoader) Load(_ context.Context, problemID string) (domain.Problem, error) {
	if l.loadErr != nil {
		return domain.Problem{}, l.loadErr
	}
	return domain.Problem{ID: problemID}, nil
}

type cmdCovRequester struct{}

func (cmdCovRequester) Do(
	_ context.Context,
	_ port.AuthorizedRequest,
) (port.AuthorizedResponse, error) {
	return port.AuthorizedResponse{StatusCode: 200}, nil
}

type cmdCovUpdateSource struct {
	followErr error
	closes    int
	closeErr  error
}

func (s *cmdCovUpdateSource) Follow(
	_ context.Context,
	_ string,
) (<-chan domain.RecordUpdate, error) {
	if s.followErr != nil {
		return nil, s.followErr
	}
	channel := make(chan domain.RecordUpdate)
	close(channel)
	return channel, nil
}

func (s *cmdCovUpdateSource) Close() error {
	s.closes++
	return s.closeErr
}

type cmdCovFailingProvider struct {
	err error
}

func (p cmdCovFailingProvider) Descriptor() port.Descriptor {
	return cmdCovDescriptor("test.fail", port.ProviderCaptcha)
}

func (p cmdCovFailingProvider) Register(context.Context, port.Registrar) error {
	return p.err
}

func cmdCovDescriptor(id string, kind port.ProviderKind) port.Descriptor {
	return port.Descriptor{
		ID:         id,
		Version:    "test",
		APIVersion: 1,
		Kind:       kind,
	}
}

func cmdCovCaptchaFactory(context.Context, port.ProviderConfig) (port.CaptchaSolver, error) {
	return &cmdCovSolver{}, nil
}

func cmdCovStoreFactory(context.Context, port.ProviderConfig) (port.SessionStore, error) {
	return &cmdCovStore{}, nil
}

func cmdCovLoaderFactory(
	context.Context,
	port.AuthorizedRequester,
	port.ProviderConfig,
) (port.ProblemLoader, error) {
	return cmdCovLoader{}, nil
}

func cmdCovUpdateFactory(
	context.Context,
	port.AuthorizedRequester,
	port.ProviderConfig,
) (port.RecordUpdateSource, error) {
	return &cmdCovUpdateSource{}, nil
}

func TestCoverageRegistryProviderCatalogMethods(t *testing.T) {
	registry := NewRegistry()
	if err := registry.RegisterProvider(context.Background(), nil); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("nil provider error = %v, want ErrPlugin", err)
	}
	if err := registry.RegisterProvider(
		context.Background(),
		cmdCovFailingProvider{err: errors.New("register failed")},
	); err == nil {
		t.Fatal("failing provider succeeded")
	}

	if err := registry.RegisterRecordUpdateSource(
		cmdCovDescriptor("test.update", port.ProviderRecordUpdate),
		cmdCovUpdateFactory,
	); err != nil {
		t.Fatalf("register update: %v", err)
	}
	if !registry.HasProvider(port.ProviderRecordUpdate, "test.update") {
		t.Fatal("HasProvider missed record update")
	}
	if !registry.KnownProvider("test.update") {
		t.Fatal("KnownProvider missed record update")
	}
	if registry.HasProvider(port.ProviderKind("bogus"), "test.update") {
		t.Fatal("HasProvider accepted unknown kind")
	}
	if registry.KnownProvider("unknown") {
		t.Fatal("KnownProvider accepted unknown provider")
	}
	if err := registry.ValidateConfig("test.update", nil); err != nil {
		t.Fatalf("ValidateConfig without validator returned error: %v", err)
	}
}

func TestCoverageRegistrySessionStoreRegistration(t *testing.T) {
	registry := NewRegistry()
	descriptor := cmdCovDescriptor("test.store", port.ProviderSessionStore)

	if err := registry.RegisterSessionStore(
		cmdCovDescriptor("   ", port.ProviderSessionStore),
		cmdCovStoreFactory,
	); err == nil || !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("blank ID error = %v, want ErrPlugin", err)
	}

	wrongKind := descriptor
	wrongKind.Kind = port.ProviderCaptcha
	if err := registry.RegisterSessionStore(wrongKind, cmdCovStoreFactory); err == nil {
		t.Fatal("kind mismatch was accepted")
	}

	wrongVersion := descriptor
	wrongVersion.APIVersion = 99
	if err := registry.RegisterSessionStore(wrongVersion, cmdCovStoreFactory); err == nil {
		t.Fatal("incompatible API version was accepted")
	}

	if err := registry.RegisterSessionStore(descriptor, nil); err == nil {
		t.Fatal("nil factory was accepted")
	}

	if err := registry.RegisterSessionStore(descriptor, cmdCovStoreFactory); err != nil {
		t.Fatalf("valid registration failed: %v", err)
	}
	if _, ok := registry.sessionStoreFactory("test.store"); !ok {
		t.Fatal("registered store was not found")
	}
	if _, ok := registry.sessionStoreFactory("missing.store"); ok {
		t.Fatal("unknown store was found")
	}
	if err := registry.RegisterSessionStore(descriptor, cmdCovStoreFactory); err == nil ||
		!errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("duplicate error = %v, want ErrPlugin", err)
	}
}

func TestCoverageRegistryRecordUpdateRegistration(t *testing.T) {
	registry := NewRegistry()
	descriptor := cmdCovDescriptor("test.update", port.ProviderRecordUpdate)

	if err := registry.RegisterRecordUpdateSource(
		cmdCovDescriptor("", port.ProviderRecordUpdate),
		cmdCovUpdateFactory,
	); err == nil {
		t.Fatal("empty ID was accepted")
	}

	wrongKind := descriptor
	wrongKind.Kind = port.ProviderProblemLoader
	if err := registry.RegisterRecordUpdateSource(wrongKind, cmdCovUpdateFactory); err == nil {
		t.Fatal("kind mismatch was accepted")
	}

	if err := registry.RegisterRecordUpdateSource(descriptor, nil); err == nil {
		t.Fatal("nil factory was accepted")
	}

	if err := registry.RegisterRecordUpdateSource(descriptor, cmdCovUpdateFactory); err != nil {
		t.Fatalf("valid registration failed: %v", err)
	}
	if _, ok := registry.recordUpdateFactory("test.update"); !ok {
		t.Fatal("registered update source was not found")
	}
	if _, ok := registry.recordUpdateFactory("missing.update"); ok {
		t.Fatal("unknown update source was found")
	}
	if err := registry.RegisterRecordUpdateSource(descriptor, cmdCovUpdateFactory); err == nil {
		t.Fatal("duplicate registration succeeded")
	}
}

func TestCoverageRegistryProblemLoaderRegistration(t *testing.T) {
	registry := NewRegistry()
	descriptor := cmdCovDescriptor("test.loader", port.ProviderProblemLoader)

	if err := registry.RegisterProblemLoader(
		cmdCovDescriptor("", port.ProviderProblemLoader),
		cmdCovLoaderFactory,
	); err == nil {
		t.Fatal("empty ID was accepted")
	}

	wrongKind := descriptor
	wrongKind.Kind = port.ProviderCaptcha
	if err := registry.RegisterProblemLoader(wrongKind, cmdCovLoaderFactory); err == nil {
		t.Fatal("kind mismatch was accepted")
	}

	if err := registry.RegisterProblemLoader(descriptor, nil); err == nil {
		t.Fatal("nil factory was accepted")
	}

	if err := registry.RegisterProblemLoader(descriptor, cmdCovLoaderFactory); err != nil {
		t.Fatalf("valid registration failed: %v", err)
	}
	if _, ok := registry.problemLoaderFactory("test.loader"); !ok {
		t.Fatal("registered loader was not found")
	}
	if _, ok := registry.problemLoaderFactory("missing.loader"); ok {
		t.Fatal("unknown loader was found")
	}
	if err := registry.RegisterProblemLoader(descriptor, cmdCovLoaderFactory); err == nil {
		t.Fatal("duplicate registration succeeded")
	}
}

func TestCoverageRegistryCaptchaLookupMiss(t *testing.T) {
	registry := NewRegistry()
	if _, ok := registry.captchaFactory("missing.captcha"); ok {
		t.Fatal("unknown CAPTCHA provider was found")
	}
}

func TestCoverageGeneratorDefaults(t *testing.T) {
	generator := NewGenerator(nil)
	if generator.registry == nil {
		t.Fatal("NewGenerator(nil) did not create a registry")
	}

	bundle, err := generator.Generate(
		context.Background(),
		arguments.Invocation{Command: arguments.CommandVersion},
		configuration.Configuration{},
	)
	if err != nil {
		t.Fatalf("static generation with the default registry failed: %v", err)
	}
	if err := bundle.Close(); err != nil {
		t.Fatalf("close failed: %v", err)
	}

	original := strings.NewReader("kept stdin")
	generator.WithStdin(original)
	generator.WithStdin(nil)
	source, err := generator.readSource(arguments.Invocation{SourceStdin: true})
	if err != nil || source != "kept stdin" {
		t.Fatalf("stdin after nil replacement = %q, %v", source, err)
	}
}

func TestCoverageExecutionResourcesClose(t *testing.T) {
	var nilBundle *ExecutionResources
	if err := nilBundle.Close(); err != nil {
		t.Fatalf("nil bundle close = %v", err)
	}

	bundle := &ExecutionResources{
		Submit: &SubmitPlan{SourceText: "secret source"},
	}
	bundle.track(struct{}{})
	bundle.track(nil)

	first := &cmdCovCloser{err: errors.New("first failure")}
	second := &cmdCovCloser{}
	bundle.track(first)
	bundle.track(second)

	err := bundle.Close()
	if err == nil || !strings.Contains(err.Error(), "first failure") {
		t.Fatalf("close error = %v, want the failing closer", err)
	}
	if first.closed != 1 || second.closed != 1 {
		t.Fatalf("close counts = %d, %d, want 1, 1", first.closed, second.closed)
	}
	if bundle.Submit.SourceText != "" {
		t.Fatalf("source text was not cleared: %q", bundle.Submit.SourceText)
	}
	if err := bundle.Close(); err != nil {
		t.Fatalf("second close = %v", err)
	}
	if first.closed != 1 {
		t.Fatalf("closer closed again: %d", first.closed)
	}
}

func TestCoverageGenerateUnsupportedCommand(t *testing.T) {
	_, err := NewGenerator(nil).Generate(
		context.Background(),
		arguments.Invocation{Command: arguments.Command("unsupported")},
		configuration.Configuration{},
	)
	if err == nil || !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("error = %v, want ErrUsage", err)
	}
	if !strings.Contains(err.Error(), "unsupported command") {
		t.Fatalf("error does not describe the command: %v", err)
	}
}

func TestCoverageGenerateLoginCleansPartialResources(t *testing.T) {
	registry := NewRegistry()
	solver := &cmdCovSolver{}
	store := &cmdCovStore{}
	if err := registry.RegisterCaptcha(
		cmdCovDescriptor("test.captcha", port.ProviderCaptcha),
		func(context.Context, port.ProviderConfig) (port.CaptchaSolver, error) {
			return solver, nil
		},
	); err != nil {
		t.Fatalf("register CAPTCHA: %v", err)
	}
	if err := registry.RegisterSessionStore(
		cmdCovDescriptor("test.store", port.ProviderSessionStore),
		func(context.Context, port.ProviderConfig) (port.SessionStore, error) {
			return store, nil
		},
	); err != nil {
		t.Fatalf("register store: %v", err)
	}

	bundle, err := NewGenerator(registry).Generate(
		context.Background(),
		arguments.Invocation{Command: arguments.CommandLogin},
		configuration.Configuration{
			BaseURL:        "ftp://invalid.example",
			RequestTimeout: time.Second,
			SessionDir:     t.TempDir(),
			Plugins: configuration.PluginSelection{
				Captcha:      "test.captcha",
				SessionStore: "test.store",
			},
		},
	)
	if err == nil || !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("error = %v, want ErrUsage", err)
	}
	if bundle != nil {
		t.Fatalf("failed generation returned a bundle: %+v", bundle)
	}
	if solver.closes != 1 || store.closes != 1 {
		t.Fatalf("cleanup counts = solver %d, store %d, want 1, 1", solver.closes, store.closes)
	}
}

func TestCoverageGenerateLogout(t *testing.T) {
	_, err := NewGenerator(nil).Generate(
		context.Background(),
		arguments.Invocation{Command: arguments.CommandLogout},
		configuration.Configuration{},
	)
	if err == nil || !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("missing store error = %v, want ErrPlugin", err)
	}
	if !strings.Contains(err.Error(), "no session store is selected") {
		t.Fatalf("error does not describe the missing selection: %v", err)
	}

	registry := NewRegistry()
	store := &cmdCovStore{}
	if err := registry.RegisterSessionStore(
		cmdCovDescriptor("test.store", port.ProviderSessionStore),
		func(context.Context, port.ProviderConfig) (port.SessionStore, error) {
			return store, nil
		},
	); err != nil {
		t.Fatalf("register store: %v", err)
	}

	bundle, err := NewGenerator(registry).Generate(
		context.Background(),
		arguments.Invocation{Command: arguments.CommandLogout},
		configuration.Configuration{
			Profile:    "work",
			SessionDir: t.TempDir(),
			Plugins: configuration.PluginSelection{
				SessionStore: "test.store",
			},
		},
	)
	if err != nil {
		t.Fatalf("logout generation failed: %v", err)
	}
	if bundle.Logout == nil || bundle.Logout.SessionStore != store {
		t.Fatalf("logout plan = %+v, want registered fake store", bundle.Logout)
	}
	if err := bundle.Close(); err != nil {
		t.Fatalf("close failed: %v", err)
	}
	if store.closes != 1 {
		t.Fatalf("store close count = %d, want 1", store.closes)
	}
}
