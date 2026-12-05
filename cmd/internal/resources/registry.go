package resources

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/haomingbai/lgc/cmd/internal/configuration"
	"github.com/haomingbai/lgc/lib/port"
)

// extensionAPIVersion is the only provider extension API version understood by
// this build.
const extensionAPIVersion = 1

type registeredFactory[F any] struct {
	descriptor port.Descriptor
	factory    F
}

// Registry is the immutable-after-startup, typed provider registry.
type Registry struct {
	mu             sync.RWMutex
	captcha        map[string]registeredFactory[port.CaptchaFactory]
	sessionStores  map[string]registeredFactory[port.SessionStoreFactory]
	recordUpdates  map[string]registeredFactory[port.RecordUpdateSourceFactory]
	problemLoaders map[string]registeredFactory[port.ProblemLoaderFactory]
	validators     map[string]port.ConfigValidator
	defaults       map[string]port.DefaultConfigProvider
}

// NewRegistry creates an empty typed provider registry.
func NewRegistry() *Registry {
	return &Registry{
		captcha:        make(map[string]registeredFactory[port.CaptchaFactory]),
		sessionStores:  make(map[string]registeredFactory[port.SessionStoreFactory]),
		recordUpdates:  make(map[string]registeredFactory[port.RecordUpdateSourceFactory]),
		problemLoaders: make(map[string]registeredFactory[port.ProblemLoaderFactory]),
		validators:     make(map[string]port.ConfigValidator),
		defaults:       make(map[string]port.DefaultConfigProvider),
	}
}

// RegisterProvider registers a bundled provider and records its optional
// configuration validator and default-configuration metadata.
func (r *Registry) RegisterProvider(ctx context.Context, provider port.Provider) error {
	if provider == nil {
		return pluginError("register provider", errors.New("provider is nil"))
	}
	if err := provider.Register(ctx, r); err != nil {
		return err
	}
	id := provider.Descriptor().ID
	r.mu.Lock()
	if validator, ok := provider.(port.ConfigValidator); ok {
		r.validators[id] = validator
	}
	if defaults, ok := provider.(port.DefaultConfigProvider); ok {
		r.defaults[id] = defaults
	}
	r.mu.Unlock()
	return nil
}

// RegisterCaptcha registers one CAPTCHA factory.
func (r *Registry) RegisterCaptcha(
	descriptor port.Descriptor,
	factory port.CaptchaFactory,
) error {
	return registerFactory(
		&r.mu,
		r.captcha,
		descriptor,
		port.ProviderCaptcha,
		"register CAPTCHA provider",
		factory,
		factory == nil,
	)
}

// RegisterSessionStore registers one session-store factory.
func (r *Registry) RegisterSessionStore(
	descriptor port.Descriptor,
	factory port.SessionStoreFactory,
) error {
	return registerFactory(
		&r.mu,
		r.sessionStores,
		descriptor,
		port.ProviderSessionStore,
		"register session store",
		factory,
		factory == nil,
	)
}

// RegisterRecordUpdateSource registers one update-source factory.
func (r *Registry) RegisterRecordUpdateSource(
	descriptor port.Descriptor,
	factory port.RecordUpdateSourceFactory,
) error {
	return registerFactory(
		&r.mu,
		r.recordUpdates,
		descriptor,
		port.ProviderRecordUpdate,
		"register record update source",
		factory,
		factory == nil,
	)
}

// RegisterProblemLoader registers one problem-loader factory.
func (r *Registry) RegisterProblemLoader(
	descriptor port.Descriptor,
	factory port.ProblemLoaderFactory,
) error {
	return registerFactory(
		&r.mu,
		r.problemLoaders,
		descriptor,
		port.ProviderProblemLoader,
		"register problem loader",
		factory,
		factory == nil,
	)
}

