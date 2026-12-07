// Package resources generates live dependencies for exactly one command run.
package resources

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/haomingbai/lgc/cmd/internal/arguments"
	"github.com/haomingbai/lgc/cmd/internal/configuration"
	"github.com/haomingbai/lgc/lib/config"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/judge"
	"github.com/haomingbai/lgc/lib/port"
	"github.com/haomingbai/lgc/lib/session"
	"github.com/haomingbai/lgc/lib/submission"
)

// Stable command identifiers shared between resource generation and execution.
const (
	CommandLogin      = "login"
	CommandLogout     = "logout"
	CommandSubmit     = "submit"
	CommandProblem    = "problem"
	CommandConfigInit = "config init"
	CommandConfigShow = "config show"
	CommandConfigPath = "config path"
	CommandHelp       = "help"
	CommandVersion    = "version"
)

// LoginPlan carries pre-resolved dependencies for "lgc login".
type LoginPlan struct {
	Account        string
	PasswordEnv    string
	PasswordEnvSet bool
	PasswordStdin  bool
	Session        *session.LuoguSession
	SessionStore   port.SessionStore
}

// LogoutPlan carries pre-resolved dependencies for "lgc logout".
type LogoutPlan struct {
	SessionStore port.SessionStore
}

// SubmitPlan carries pre-resolved dependencies for "lgc submit".
type SubmitPlan struct {
	ProblemID          string
	Language           string
	SourcePath         string
	SourceText         string
	RequestO2          bool
	Wait               bool
	CaptchaRetries     int
	PollInterval       time.Duration
	JudgeTimeout       time.Duration
	Session            *session.LuoguSession
	SessionStore       port.SessionStore
	Catalog            *config.Catalog
	CatalogLoader      config.Loader
	CaptchaSolver      port.CaptchaSolver
	RecordUpdateSource port.RecordUpdateSource

	// Optional pre-wired collaborators for tests; when nil, executor builds
	// them after refreshing the runtime catalog.
	SubmissionBuilder  *submission.SubmissionBuilder
	SubmissionExecutor *submission.SubmissionExecutor
	JudgeObserver      *judge.JudgeObserver
}

// ProblemPlan carries pre-resolved dependencies for "lgc problem".
type ProblemPlan struct {
	ProblemID string
	Loader    port.ProblemLoader
}

// ConfigInitPlan carries pre-resolved inputs for "lgc config init".
type ConfigInitPlan struct {
	Path    string
	Force   bool
	Content []byte
}

// ConfigShowPlan carries pre-rendered effective config for "lgc config show".
type ConfigShowPlan struct {
	Content []byte
}

// ConfigPathPlan carries the resolved config path for "lgc config path".
type ConfigPathPlan struct {
	Path string
}

// HelpPlan carries the resolved topic and rendered help text for "lgc help".
type HelpPlan struct {
	Topic string
	Text  string
}

// ExecutionResources contains all dependencies owned by one command run.
type ExecutionResources struct {
	Command    string
	OutputJSON bool
	Profile    string

	Login      *LoginPlan
	Logout     *LogoutPlan
	Submit     *SubmitPlan
	Problem    *ProblemPlan
	ConfigInit *ConfigInitPlan
	ConfigShow *ConfigShowPlan
	ConfigPath *ConfigPathPlan
	Help       *HelpPlan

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
	if r.Submit != nil {
		r.Submit.SourceText = ""
		r.Submit.SourcePath = ""
	}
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
		Command: string(invocation.Command),
		OutputJSON: invocation.OutputMode == arguments.OutputJSON ||
			(invocation.Command == arguments.CommandProblem && invocation.RawProblem),
		Profile: configurationValue.Profile,
	}

	err := g.populateBundle(ctx, invocation, configurationValue, bundle)
	if err != nil {
		_ = bundle.Close()
		return nil, err
	}
	return bundle, nil
}

func (g *Generator) populateBundle(
	ctx context.Context,
	invocation arguments.Invocation,
	cfg configuration.Configuration,
	bundle *ExecutionResources,
) error {
	switch invocation.Command {
	case arguments.CommandLogin:
		return g.generateLogin(ctx, invocation, cfg, bundle)
	case arguments.CommandLogout:
		return g.generateLogout(ctx, cfg, bundle)
	case arguments.CommandSubmit:
		return g.generateSubmit(ctx, invocation, cfg, bundle)
	case arguments.CommandProblem:
		return g.generateProblem(ctx, invocation, cfg, bundle)
	case arguments.CommandConfigInit:
		return g.generateConfigInit(invocation, cfg, bundle)
	case arguments.CommandConfigShow:
		return generateConfigShow(cfg, bundle)
	case arguments.CommandConfigPath:
		return generateConfigPath(cfg, bundle)
	case arguments.CommandHelp:
		bundle.Help = &HelpPlan{
			Topic: string(invocation.HelpTopic),
			Text:  arguments.HelpText(invocation.HelpTopic),
		}
		return nil
	case arguments.CommandVersion:
		return nil
	default:
		return domain.Wrap(
			domain.ErrUsage,
			"generate resources",
			fmt.Errorf("unsupported command %q", invocation.Command),
		)
	}
}

func pluginError(operation string, err error) error {
	return domain.Wrap(domain.ErrPlugin, operation, err)
}
