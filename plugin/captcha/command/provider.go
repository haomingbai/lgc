// Package command provides the external-command CAPTCHA solver.
package command

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"time"

	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
	"github.com/haomingbai/lgc/plugin/internal/pluginutil"
)

const (
	// ProviderID is the stable configuration identifier for this provider.
	ProviderID = "lgc.captcha.command"
	// APIVersion is the extension API version implemented by this provider.
	APIVersion = 1

	imagePlaceholder       = "{image}"
	defaultCaptureBytes    = 4096
	defaultTimeout         = 20 * time.Second
	maxCaptureBytes        = 16 << 20
	maxChallengeImageBytes = 8 << 20
	waitDelay              = 2 * time.Second
)

// Provider registers the external-command CAPTCHA solver.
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
		Kind:       port.ProviderCaptcha,
	}
}

// Register registers the provider's typed factory.
func (p *Provider) Register(ctx context.Context, registrar port.Registrar) error {
	const operation = "register " + ProviderID
	if registrar == nil {
		return domain.Wrap(domain.ErrPlugin, operation, errors.New("registrar is nil"))
	}
	if err := pluginutil.ContextError(ctx); err != nil {
		return domain.Wrap(domain.ErrPlugin, operation, err)
	}
	return registrar.RegisterCaptcha(p.Descriptor(), NewSolver)
}

// ValidateConfig checks the structure and values of providerConfig without
// requiring the configured executable or working directory to exist yet.
func (*Provider) ValidateConfig(providerConfig port.ProviderConfig) error {
	_, err := decodeConfig(providerConfig)
	return err
}

// DefaultConfig returns nil because the external-command solver requires an
// explicit user-provided executable and argument template.
func (*Provider) DefaultConfig() port.ProviderConfig {
	return nil
}

// NewSolver opens one configured external-command solver.
func NewSolver(
	ctx context.Context,
	providerConfig port.ProviderConfig,
) (port.CaptchaSolver, error) {
	const operation = "captcha command open"
	if err := pluginutil.ContextError(ctx); err != nil {
		return nil, domain.Wrap(domain.ErrPlugin, operation, err)
	}
	config, err := decodeConfig(providerConfig)
	if err != nil {
		return nil, domain.Wrap(domain.ErrPlugin, operation, err)
	}
	if err := validateWorkingDir(config.WorkingDir); err != nil {
		return nil, domain.Wrap(domain.ErrPlugin, operation, err)
	}
	resolved, err := exec.LookPath(config.Executable)
	if err != nil {
		return nil, domain.Wrap(
			domain.ErrPlugin,
			operation,
			fmt.Errorf("resolve executable: %w", err),
		)
	}
	config.Executable = resolved
	return &Solver{config: config}, nil
}

// Solver implements the command-based CAPTCHA capability.
type Solver struct {
	config Config
}

var (
	_ port.Provider              = (*Provider)(nil)
	_ port.ConfigValidator       = (*Provider)(nil)
	_ port.DefaultConfigProvider = (*Provider)(nil)
	_ port.CaptchaSolver         = (*Solver)(nil)
)