func registerFactory[F any](
	mu *sync.RWMutex,
	entries map[string]registeredFactory[F],
	descriptor port.Descriptor,
	kind port.ProviderKind,
	operation string,
	factory F,
	isNil bool,
) error {
	if err := checkDescriptor(descriptor, kind); err != nil {
		return err
	}
	if isNil {
		return pluginError(operation, fmt.Errorf(
			"provider %q has a nil factory",
			descriptor.ID,
		))
	}
	mu.Lock()
	defer mu.Unlock()
	if _, exists := entries[descriptor.ID]; exists {
		return pluginError(operation, fmt.Errorf(
			"provider %q is already registered",
			descriptor.ID,
		))
	}
	entries[descriptor.ID] = registeredFactory[F]{
		descriptor: descriptor,
		factory:    factory,
	}
	return nil
}

func lookupFactory[F any](
	mu *sync.RWMutex,
	entries map[string]registeredFactory[F],
	providerID string,
) (F, bool) {
	mu.RLock()
	defer mu.RUnlock()
	registered, ok := entries[providerID]
	if !ok {
		var zero F
		return zero, false
	}
	return registered.factory, true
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

// HasProvider reports whether a provider with the given kind and ID is registered.
func (r *Registry) HasProvider(kind port.ProviderKind, id string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	switch kind {
	case port.ProviderCaptcha:
		_, ok := r.captcha[id]
		return ok
	case port.ProviderSessionStore:
		_, ok := r.sessionStores[id]
		return ok
	case port.ProviderRecordUpdate:
		_, ok := r.recordUpdates[id]
		return ok
	case port.ProviderProblemLoader:
		_, ok := r.problemLoaders[id]
		return ok
	default:
		return false
	}
}

// KnownProvider reports whether id is registered under any provider kind.
func (r *Registry) KnownProvider(id string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if _, ok := r.captcha[id]; ok {
		return true
	}
	if _, ok := r.sessionStores[id]; ok {
		return true
	}
	if _, ok := r.recordUpdates[id]; ok {
		return true
	}
	_, ok := r.problemLoaders[id]
	return ok
}

// ValidateConfig validates providerConfig using the registered provider's
// optional ConfigValidator.
func (r *Registry) ValidateConfig(id string, providerConfig port.ProviderConfig) error {
	r.mu.RLock()
	validator := r.validators[id]
	r.mu.RUnlock()
	if validator == nil {
		return nil
	}
	return validator.ValidateConfig(cloneProviderConfig(providerConfig))
}

// DefaultConfigs returns deep-cloned default configurations from registered
// providers that supply a non-empty default document.
func (r *Registry) DefaultConfigs() map[string]port.ProviderConfig {
	r.mu.RLock()
	providers := make(map[string]port.DefaultConfigProvider, len(r.defaults))
	for id, provider := range r.defaults {
		providers[id] = provider
	}
	r.mu.RUnlock()

	result := make(map[string]port.ProviderConfig)
	for id, provider := range providers {
		defaults := provider.DefaultConfig()
		if len(defaults) == 0 {
			continue
		}
		result[id] = cloneProviderConfig(defaults)
	}
	return result
}

func (r *Registry) captchaFactory(providerID string) (port.CaptchaFactory, bool) {
	return lookupFactory(&r.mu, r.captcha, providerID)
}

func (r *Registry) sessionStoreFactory(providerID string) (port.SessionStoreFactory, bool) {
	return lookupFactory(&r.mu, r.sessionStores, providerID)
}

func (r *Registry) recordUpdateFactory(
	providerID string,
) (port.RecordUpdateSourceFactory, bool) {
	return lookupFactory(&r.mu, r.recordUpdates, providerID)
}

func (r *Registry) problemLoaderFactory(
	providerID string,
) (port.ProblemLoaderFactory, bool) {
	return lookupFactory(&r.mu, r.problemLoaders, providerID)
}

var (
	_ port.Registrar                = (*Registry)(nil)
	_ configuration.ProviderCatalog = (*Registry)(nil)
)
