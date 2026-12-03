// Package configuration owns non-secret configuration discovery and
// validation for the LGC command.
package configuration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/haomingbai/lgc/cmd/internal/arguments"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/platform"
	"github.com/haomingbai/lgc/lib/port"
	captchacommand "github.com/haomingbai/lgc/plugin/captcha/command"
	captchamultimodal "github.com/haomingbai/lgc/plugin/captcha/multimodal"
	problemhttp "github.com/haomingbai/lgc/plugin/problem/http"
	sessionfile "github.com/haomingbai/lgc/plugin/sessionstore/file"
)

const (
	defaultProfile          = "default"
	defaultBaseURL          = "https://www.luogu.com.cn"
	defaultRequestTimeout   = "30s"
	defaultJudgeTimeout     = "180s"
	defaultPollInterval     = "1s"
	defaultCaptchaRetries   = 2
	defaultMaxResponseBytes = 4194304
	// thinkingOutputTokens gives the model enough budget to finish reasoning and
	// still emit the short structured answer. It is applied only when thinking
	// is explicitly enabled on the command line.
	thinkingOutputTokens = 4096
)

var profilePattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// PluginSelection contains provider IDs selected by configuration.
type PluginSelection struct {
	Captcha       string `json:"captcha,omitempty"`
	SessionStore  string `json:"session_store,omitempty"`
	RecordUpdate  string `json:"record_update,omitempty"`
	ProblemLoader string `json:"problem_loader,omitempty"`
}

// File is the on-disk JSON configuration document.
//
// Duration fields use Go duration syntax ("30s", "3m"). Unknown fields are
// rejected so that a typo cannot silently change behavior.
type File struct {
	Profile        string                         `json:"profile,omitempty"`
	BaseURL        string                         `json:"base_url,omitempty"`
	Account        string                         `json:"account,omitempty"`
	RequestTimeout string                         `json:"request_timeout,omitempty"`
	JudgeTimeout   string                         `json:"judge_timeout,omitempty"`
	PollInterval   string                         `json:"poll_interval,omitempty"`
	CaptchaRetries int                            `json:"captcha_retries,omitempty"`
	SessionDir     string                         `json:"session_dir,omitempty"`
	Language       string                         `json:"language,omitempty"`
	Plugins        PluginSelection                `json:"plugins,omitempty"`
	PluginConfig   map[string]port.ProviderConfig `json:"plugin_config,omitempty"`
}

// Configuration is the validated, non-secret command configuration.
type Configuration struct {
	Path            string
	Profile         string
	BaseURL         string
	Account         string
	RequestTimeout  time.Duration
	JudgeTimeout    time.Duration
	PollInterval    time.Duration
	CaptchaRetries  int
	SessionDir      string
	DefaultLanguage string
	Plugins         PluginSelection
	PluginConfig    map[string]port.ProviderConfig

	// Raw is the document as loaded from disk, before command-line overrides.
	// It is used by "config show" and never contains a resolved secret.
	Raw *File
}

// Reader selects, loads, and validates one configuration file.
type Reader struct{}

// NewReader creates a configuration reader.
func NewReader() *Reader {
	return &Reader{}
}

