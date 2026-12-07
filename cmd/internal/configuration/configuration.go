// Package configuration owns non-secret configuration discovery and
// validation for the LGC command.
package configuration

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/haomingbai/lgc/cmd/internal/arguments"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/platform"
	"github.com/haomingbai/lgc/lib/port"
)

const (
	// DefaultCaptchaProviderID is the default CAPTCHA provider identifier.
	DefaultCaptchaProviderID = "lgc.captcha.ocr"
	// MultimodalCaptchaProviderID is the multimodal-model CAPTCHA provider identifier.
	MultimodalCaptchaProviderID = "lgc.captcha.multimodal"
	// CommandCaptchaProviderID is the external-command CAPTCHA provider identifier.
	CommandCaptchaProviderID = "lgc.captcha.command"
	// CaptchaStrategySingle uses the single configured CAPTCHA provider.
	CaptchaStrategySingle = "single"
	// CaptchaStrategyRoundRobin alternates across configured CAPTCHA providers.
	CaptchaStrategyRoundRobin = "round_robin"
	// DefaultSessionStoreProviderID is the default session-store provider identifier.
	DefaultSessionStoreProviderID = "lgc.sessionstore.file"
	// DefaultProblemLoaderProviderID is the default problem-loader provider identifier.
	DefaultProblemLoaderProviderID = "lgc.problem.http"

	defaultProfile        = "default"
	defaultBaseURL        = "https://www.luogu.com.cn"
	defaultRequestTimeout = "30s"
	defaultJudgeTimeout   = "180s"
	defaultPollInterval   = "1s"
	defaultCaptchaRetries = 2
	// thinkingOutputTokens gives the model enough budget to finish reasoning and
	// still emit the short structured answer. It is applied only when thinking
	// is explicitly enabled on the command line.
	thinkingOutputTokens = 4096
)

// ProviderCatalog describes the registered providers available for
// configuration defaults and validation.
type ProviderCatalog interface {
	HasProvider(kind port.ProviderKind, id string) bool
	KnownProvider(id string) bool
	ValidateConfig(id string, config port.ProviderConfig) error
	DefaultConfigs() map[string]port.ProviderConfig
}

// PluginSelection contains provider IDs selected by configuration.
type PluginSelection struct {
	Captcha       string `json:"captcha,omitempty"`
	SessionStore  string `json:"session_store,omitempty"`
	RecordUpdate  string `json:"record_update,omitempty"`
	ProblemLoader string `json:"problem_loader,omitempty"`
}

type effectivePluginSelection struct {
	Captcha       string `json:"captcha"`
	SessionStore  string `json:"session_store,omitempty"`
	RecordUpdate  string `json:"record_update,omitempty"`
	ProblemLoader string `json:"problem_loader,omitempty"`
}

type effectiveFile struct {
	Profile          string                         `json:"profile,omitempty"`
	BaseURL          string                         `json:"base_url,omitempty"`
	Account          string                         `json:"account,omitempty"`
	RequestTimeout   string                         `json:"request_timeout,omitempty"`
	JudgeTimeout     string                         `json:"judge_timeout,omitempty"`
	PollInterval     string                         `json:"poll_interval,omitempty"`
	CaptchaRetries   int                            `json:"captcha_retries"`
	CaptchaStrategy  string                         `json:"captcha_strategy,omitempty"`
	CaptchaProviders []string                       `json:"captcha_providers,omitempty"`
	SessionDir       string                         `json:"session_dir,omitempty"`
	Language         string                         `json:"language,omitempty"`
	Plugins          effectivePluginSelection       `json:"plugins"`
	PluginConfig     map[string]port.ProviderConfig `json:"plugin_config,omitempty"`
}

// File is the on-disk JSON configuration document.
//
// Duration fields use Go duration syntax ("30s", "3m"). Unknown fields are
// rejected so that a typo cannot silently change behavior.
type File struct {
	Profile          string                         `json:"profile,omitempty"`
	BaseURL          string                         `json:"base_url,omitempty"`
	Account          string                         `json:"account,omitempty"`
	RequestTimeout   string                         `json:"request_timeout,omitempty"`
	JudgeTimeout     string                         `json:"judge_timeout,omitempty"`
	PollInterval     string                         `json:"poll_interval,omitempty"`
	CaptchaRetries   int                            `json:"captcha_retries,omitempty"`
	CaptchaStrategy  string                         `json:"captcha_strategy,omitempty"`
	CaptchaProviders []string                       `json:"captcha_providers,omitempty"`
	SessionDir       string                         `json:"session_dir,omitempty"`
	Language         string                         `json:"language,omitempty"`
	Plugins          PluginSelection                `json:"plugins,omitempty"`
	PluginConfig     map[string]port.ProviderConfig `json:"plugin_config,omitempty"`
}

