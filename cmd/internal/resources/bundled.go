package resources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"sync/atomic"

	"github.com/haomingbai/lgc/cmd/internal/arguments"
	"github.com/haomingbai/lgc/cmd/internal/configuration"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
	captchacommand "github.com/haomingbai/lgc/plugin/captcha/command"
	captchadeepseekocr "github.com/haomingbai/lgc/plugin/captcha/deepseekocr"
	captchamultimodal "github.com/haomingbai/lgc/plugin/captcha/multimodal"
	problemhttp "github.com/haomingbai/lgc/plugin/problem/http"
	sessionfile "github.com/haomingbai/lgc/plugin/sessionstore/file"
)

// maxSourceBytes bounds non-interactive source input read from standard input.
const maxSourceBytes = 16 << 20

var environmentNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// NewBundledRegistry creates a registry containing the providers distributed
// with this build. Provider registration is explicit; importing a plugin
// package never registers it by itself.
func NewBundledRegistry() (*Registry, error) {
	registry := NewRegistry()
	ctx := context.Background()
	providers := []port.Provider{
		captchacommand.NewProvider(),
		captchamultimodal.NewProvider(),
		captchadeepseekocr.NewProvider(),
		sessionfile.NewProvider(),
		problemhttp.NewProvider(),
	}
	for _, provider := range providers {
		if err := registry.RegisterProvider(ctx, provider); err != nil {
			return nil, err
		}
	}
	return registry, nil
}

func cloneProviderConfig(source port.ProviderConfig) port.ProviderConfig {
	if source == nil {
		return nil
	}
	cloned := make(port.ProviderConfig, len(source))
	for key, value := range source {
		cloned[key] = append(json.RawMessage(nil), value...)
	}
	return cloned
}

// resolveCaptchaProviderConfig resolves the selected provider's secret
// references and injects the transient api_key field. A literal api_key
// supplied in the configuration file is used as-is and takes precedence over
// api_key_ref. The secret never leaves this in-memory provider configuration.
func resolveCaptchaProviderConfig(source port.ProviderConfig) (port.ProviderConfig, error) {
	resolved := cloneProviderConfig(source)
	if resolved == nil {
		resolved = make(port.ProviderConfig)
	}
	hasLiteral, err := hasLiteralAPIKey(resolved)
	if err != nil {
		return nil, err
	}
	if hasLiteral {
		return resolved, nil
	}

	rawReference, present := resolved["api_key_ref"]
	if !present || len(rawReference) == 0 || strings.TrimSpace(string(rawReference)) == "null" {
		return resolved, nil
	}

	var reference string
	if err := json.Unmarshal(rawReference, &reference); err != nil {
		return nil, pluginError(
			"resolve CAPTCHA secret",
			errors.New("api_key_ref must be a string"),
		)
	}
	name, ok := strings.CutPrefix(reference, "env:")
	if !ok {
		return nil, pluginError(
			"resolve CAPTCHA secret",
			errors.New("only env:NAME secret references are supported"),
		)
	}
	if !environmentNamePattern.MatchString(name) {
		return nil, pluginError(
			"resolve CAPTCHA secret",
			errors.New("api_key_ref contains an invalid environment variable name"),
		)
	}
	value, present := os.LookupEnv(name)
	if !present {
		return nil, pluginError(
			"resolve CAPTCHA secret",
			fmt.Errorf("environment variable %s is not set", name),
		)
	}
	if strings.TrimSpace(value) == "" {
		return nil, pluginError(
			"resolve CAPTCHA secret",
			fmt.Errorf("environment variable %s is empty", name),
		)
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, pluginError("resolve CAPTCHA secret", err)
	}
	resolved["api_key"] = encoded
	return resolved, nil
}

func hasLiteralAPIKey(resolved port.ProviderConfig) (bool, error) {
	rawKey, present := resolved["api_key"]
	if !present || len(rawKey) == 0 || strings.TrimSpace(string(rawKey)) == "null" {
		return false, nil
	}
	var key string
	if err := json.Unmarshal(rawKey, &key); err != nil {
		return false, pluginError(
			"resolve CAPTCHA secret",
			errors.New("api_key must be a string"),
		)
	}
	return strings.TrimSpace(key) != "", nil
}

type roundRobinCaptchaSolver struct {
	solvers []port.CaptchaSolver
	next    atomic.Uint64
}

func (r *roundRobinCaptchaSolver) Solve(
	ctx context.Context,
	challenge domain.CaptchaChallenge,
) (string, error) {
	index := r.next.Add(1) - 1
	solver := r.solvers[index%uint64(len(r.solvers))]
	return solver.Solve(ctx, challenge)
}

func (g *Generator) openConfiguredCaptcha(
	ctx context.Context,
	cfg configuration.Configuration,
	bundle *ExecutionResources,
) (port.CaptchaSolver, error) {
	if cfg.CaptchaStrategy == configuration.CaptchaStrategyRoundRobin {
		providers := cfg.CaptchaProviders
		if len(providers) == 0 {
			providers = []string{
				configuration.DefaultCaptchaProviderID,
				configuration.MultimodalCaptchaProviderID,
			}
		}
		solvers := make([]port.CaptchaSolver, 0, len(providers))
		for _, providerID := range providers {
			solver, err := g.openCaptcha(ctx, cfg, providerID)
			if err != nil {
				return nil, err
			}
			bundle.track(solver)
			solvers = append(solvers, solver)
		}
		if len(solvers) == 1 {
			return solvers[0], nil
		}
		return &roundRobinCaptchaSolver{solvers: solvers}, nil
	}
	solver, err := g.openCaptcha(ctx, cfg, cfg.Plugins.Captcha)
	if err != nil {
		return nil, err
	}
	bundle.track(solver)
	return solver, nil
}