// Read consumes the argument stage's invocation and returns validated config.
func (*Reader) Read(
	_ context.Context,
	invocation arguments.Invocation,
) (Configuration, error) {
	file := DefaultFile()
	path := ""

	switch invocation.Command {
	case arguments.CommandHelp, arguments.CommandVersion:
		// Static information commands never touch configuration storage and
		// must succeed even when no configuration environment is available.
		return defaultConfiguration(), nil
	}

	resolvedPath, err := resolvePath(invocation)
	if err != nil {
		return Configuration{}, err
	}
	path = resolvedPath

	skipLoad := invocation.Command == arguments.CommandConfigInit ||
		invocation.Command == arguments.CommandConfigPath
	if !skipLoad {
		loaded, found, err := loadFile(path, invocation.ConfigPathSet)
		if err != nil {
			return Configuration{}, err
		}
		if found {
			file = loaded
		}
	}

	raw := cloneFile(file)
	effective := cloneFile(file)
	if err := applyOverrides(&effective, invocation); err != nil {
		return Configuration{}, err
	}

	configurationValue, err := finalize(effective, path, &raw)
	if err != nil {
		return Configuration{}, err
	}
	return configurationValue, nil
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

// DefaultFile returns the configuration written by "config init".
func DefaultFile() File {
	return File{
		Profile:        defaultProfile,
		BaseURL:        defaultBaseURL,
		RequestTimeout: defaultRequestTimeout,
		JudgeTimeout:   defaultJudgeTimeout,
		PollInterval:   defaultPollInterval,
		CaptchaRetries: defaultCaptchaRetries,
		Plugins: PluginSelection{
			Captcha:       captchamultimodal.ProviderID,
			SessionStore:  sessionfile.ProviderID,
			RecordUpdate:  "",
			ProblemLoader: problemhttp.ProviderID,
		},
		PluginConfig: defaultPluginConfigs(),
	}
}

// defaultConfiguration returns the built-in configuration without touching the
// filesystem. It is used by commands that never read a configuration file.
func defaultConfiguration() Configuration {
	file := DefaultFile()
	return Configuration{
		Profile:        file.Profile,
		BaseURL:        strings.TrimRight(file.BaseURL, "/"),
		RequestTimeout: 30 * time.Second,
		JudgeTimeout:   180 * time.Second,
		PollInterval:   time.Second,
		CaptchaRetries: file.CaptchaRetries,
		Plugins:        file.Plugins,
		PluginConfig:   cloneProviderConfigs(file.PluginConfig),
	}
}

// Encode renders a configuration document for "config init" and "config show".
func Encode(file File) ([]byte, error) {
	encoded, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode configuration: %w", err)
	}
	return append(encoded, '\n'), nil
}

// EffectiveFile renders the effective configuration as a displayable document.
// Resolved secrets and any literal secret fields are removed.
func EffectiveFile(configurationValue Configuration) File {
	file := File{
		Profile:        configurationValue.Profile,
		BaseURL:        configurationValue.BaseURL,
		Account:        configurationValue.Account,
		RequestTimeout: configurationValue.RequestTimeout.String(),
		JudgeTimeout:   configurationValue.JudgeTimeout.String(),
		PollInterval:   configurationValue.PollInterval.String(),
		CaptchaRetries: configurationValue.CaptchaRetries,
		SessionDir:     configurationValue.SessionDir,
		Language:       configurationValue.DefaultLanguage,
		Plugins:        configurationValue.Plugins,
		PluginConfig:   cloneProviderConfigs(configurationValue.PluginConfig),
	}
	for _, providerConfig := range file.PluginConfig {
		delete(providerConfig, "api_key")
	}
	return file
}

func resolvePath(invocation arguments.Invocation) (string, error) {
	if invocation.ConfigPathSet {
		if strings.TrimSpace(invocation.ConfigPath) == "" {
			return "", usageError("configuration path must not be empty")
		}
		return invocation.ConfigPath, nil
	}
	return DefaultPath()
}

// loadFile reads and strictly decodes one configuration file. A missing
// default file is reported as an absent value; a missing explicit file is an
// error.
func loadFile(path string, explicit bool) (File, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			if explicit {
				return File{}, false, domain.Wrap(
					domain.ErrUsage,
					fmt.Sprintf("read configuration %s", path),
					err,
				)
			}
			return File{}, false, nil
		}
		return File{}, false, domain.Wrap(
			domain.ErrUsage,
			fmt.Sprintf("read configuration %s", path),
			err,
		)
	}

	file := DefaultFile()
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		return File{}, false, domain.Wrap(
			domain.ErrUsage,
			fmt.Sprintf("parse configuration %s", path),
			err,
		)
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return File{}, false, domain.Wrap(
			domain.ErrUsage,
			fmt.Sprintf("parse configuration %s", path),
			errors.New("unexpected trailing data"),
		)
	}
	mergeDefaultProviderConfigs(data, &file)
	return file, true, nil
}

