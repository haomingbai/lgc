// Package file provides atomic, permission-restricted local session storage.
package file

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/platform"
	"github.com/haomingbai/lgc/lib/port"
)

const (
	// ProviderID is the stable configuration identifier for this provider.
	ProviderID = "lgc.sessionstore.file"
	// APIVersion is the extension API version implemented by this provider.
	APIVersion = 1

	profileSuffix = ".json"
	dirPerm       = 0o700
	filePerm      = 0o600
)

// Config contains the local session-store settings.
type Config struct {
	Root string `json:"root"`
}

// Provider registers the local file session store.
type Provider struct{}

// NewProvider creates the bundled provider entry point.
func NewProvider() *Provider {
	return &Provider{}
}

// Descriptor returns the provider compatibility identity.
func (*Provider) Descriptor() port.Descriptor {
	return port.Descriptor{
		ID:         ProviderID,
		Version:    "0.0.0",
		APIVersion: APIVersion,
		Kind:       port.ProviderSessionStore,
	}
}

// Register registers the provider's typed factory.
func (p *Provider) Register(ctx context.Context, registrar port.Registrar) error {
	const operation = "register " + ProviderID
	if registrar == nil {
		return domain.Wrap(domain.ErrPlugin, operation, errors.New("registrar is nil"))
	}
	if err := contextError(ctx); err != nil {
		return domain.Wrap(domain.ErrPlugin, operation, err)
	}
	return registrar.RegisterSessionStore(p.Descriptor(), NewStore)
}

// NewStore opens one configured session store.
func NewStore(
	ctx context.Context,
	providerConfig port.ProviderConfig,
) (port.SessionStore, error) {
	return openStore(ctx, providerConfig, "")
}

// NewStoreWithRoot opens one configured session store and uses fallbackRoot
// when neither the provider configuration nor the caller supplies a root.
// The factory used by the command host is NewStore; this entry point exists so
// a host can inject a command-level session directory without mutating the
// provider configuration document.
func NewStoreWithRoot(
	ctx context.Context,
	providerConfig port.ProviderConfig,
	fallbackRoot string,
) (port.SessionStore, error) {
	return openStore(ctx, providerConfig, fallbackRoot)
}

func openStore(
	ctx context.Context,
	providerConfig port.ProviderConfig,
	fallbackRoot string,
) (port.SessionStore, error) {
	const operation = "session store open"
	if err := contextError(ctx); err != nil {
		return nil, domain.Wrap(domain.ErrPlugin, operation, err)
	}
	config, err := decodeConfig(providerConfig)
	if err != nil {
		return nil, domain.Wrap(domain.ErrPlugin, operation, err)
	}
	root := config.Root
	if root == "" {
		root = fallbackRoot
	}
	if root == "" {
		root, err = defaultRoot()
		if err != nil {
			return nil, domain.Wrap(domain.ErrPlugin, operation, err)
		}
	}
	if strings.ContainsRune(root, 0) {
		return nil, domain.Wrap(
			domain.ErrPlugin,
			operation,
			errors.New("session root contains an invalid character"),
		)
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil, domain.Wrap(domain.ErrPlugin, operation, err)
	}
	return &Store{config: config, root: absolute}, nil
}

// Store implements atomic, permission-restricted local storage.
type Store struct {
	config Config
	root   string
}

// Load returns an opaque envelope and distinguishes absence from read failure.
func (s *Store) Load(
	ctx context.Context,
	profile string,
) ([]byte, bool, error) {
	const operation = "session store load"
	if err := validateProfile(profile); err != nil {
		return nil, false, domain.Wrap(domain.ErrPlugin, operation, err)
	}
	if err := contextError(ctx); err != nil {
		return nil, false, domain.Wrap(domain.ErrPlugin, operation, err)
	}
	envelope, err := os.ReadFile(s.path(profile))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, domain.Wrap(domain.ErrPlugin, operation, err)
	}
	if err := contextError(ctx); err != nil {
		return nil, false, domain.Wrap(domain.ErrPlugin, operation, err)
	}
	return envelope, true, nil
}

// Save atomically replaces one profile envelope.
func (s *Store) Save(ctx context.Context, profile string, envelope []byte) error {
	const operation = "session store save"
	if err := validateProfile(profile); err != nil {
		return domain.Wrap(domain.ErrPlugin, operation, err)
	}
	if err := contextError(ctx); err != nil {
		return domain.Wrap(domain.ErrPlugin, operation, err)
	}
	if err := s.ensureRoot(); err != nil {
		return domain.Wrap(domain.ErrPlugin, operation, err)
	}

	temporary, err := os.CreateTemp(s.root, "."+profile+".tmp-*")
	if err != nil {
		return domain.Wrap(domain.ErrPlugin, operation, err)
	}
	temporaryPath := temporary.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(temporaryPath)
		}
	}()

	if err := temporary.Chmod(filePerm); err != nil {
		_ = temporary.Close()
		return domain.Wrap(domain.ErrPlugin, operation, err)
	}
	if _, err := temporary.Write(envelope); err != nil {
		_ = temporary.Close()
		return domain.Wrap(domain.ErrPlugin, operation, err)
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return domain.Wrap(domain.ErrPlugin, operation, err)
	}
	if err := temporary.Close(); err != nil {
		return domain.Wrap(domain.ErrPlugin, operation, err)
	}
	if err := contextError(ctx); err != nil {
		return domain.Wrap(domain.ErrPlugin, operation, err)
	}
	if err := os.Rename(temporaryPath, s.path(profile)); err != nil {
		return domain.Wrap(domain.ErrPlugin, operation, err)
	}
	committed = true
	syncDirectory(s.root)
	return nil
}

// Delete removes one profile envelope idempotently.
func (s *Store) Delete(ctx context.Context, profile string) error {
	const operation = "session store delete"
	if err := validateProfile(profile); err != nil {
		return domain.Wrap(domain.ErrPlugin, operation, err)
	}
	if err := contextError(ctx); err != nil {
		return domain.Wrap(domain.ErrPlugin, operation, err)
	}
	if err := os.Remove(s.path(profile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return domain.Wrap(domain.ErrPlugin, operation, err)
	}
	return nil
}

func (s *Store) path(profile string) string {
	return filepath.Join(s.root, profile+profileSuffix)
}

func (s *Store) ensureRoot() error {
	if err := os.MkdirAll(s.root, dirPerm); err != nil {
		return err
	}
	info, err := os.Stat(s.root)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("session root is not a directory")
	}
	return os.Chmod(s.root, dirPerm)
}

func syncDirectory(path string) {
	directory, err := os.Open(path)
	if err != nil {
		return
	}
	_ = directory.Sync()
	_ = directory.Close()
}

var profilePattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

func validateProfile(profile string) error {
	if !profilePattern.MatchString(profile) {
		return errors.New("profile name must match [A-Za-z0-9._-]{1,64}")
	}
	if profile == "." || profile == ".." {
		return errors.New("profile name must not be a directory reference")
	}
	return nil
}

func defaultRoot() (string, error) {
	return platform.SessionDir("lgc")
}

func decodeConfig(providerConfig port.ProviderConfig) (Config, error) {
	var config Config
	if len(providerConfig) == 0 {
		return config, nil
	}
	raw, err := json.Marshal(providerConfig)
	if err != nil {
		return Config{}, fmt.Errorf("encode provider configuration: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil {
		return Config{}, fmt.Errorf("decode provider configuration: %w", err)
	}
	return config, nil
}

func contextError(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	return ctx.Err()
}

var (
	_ port.Provider     = (*Provider)(nil)
	_ port.SessionStore = (*Store)(nil)
)
