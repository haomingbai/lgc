// Package resources generates live dependencies for exactly one command run.
package resources

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/haomingbai/lgc/cmd/internal/arguments"
	"github.com/haomingbai/lgc/cmd/internal/configuration"
	"github.com/haomingbai/lgc/lib/config"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/judge"
	"github.com/haomingbai/lgc/lib/port"
	"github.com/haomingbai/lgc/lib/session"
	"github.com/haomingbai/lgc/lib/submission"
)

// extensionAPIVersion is the only provider extension API version understood by
// this build.
const extensionAPIVersion = 1

type registeredCaptcha struct {
	descriptor port.Descriptor
	factory    port.CaptchaFactory
}

type registeredSessionStore struct {
	descriptor port.Descriptor
	factory    port.SessionStoreFactory
}

type registeredRecordUpdate struct {
	descriptor port.Descriptor
	factory    port.RecordUpdateSourceFactory
}

type registeredProblemLoader struct {
	descriptor port.Descriptor
	factory    port.ProblemLoaderFactory
}

// Registry is the immutable-after-startup, typed provider registry.
type Registry struct {
	mu             sync.RWMutex
	captcha        map[string]registeredCaptcha
	sessionStores  map[string]registeredSessionStore
	recordUpdates  map[string]registeredRecordUpdate
	problemLoaders map[string]registeredProblemLoader
}

// NewRegistry creates an empty typed provider registry.
func NewRegistry() *Registry {
	return &Registry{
		captcha:        make(map[string]registeredCaptcha),
		sessionStores:  make(map[string]registeredSessionStore),
		recordUpdates:  make(map[string]registeredRecordUpdate),
		problemLoaders: make(map[string]registeredProblemLoader),
	}
}