// mergeDefaultProviderConfigs merges each explicitly supplied provider
// configuration object over its built-in defaults. Encoding/json replaces a
// whole map value when the document supplies one, so a partial provider
// document would otherwise discard the defaults for its omitted fields.
func mergeDefaultProviderConfigs(data []byte, file *File) {
	var document struct {
		PluginConfig map[string]json.RawMessage `json:"plugin_config"`
	}
	if err := json.Unmarshal(data, &document); err != nil {
		return
	}
	defaults := DefaultFile().PluginConfig
	for providerID, raw := range document.PluginConfig {
		value := strings.TrimSpace(string(raw))
		if value == "" || value == "null" {
			file.PluginConfig[providerID] = nil
			continue
		}
		var overrides map[string]json.RawMessage
		if err := json.Unmarshal(raw, &overrides); err != nil {
			continue
		}
		merged := make(port.ProviderConfig, len(defaults[providerID])+len(overrides))
		for key, defaultValue := range defaults[providerID] {
			merged[key] = defaultValue
		}
		for key, override := range overrides {
			merged[key] = override
		}
		if file.PluginConfig == nil {
			file.PluginConfig = make(map[string]port.ProviderConfig)
		}
		file.PluginConfig[providerID] = merged
	}
}

func applyOverrides(file *File, invocation arguments.Invocation) error {
	if invocation.ProfileSet {
		file.Profile = invocation.Profile
	}
	if invocation.RequestTimeoutSet {
		file.RequestTimeout = invocation.RequestTimeout.String()
	}
	if invocation.JudgeTimeoutSet {
		file.JudgeTimeout = invocation.JudgeTimeout.String()
	}
	if invocation.PollIntervalSet {
		file.PollInterval = invocation.PollInterval.String()
	}
	if invocation.AccountSet {
		file.Account = invocation.Account
	}
	if invocation.LanguageSet {
		file.Language = invocation.Language
	}
	if invocation.CaptchaRetriesSet {
		file.CaptchaRetries = invocation.CaptchaRetries
	}
	if invocation.CaptchaProviderSet {
		file.Plugins.Captcha = invocation.CaptchaProvider
	}

	captchaProvider := file.Plugins.Captcha
	commandOverrides := invocation.CaptchaCommandSet || invocation.CaptchaArgsSet
	multimodalOverrides := invocation.CaptchaEndpointSet ||
		invocation.CaptchaModelSet ||
		invocation.CaptchaAPIKeyEnvSet ||
		invocation.CaptchaThinkingSet
	if commandOverrides || multimodalOverrides {
		if commandOverrides && captchaProvider != captchacommand.ProviderID {
			return usageError(
				"--captcha-command and --captcha-arg require CAPTCHA provider %q",
				captchacommand.ProviderID,
			)
		}
		if multimodalOverrides && captchaProvider != captchamultimodal.ProviderID {
			return usageError(
				"--captcha-endpoint, --captcha-model, --captcha-api-key-env, and "+
					"--captcha-thinking require CAPTCHA provider %q",
				captchamultimodal.ProviderID,
			)
		}

		providerConfig := file.PluginConfig[captchaProvider]
		if providerConfig == nil {
			providerConfig = make(port.ProviderConfig)
		}
		if invocation.CaptchaCommandSet {
			if err := setStringField(providerConfig, "executable", invocation.CaptchaCommand); err != nil {
				return err
			}
		}
		if invocation.CaptchaArgsSet {
			if err := setJSONField(providerConfig, "args", invocation.CaptchaArgs); err != nil {
				return err
			}
		}
		if invocation.CaptchaEndpointSet {
			if err := setStringField(providerConfig, "endpoint", invocation.CaptchaEndpoint); err != nil {
				return err
			}
		}
		if invocation.CaptchaModelSet {
			if err := setStringField(providerConfig, "model", invocation.CaptchaModel); err != nil {
				return err
			}
		}
		if invocation.CaptchaAPIKeyEnvSet {
			if err := setStringField(
				providerConfig,
				"api_key_ref",
				"env:"+invocation.CaptchaAPIKeyEnv,
			); err != nil {
				return err
			}
			// The command-line reference supersedes a literal key from the
			// configuration file.
			delete(providerConfig, "api_key")
		}
		if invocation.CaptchaThinkingSet {
			// The provider field is the inverse: thinking is disabled by
			// default and only enabled explicitly.
			if err := setJSONField(providerConfig, "disable_thinking", !invocation.CaptchaThinking); err != nil {
				return err
			}
			if invocation.CaptchaThinking {
				// Thinking consumes the output budget before the final JSON
				// answer is emitted; the fast default is too small for it.
				if err := setJSONField(providerConfig, "max_output_tokens", thinkingOutputTokens); err != nil {
					return err
				}
			}
		}
		if file.PluginConfig == nil {
			file.PluginConfig = make(map[string]port.ProviderConfig)
		}
		file.PluginConfig[captchaProvider] = providerConfig
	}

	return nil
}