func (g *Generator) openCaptcha(
	ctx context.Context,
	cfg configuration.Configuration,
	providerID string,
) (port.CaptchaSolver, error) {
	if providerID == "" {
		return nil, pluginError(
			"select CAPTCHA provider",
			errors.New("no CAPTCHA provider is selected"),
		)
	}
	factory, ok := g.registry.captchaFactory(providerID)
	if !ok {
		return nil, pluginError(
			"select CAPTCHA provider",
			fmt.Errorf("unknown provider %q", providerID),
		)
	}
	providerConfig, err := resolveCaptchaProviderConfig(cfg.PluginConfig[providerID])
	if err != nil {
		return nil, err
	}
	solver, err := factory(ctx, providerConfig)
	if err != nil {
		return nil, pluginError("open CAPTCHA provider "+providerID, err)
	}
	if solver == nil {
		return nil, pluginError(
			"open CAPTCHA provider "+providerID,
			errors.New("factory returned no solver"),
		)
	}
	return solver, nil
}

func (g *Generator) openSessionStore(
	ctx context.Context,
	cfg configuration.Configuration,
) (port.SessionStore, error) {
	providerID := cfg.Plugins.SessionStore
	if providerID == "" {
		return nil, pluginError(
			"select session store",
			errors.New("no session store is selected"),
		)
	}
	factory, ok := g.registry.sessionStoreFactory(providerID)
	if !ok {
		return nil, pluginError(
			"select session store",
			fmt.Errorf("unknown provider %q", providerID),
		)
	}
	providerConfig := cloneProviderConfig(cfg.PluginConfig[providerID])
	if providerConfig == nil {
		providerConfig = make(port.ProviderConfig)
	}
	root, present := providerConfig["root"]
	if !present || isBlankJSONString(root) {
		encoded, err := json.Marshal(cfg.SessionDir)
		if err != nil {
			return nil, pluginError("configure session store", err)
		}
		providerConfig["root"] = encoded
	}
	store, err := factory(ctx, providerConfig)
	if err != nil {
		return nil, pluginError("open session store "+providerID, err)
	}
	if store == nil {
		return nil, pluginError(
			"open session store "+providerID,
			errors.New("factory returned no store"),
		)
	}
	return store, nil
}

func (g *Generator) openProblemLoader(
	ctx context.Context,
	cfg configuration.Configuration,
	requester port.AuthorizedRequester,
) (port.ProblemLoader, error) {
	providerID := cfg.Plugins.ProblemLoader
	if providerID == "" {
		return nil, pluginError(
			"select problem loader",
			errors.New("no problem loader is selected"),
		)
	}
	factory, ok := g.registry.problemLoaderFactory(providerID)
	if !ok {
		return nil, pluginError(
			"select problem loader",
			fmt.Errorf("unknown provider %q", providerID),
		)
	}
	providerConfig := cloneProviderConfig(cfg.PluginConfig[providerID])
	loader, err := factory(ctx, requester, providerConfig)
	if err != nil {
		return nil, pluginError("open problem loader "+providerID, err)
	}
	if loader == nil {
		return nil, pluginError(
			"open problem loader "+providerID,
			errors.New("factory returned no loader"),
		)
	}
	return loader, nil
}

func isBlankJSONString(raw json.RawMessage) bool {
	value := strings.TrimSpace(string(raw))
	return value == "" || value == "null" || value == `""`
}

// readSource reads the submit source input exactly once. Source text is never
// written to progress output.
func (g *Generator) readSource(invocation arguments.Invocation) (string, error) {
	switch {
	case invocation.SourcePathSet:
		data, err := readFileBounded(invocation.SourcePath, maxSourceBytes)
		if err != nil {
			return "", domain.Wrap(domain.ErrUsage, "read source file", err)
		}
		return string(data), nil
	case invocation.SourceCodeSet:
		return invocation.SourceCode, nil
	case invocation.SourceStdin:
		if g.stdin == nil {
			return "", domain.Wrap(
				domain.ErrUsage,
				"read source from standard input",
				errors.New("standard input is not available"),
			)
		}
		data, err := io.ReadAll(io.LimitReader(g.stdin, maxSourceBytes+1))
		if err != nil {
			return "", domain.Wrap(domain.ErrUsage, "read source from standard input", err)
		}
		if int64(len(data)) > maxSourceBytes {
			return "", domain.Wrap(
				domain.ErrUsage,
				"read source from standard input",
				fmt.Errorf("input exceeds %d bytes", maxSourceBytes),
			)
		}
		return string(data), nil
	default:
		return "", domain.Wrap(
			domain.ErrUsage,
			"read source",
			errors.New("no source input was supplied"),
		)
	}
}

// readFileBounded reads one source file without buffering an unbounded input.
func readFileBounded(path string, limit int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = file.Close()
	}()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("source file exceeds %d bytes", limit)
	}
	return data, nil
}