// RegisterCaptcha registers one CAPTCHA factory.
func (r *Registry) RegisterCaptcha(
	descriptor port.Descriptor,
	factory port.CaptchaFactory,
) error {
	if err := checkDescriptor(descriptor, port.ProviderCaptcha); err != nil {
		return err
	}
	if factory == nil {
		return pluginError("register CAPTCHA provider", fmt.Errorf(
			"provider %q has a nil factory",
			descriptor.ID,
		))
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.captcha[descriptor.ID]; exists {
		return pluginError("register CAPTCHA provider", fmt.Errorf(
			"provider %q is already registered",
			descriptor.ID,
		))
	}
	r.captcha[descriptor.ID] = registeredCaptcha{
		descriptor: descriptor,
		factory:    factory,
	}
	return nil
}

// RegisterSessionStore registers one session-store factory.
func (r *Registry) RegisterSessionStore(
	descriptor port.Descriptor,
	factory port.SessionStoreFactory,
) error {
	if err := checkDescriptor(descriptor, port.ProviderSessionStore); err != nil {
		return err
	}
	if factory == nil {
		return pluginError("register session store", fmt.Errorf(
			"provider %q has a nil factory",
			descriptor.ID,
		))
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.sessionStores[descriptor.ID]; exists {
		return pluginError("register session store", fmt.Errorf(
			"provider %q is already registered",
			descriptor.ID,
		))
	}
	r.sessionStores[descriptor.ID] = registeredSessionStore{
		descriptor: descriptor,
		factory:    factory,
	}
	return nil
}

// RegisterRecordUpdateSource registers one update-source factory.
func (r *Registry) RegisterRecordUpdateSource(
	descriptor port.Descriptor,
	factory port.RecordUpdateSourceFactory,
) error {
	if err := checkDescriptor(descriptor, port.ProviderRecordUpdate); err != nil {
		return err
	}
	if factory == nil {
		return pluginError("register record update source", fmt.Errorf(
			"provider %q has a nil factory",
			descriptor.ID,
		))
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.recordUpdates[descriptor.ID]; exists {
		return pluginError("register record update source", fmt.Errorf(
			"provider %q is already registered",
			descriptor.ID,
		))
	}
	r.recordUpdates[descriptor.ID] = registeredRecordUpdate{
		descriptor: descriptor,
		factory:    factory,
	}
	return nil
}

// RegisterProblemLoader registers one problem-loader factory.
func (r *Registry) RegisterProblemLoader(
	descriptor port.Descriptor,
	factory port.ProblemLoaderFactory,
) error {
	if err := checkDescriptor(descriptor, port.ProviderProblemLoader); err != nil {
		return err
	}
	if factory == nil {
		return pluginError("register problem loader", fmt.Errorf(
			"provider %q has a nil factory",
			descriptor.ID,
		))
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.problemLoaders[descriptor.ID]; exists {
		return pluginError("register problem loader", fmt.Errorf(
			"provider %q is already registered",
			descriptor.ID,
		))
	}
	r.problemLoaders[descriptor.ID] = registeredProblemLoader{
		descriptor: descriptor,
		factory:    factory,
	}
	return nil
}

func checkDescriptor(descriptor port.Descriptor, kind port.ProviderKind) error {
	if strings.TrimSpace(descriptor.ID) == "" {
		return pluginError("register provider", errors.New("provider ID is empty"))
	}
	if descriptor.Kind != kind {
		return pluginError("register provider", fmt.Errorf(
			"provider %q declares kind %q, not %q",
			descriptor.ID,
			descriptor.Kind,
			kind,
		))
	}
	if descriptor.APIVersion != extensionAPIVersion {
		return pluginError("register provider", fmt.Errorf(
			"provider %q has incompatible extension API version %d",
			descriptor.ID,
			descriptor.APIVersion,
		))
	}
	return nil
}

func (r *Registry) captchaFactory(providerID string) (port.CaptchaFactory, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	registered, ok := r.captcha[providerID]
	if !ok {
		return nil, false
	}
	return registered.factory, true
}

func (r *Registry) sessionStoreFactory(providerID string) (port.SessionStoreFactory, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	registered, ok := r.sessionStores[providerID]
	if !ok {
		return nil, false
	}
	return registered.factory, true
}

func (r *Registry) recordUpdateFactory(
	providerID string,
) (port.RecordUpdateSourceFactory, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	registered, ok := r.recordUpdates[providerID]
	if !ok {
		return nil, false
	}
	return registered.factory, true
}

func (r *Registry) problemLoaderFactory(
	providerID string,
) (port.ProblemLoaderFactory, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	registered, ok := r.problemLoaders[providerID]
	if !ok {
		return nil, false
	}
	return registered.factory, true
}

// ExecutionResources contains all dependencies owned by one command run.
type ExecutionResources struct {
	Invocation         arguments.Invocation
	Configuration      configuration.Configuration
	LuoguSession       *session.LuoguSession
	Catalog            *config.Catalog
	Captcha            port.CaptchaSolver
	SessionStore       port.SessionStore
	RecordUpdateSource port.RecordUpdateSource
	ProblemLoader      port.ProblemLoader
	SubmissionBuilder  *submission.SubmissionBuilder
	SubmissionExecutor *submission.SubmissionExecutor
	JudgeObserver      *judge.JudgeObserver

	// SourceText is the fully read source input for submit. It is populated by
	// the resource generator and never written to progress output.
	SourceText string

	mu      sync.Mutex
	closed  bool
	closers []io.Closer
}

// track records a successfully acquired resource for reverse-order cleanup.
// Resources that do not implement io.Closer are stateless for this purpose.
func (r *ExecutionResources) track(value any) {
	if closer, ok := value.(io.Closer); ok && closer != nil {
		r.closers = append(r.closers, closer)
	}
}

// Close releases all successfully acquired resources.
func (r *ExecutionResources) Close() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	closers := r.closers
	r.closers = nil
	r.SourceText = ""
	r.mu.Unlock()

	var closeErrors []error
	for index := len(closers) - 1; index >= 0; index-- {
		if err := closers[index].Close(); err != nil {
			closeErrors = append(closeErrors, err)
		}
	}
	return errors.Join(closeErrors...)
}

// Generator composes provider, session, catalog, and command input resources.
type Generator struct {
	registry *Registry
	stdin    io.Reader
}

// NewGenerator creates a resource generator with one typed registry.
func NewGenerator(registry *Registry) *Generator {
	if registry == nil {
		registry = NewRegistry()
	}
	return &Generator{registry: registry, stdin: os.Stdin}
}

// WithStdin replaces the standard input used for source or password input.
func (g *Generator) WithStdin(stdin io.Reader) *Generator {
	if stdin != nil {
		g.stdin = stdin
	}
	return g
}

// Generate creates a complete execution bundle or closes every partial
// resource before returning an error.
func (g *Generator) Generate(
	ctx context.Context,
	invocation arguments.Invocation,
	configurationValue configuration.Configuration,
) (*ExecutionResources, error) {
	bundle := &ExecutionResources{
		Invocation:    invocation,
		Configuration: configurationValue,
	}

	var err error
	switch invocation.Command {
	case arguments.CommandLogin:
		err = g.generateLogin(ctx, bundle)
	case arguments.CommandLogout:
		err = g.generateLogout(ctx, bundle)
	case arguments.CommandSubmit:
		err = g.generateSubmit(ctx, bundle)
	case arguments.CommandProblem:
		err = g.generateProblem(ctx, bundle)
	case arguments.CommandConfigInit,
		arguments.CommandConfigShow,
		arguments.CommandConfigPath,
		arguments.CommandHelp,
		arguments.CommandVersion:
		// These commands need no live resources.
		err = nil
	default:
		err = domain.Wrap(
			domain.ErrUsage,
			"generate resources",
			fmt.Errorf("unsupported command %q", invocation.Command),
		)
	}
	if err != nil {
		_ = bundle.Close()
		return nil, err
	}
	return bundle, nil
}

func pluginError(operation string, err error) error {
	return domain.Wrap(domain.ErrPlugin, operation, err)
}

var _ port.Registrar = (*Registry)(nil)