func setStringField(providerConfig port.ProviderConfig, key, value string) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("encode provider field %s: %w", key, err)
	}
	providerConfig[key] = encoded
	return nil
}

func setJSONField(providerConfig port.ProviderConfig, key string, value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("encode provider field %s: %w", key, err)
	}
	providerConfig[key] = encoded
	return nil
}

func finalize(file File, path string, raw *File) (Configuration, error) {
	if err := validateFile(file); err != nil {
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
	if strings.TrimSpace(sessionDirectory) == "" {
		sessionDirectory, err = defaultSessionDir()
		if err != nil {
			return Configuration{}, err
		}
	}

	return Configuration{
		Path:            path,
		Profile:         file.Profile,
		BaseURL:         strings.TrimRight(file.BaseURL, "/"),
		Account:         file.Account,
		RequestTimeout:  requestTimeout,
		JudgeTimeout:    judgeTimeout,
		PollInterval:    pollInterval,
		CaptchaRetries:  file.CaptchaRetries,
		SessionDir:      sessionDirectory,
		DefaultLanguage: file.Language,
		Plugins:         file.Plugins,
		PluginConfig:    cloneProviderConfigs(file.PluginConfig),
		Raw:             raw,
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

func defaultSessionDir() (string, error) {
	directory, err := platform.SessionDir("lgc")
	if err != nil {
		return "", domain.Wrap(domain.ErrUsage, "resolve session directory", err)
	}
	return directory, nil
}

func defaultPluginConfigs() map[string]port.ProviderConfig {
	stringValue := func(value string) json.RawMessage {
		encoded, _ := json.Marshal(value)
		return encoded
	}
	intValue := func(value int) json.RawMessage {
		encoded, _ := json.Marshal(value)
		return encoded
	}
	return map[string]port.ProviderConfig{
		captchamultimodal.ProviderID: {
			"endpoint":              stringValue("https://api.deepseek.com/chat/completions"),
			"model":                 stringValue("deepseek-flash"),
			"api_key_ref":           stringValue("env:LGC_CAPTCHA_API_KEY"),
			"timeout":               stringValue("60s"),
			"max_response_bytes":    intValue(65536),
			"max_answer_bytes":      intValue(256),
			"max_output_tokens":     intValue(128),
			"max_transport_retries": intValue(1),
			"disable_thinking":      json.RawMessage("true"),
		},
		sessionfile.ProviderID: {
			"root": stringValue(""),
		},
		problemhttp.ProviderID: {
			"max_response_bytes": intValue(defaultMaxResponseBytes),
		},
	}
}

func cloneFile(file File) File {
	file.PluginConfig = cloneProviderConfigs(file.PluginConfig)
	return file
}

func cloneProviderConfigs(
	source map[string]port.ProviderConfig,
) map[string]port.ProviderConfig {
	if source == nil {
		return nil
	}
	cloned := make(map[string]port.ProviderConfig, len(source))
	for providerID, providerConfig := range source {
		if providerConfig == nil {
			cloned[providerID] = nil
			continue
		}
		copied := make(port.ProviderConfig, len(providerConfig))
		for key, value := range providerConfig {
			copied[key] = append(json.RawMessage(nil), value...)
		}
		cloned[providerID] = copied
	}
	return cloned
}

func usageError(format string, args ...any) error {
	return domain.Wrap(domain.ErrUsage, "configuration", fmt.Errorf(format, args...))
}