// Configuration is the validated, non-secret command configuration.
type Configuration struct {
	Path             string
	Profile          string
	BaseURL          string
	Account          string
	RequestTimeout   time.Duration
	JudgeTimeout     time.Duration
	PollInterval     time.Duration
	CaptchaRetries   int
	CaptchaStrategy  string
	CaptchaProviders []string
	SessionDir       string
	DefaultLanguage  string
	Plugins          PluginSelection
	PluginConfig     map[string]port.ProviderConfig

	// Raw is the document as loaded from disk, before command-line overrides.
	// It is used by "config show" and never contains a resolved secret.
	Raw *File
}

// Reader selects, loads, and validates one configuration file.
type Reader struct {
	catalog ProviderCatalog
}

// NewReader creates a configuration reader backed by catalog. A nil catalog
// omits provider default configurations and provider-specific validation.
func NewReader(catalog ProviderCatalog) *Reader {
	return &Reader{catalog: catalog}
}

// DefaultFile returns the default configuration document for this reader's
// provider catalog.
func (r *Reader) DefaultFile() File {
	return DefaultFile(r.catalog)
}

// Read consumes the argument stage's invocation and returns validated config.
func (r *Reader) Read(
	_ context.Context,
	invocation arguments.Invocation,
) (Configuration, error) {
	switch invocation.Command {
	case arguments.CommandHelp, arguments.CommandVersion:
		// Static information commands never touch configuration storage and
		// must succeed even when no configuration environment is available.
		return defaultConfiguration(r.catalog), nil
	}

	resolvedPath, err := resolvePath(invocation)
	if err != nil {
		return Configuration{}, err
	}

	file := DefaultFile(r.catalog)
	if invocation.Command != arguments.CommandConfigPath {
		loaded, found, err := loadFile(resolvedPath, invocation.ConfigPathSet, r.catalog)
		if err != nil {
			return Configuration{}, err
		}
		if found {
			file = loaded
		} else if err := writeDefaultFile(resolvedPath, file); err != nil {
			return Configuration{}, err
		}
	}

	raw := cloneFile(file)
	effective := cloneFile(file)
	if err := applyOverrides(&effective, invocation); err != nil {
		return Configuration{}, err
	}

	return finalize(effective, resolvedPath, &raw, r.catalog)
}

// DefaultPath returns the platform configuration path used when no explicit
// --config value is supplied.
func DefaultPath() (string, error) {
	path, err := platform.ConfigPath("lgc", "config.json")
	if err != nil {
		return "", domain.Wrap(domain.ErrUsage, "resolve configuration directory", err)
	}
	return path, nil
}

// DefaultFile returns the built-in configuration document for catalog. When
// catalog is non-nil, registered provider defaults populate PluginConfig.
func DefaultFile(catalog ProviderCatalog) File {
	var pluginConfigs map[string]port.ProviderConfig
	if catalog != nil {
		pluginConfigs = cloneProviderConfigs(catalog.DefaultConfigs())
	}
	return File{
		Profile:         defaultProfile,
		BaseURL:         defaultBaseURL,
		RequestTimeout:  defaultRequestTimeout,
		JudgeTimeout:    defaultJudgeTimeout,
		PollInterval:    defaultPollInterval,
		CaptchaRetries:  defaultCaptchaRetries,
		CaptchaStrategy: CaptchaStrategySingle,
		Plugins: PluginSelection{
			Captcha:       DefaultCaptchaProviderID,
			SessionStore:  DefaultSessionStoreProviderID,
			RecordUpdate:  "",
			ProblemLoader: DefaultProblemLoaderProviderID,
		},
		PluginConfig: pluginConfigs,
	}
}

// defaultConfiguration returns the built-in configuration without touching the
// filesystem. It is used by commands that never read a configuration file.
func defaultConfiguration(catalog ProviderCatalog) Configuration {
	file := DefaultFile(catalog)
	return Configuration{
		Profile:         file.Profile,
		BaseURL:         strings.TrimRight(file.BaseURL, "/"),
		RequestTimeout:  30 * time.Second,
		JudgeTimeout:    180 * time.Second,
		PollInterval:    time.Second,
		CaptchaRetries:  file.CaptchaRetries,
		CaptchaStrategy: file.CaptchaStrategy,
		Plugins:         file.Plugins,
		PluginConfig:    cloneProviderConfigs(file.PluginConfig),
	}
}

// Encode renders a configuration document for persistence and testing.
func Encode(file File) ([]byte, error) {
	encoded, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode configuration: %w", err)
	}
	return append(encoded, '\n'), nil
}

// EncodeEffective renders the effective configuration for "config show",
// redacting secrets like EffectiveFile while preserving explicit zero values
// such as captcha_retries: 0 and plugins.captcha: "".
func EncodeEffective(configurationValue Configuration) ([]byte, error) {
	file := EffectiveFile(configurationValue)
	display := effectiveFile{
		Profile:          file.Profile,
		BaseURL:          file.BaseURL,
		Account:          file.Account,
		RequestTimeout:   file.RequestTimeout,
		JudgeTimeout:     file.JudgeTimeout,
		PollInterval:     file.PollInterval,
		CaptchaRetries:   file.CaptchaRetries,
		CaptchaStrategy:  file.CaptchaStrategy,
		CaptchaProviders: file.CaptchaProviders,
		SessionDir:       file.SessionDir,
		Language:         file.Language,
		Plugins: effectivePluginSelection{
			Captcha:       file.Plugins.Captcha,
			SessionStore:  file.Plugins.SessionStore,
			RecordUpdate:  file.Plugins.RecordUpdate,
			ProblemLoader: file.Plugins.ProblemLoader,
		},
		PluginConfig: file.PluginConfig,
	}
	encoded, err := json.MarshalIndent(display, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode configuration: %w", err)
	}
	return append(encoded, '\n'), nil
}

// EffectiveFile renders the effective configuration as a displayable document.
// Resolved secrets and any literal secret fields are removed.
func EffectiveFile(configurationValue Configuration) File {
	file := File{
		Profile:          configurationValue.Profile,
		BaseURL:          configurationValue.BaseURL,
		Account:          configurationValue.Account,
		RequestTimeout:   configurationValue.RequestTimeout.String(),
		JudgeTimeout:     configurationValue.JudgeTimeout.String(),
		PollInterval:     configurationValue.PollInterval.String(),
		CaptchaRetries:   configurationValue.CaptchaRetries,
		CaptchaStrategy:  configurationValue.CaptchaStrategy,
		CaptchaProviders: append([]string(nil), configurationValue.CaptchaProviders...),
		SessionDir:       configurationValue.SessionDir,
		Language:         configurationValue.DefaultLanguage,
		Plugins:          configurationValue.Plugins,
		PluginConfig:     cloneProviderConfigs(configurationValue.PluginConfig),
	}
	for _, providerConfig := range file.PluginConfig {
		delete(providerConfig, "api_key")
	}
	return file
}

func finalize(
	file File,
	path string,
	raw *File,
	catalog ProviderCatalog,
) (Configuration, error) {
	if err := validateFile(file, catalog); err != nil {
		return Configuration{}, err
	}

	requestTimeout, err := parseDurationField("request_timeout", file.RequestTimeout)
	if err != nil {
		return Configuration{}, err
	}
	judgeTimeout, err := parseDurationField("judge_timeout", file.JudgeTimeout)
	if err != nil {
		return Configuration{}, err
	}
	pollInterval, err := parseDurationField("poll_interval", file.PollInterval)
	if err != nil {
		return Configuration{}, err
	}

	sessionDirectory := file.SessionDir
	if root := configuredSessionRoot(file); root != "" {
		sessionDirectory = root
	} else if strings.TrimSpace(sessionDirectory) == "" {
		sessionDirectory, err = defaultSessionDir()
		if err != nil {
			return Configuration{}, err
		}
	}

	strategy := strings.TrimSpace(file.CaptchaStrategy)
	if strategy == "" {
		strategy = CaptchaStrategySingle
	}
	providers := append([]string(nil), file.CaptchaProviders...)
	if strategy == CaptchaStrategyRoundRobin && len(providers) == 0 {
		providers = []string{DefaultCaptchaProviderID, MultimodalCaptchaProviderID}
	}

	return Configuration{
		Path:             path,
		Profile:          file.Profile,
		BaseURL:          strings.TrimRight(file.BaseURL, "/"),
		Account:          file.Account,
		RequestTimeout:   requestTimeout,
		JudgeTimeout:     judgeTimeout,
		PollInterval:     pollInterval,
		CaptchaRetries:   file.CaptchaRetries,
		CaptchaStrategy:  strategy,
		CaptchaProviders: providers,
		SessionDir:       sessionDirectory,
		DefaultLanguage:  file.Language,
		Plugins:          file.Plugins,
		PluginConfig:     cloneProviderConfigs(file.PluginConfig),
		Raw:              raw,
	}, nil
}

func parseDurationField(name, value string) (time.Duration, error) {
	duration, err := time.ParseDuration(value)
	if err != nil {
		return 0, domain.Wrap(
			domain.ErrUsage,
			fmt.Sprintf("configuration %s", name),
			err,
		)
	}
	if duration <= 0 {
		return 0, usageError("configuration %s must be positive", name)
	}
	return duration, nil
}

func configuredSessionRoot(file File) string {
	if file.Plugins.SessionStore != DefaultSessionStoreProviderID {
		return ""
	}
	raw, ok := file.PluginConfig[DefaultSessionStoreProviderID]["root"]
	if !ok || len(raw) == 0 {
		return ""
	}
	var root string
	if err := json.Unmarshal(raw, &root); err != nil {
		return ""
	}
	if strings.TrimSpace(root) == "" {
		return ""
	}
	return root
}

func defaultSessionDir() (string, error) {
	directory, err := platform.SessionDir("lgc")
	if err != nil {
		return "", domain.Wrap(domain.ErrUsage, "resolve session directory", err)
	}
	return directory, nil
}

func usageError(format string, args ...any) error {
	return domain.Wrap(domain.ErrUsage, "configuration", fmt.Errorf(format, args...))
}
