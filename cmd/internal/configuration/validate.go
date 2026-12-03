package configuration

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/haomingbai/lgc/lib/port"
	captchacommand "github.com/haomingbai/lgc/plugin/captcha/command"
	captchamultimodal "github.com/haomingbai/lgc/plugin/captcha/multimodal"
	problemhttp "github.com/haomingbai/lgc/plugin/problem/http"
	sessionfile "github.com/haomingbai/lgc/plugin/sessionstore/file"
)

var secretReferencePattern = regexp.MustCompile(`^env:[A-Za-z_][A-Za-z0-9_]*$`)

func validateFile(file File) error {
	if !profilePattern.MatchString(file.Profile) {
		return usageError(
			"profile %q must match [A-Za-z0-9._-]{1,64}",
			file.Profile,
		)
	}
	if err := validateBaseURL(file.BaseURL); err != nil {
		return err
	}
	if file.CaptchaRetries < 0 {
		return usageError("captcha_retries must not be negative")
	}
	if err := validatePluginSelection(file.Plugins); err != nil {
		return err
	}
	return validatePluginConfigs(file)
}

func validateBaseURL(value string) error {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil {
		return usageError("base_url is not a valid URL: %v", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return usageError("base_url scheme must be http or https")
	}
	if parsed.Host == "" {
		return usageError("base_url must include a host")
	}
	if parsed.User != nil {
		return usageError("base_url must not contain credentials")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return usageError("base_url must not contain a query or fragment")
	}
	if parsed.Scheme == "http" && !isLocalHost(parsed.Hostname()) {
		return usageError("base_url may use http only for a localhost test server")
	}
	return nil
}

func isLocalHost(host string) bool {
	switch strings.ToLower(host) {
	case "localhost", "127.0.0.1", "::1":
		return true
	default:
		return false
	}
}

func validatePluginSelection(selection PluginSelection) error {
	if selection.Captcha != "" &&
		selection.Captcha != captchacommand.ProviderID &&
		selection.Captcha != captchamultimodal.ProviderID {
		return usageError("plugins.captcha selects unknown provider %q", selection.Captcha)
	}
	if selection.SessionStore != "" && selection.SessionStore != sessionfile.ProviderID {
		return usageError("plugins.session_store selects unknown provider %q", selection.SessionStore)
	}
	if selection.ProblemLoader != "" && selection.ProblemLoader != problemhttp.ProviderID {
		return usageError("plugins.problem_loader selects unknown provider %q", selection.ProblemLoader)
	}
	if selection.RecordUpdate != "" {
		// Pushed record updates are deferred; polling is the first-release
		// observation path. Fail closed instead of silently ignoring a
		// configuration the user believes is active.
		return usageError(
			"plugins.record_update is not available in this build; leave it empty to use polling",
		)
	}
	return nil
}

func knownProviderID(providerID string) bool {
	switch providerID {
	case captchacommand.ProviderID,
		captchamultimodal.ProviderID,
		sessionfile.ProviderID,
		problemhttp.ProviderID:
		return true
	default:
		return false
	}
}

func validatePluginConfigs(file File) error {
	for providerID := range file.PluginConfig {
		if !knownProviderID(providerID) {
			return usageError("plugin_config contains unknown provider %q", providerID)
		}
	}

	switch file.Plugins.Captcha {
	case captchacommand.ProviderID:
		return validateCommandCaptchaConfig(file.PluginConfig[captchacommand.ProviderID])
	case captchamultimodal.ProviderID:
		return validateMultimodalCaptchaConfig(file.PluginConfig[captchamultimodal.ProviderID])
	default:
		return nil
	}
}

func validateCommandCaptchaConfig(providerConfig port.ProviderConfig) error {
	providerID := captchacommand.ProviderID
	if providerConfig == nil {
		return usageError("plugin_config.%s is required for the selected CAPTCHA provider", providerID)
	}

	executable, present, err := decodeConfigString(providerConfig, providerID, "executable")
	if err != nil {
		return err
	}
	if !present || strings.TrimSpace(executable) == "" {
		return usageError("plugin_config.%s.executable is required", providerID)
	}

	arguments, present, err := decodeConfigStrings(providerConfig, providerID, "args")
	if err != nil {
		return err
	}
	if !present {
		return usageError("plugin_config.%s.args is required", providerID)
	}
	placeholders := 0
	for _, argument := range arguments {
		if argument == "{image}" {
			placeholders++
		}
	}
	if placeholders != 1 {
		return usageError(
			"plugin_config.%s.args must contain exactly one {image} placeholder",
			providerID,
		)
	}

	if err := validateOptionalDuration(providerConfig, providerID, "timeout"); err != nil {
		return err
	}
	for _, key := range []string{"max_stdout_bytes", "max_stderr_bytes"} {
		if err := validateOptionalPositiveInteger(providerConfig, providerID, key); err != nil {
			return err
		}
	}
	if _, _, err := decodeConfigString(providerConfig, providerID, "working_dir"); err != nil {
		return err
	}
	if _, _, err := decodeConfigStrings(providerConfig, providerID, "env_allowlist"); err != nil {
		return err
	}
	return nil
}

func validateMultimodalCaptchaConfig(providerConfig port.ProviderConfig) error {
	providerID := captchamultimodal.ProviderID
	if providerConfig == nil {
		return usageError("plugin_config.%s is required for the selected CAPTCHA provider", providerID)
	}

	endpoint, present, err := decodeConfigString(providerConfig, providerID, "endpoint")
	if err != nil {
		return err
	}
	if !present {
		return usageError("plugin_config.%s.endpoint is required", providerID)
	}
	if err := validateEndpoint(endpoint); err != nil {
		return err
	}

	modelName, present, err := decodeConfigString(providerConfig, providerID, "model")
	if err != nil {
		return err
	}
	if !present || strings.TrimSpace(modelName) == "" {
		return usageError("plugin_config.%s.model is required", providerID)
	}

	apiKey, apiKeyPresent, err := decodeConfigString(providerConfig, providerID, "api_key")
	if err != nil {
		return err
	}
	if apiKeyPresent && strings.TrimSpace(apiKey) == "" {
		return usageError("plugin_config.%s.api_key must not be empty", providerID)
	}

	secretReference, referencePresent, err := decodeConfigString(providerConfig, providerID, "api_key_ref")
	if err != nil {
		return err
	}
	if referencePresent && !secretReferencePattern.MatchString(secretReference) {
		return usageError(
			"plugin_config.%s.api_key_ref must be a secret reference of the form env:NAME",
			providerID,
		)
	}
	if !apiKeyPresent && !referencePresent {
		return usageError(
			"plugin_config.%s requires either a literal api_key or an api_key_ref of the form env:NAME",
			providerID,
		)
	}

	if err := validateOptionalDuration(providerConfig, providerID, "timeout"); err != nil {
		return err
	}
	for _, key := range []string{
		"max_response_bytes",
		"max_answer_bytes",
		"max_output_tokens",
	} {
		if err := validateOptionalPositiveInteger(providerConfig, providerID, key); err != nil {
			return err
		}
	}
	if err := validateOptionalNonNegativeInteger(
		providerConfig,
		providerID,
		"max_transport_retries",
	); err != nil {
		return err
	}
	if _, _, err := decodeConfigBool(providerConfig, providerID, "disable_thinking"); err != nil {
		return err
	}
	if _, _, err := decodeConfigString(providerConfig, providerID, "prompt"); err != nil {
		return err
	}
	return nil
}

func validateEndpoint(value string) error {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil {
		return usageError("CAPTCHA endpoint is not a valid URL: %v", err)
	}
	if parsed.Scheme != "https" &&
		!(parsed.Scheme == "http" && isLocalHost(parsed.Hostname())) {
		return usageError("CAPTCHA endpoint must use https")
	}
	if parsed.Host == "" {
		return usageError("CAPTCHA endpoint must include a host")
	}
	if parsed.User != nil {
		return usageError("CAPTCHA endpoint must not contain credentials")
	}
	return nil
}

func decodeConfigString(
	providerConfig port.ProviderConfig,
	providerID, key string,
) (string, bool, error) {
	raw, present := providerConfig[key]
	if !present {
		return "", false, nil
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", true, usageError("plugin_config.%s.%s must be a string", providerID, key)
	}
	return value, true, nil
}

func decodeConfigStrings(
	providerConfig port.ProviderConfig,
	providerID, key string,
) ([]string, bool, error) {
	raw, present := providerConfig[key]
	if !present {
		return nil, false, nil
	}
	var values []string
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil, true, usageError(
			"plugin_config.%s.%s must be an array of strings",
			providerID,
			key,
		)
	}
	return values, true, nil
}

func decodeConfigBool(
	providerConfig port.ProviderConfig,
	providerID, key string,
) (bool, bool, error) {
	raw, present := providerConfig[key]
	if !present {
		return false, false, nil
	}
	var value bool
	if err := json.Unmarshal(raw, &value); err != nil {
		return false, true, usageError("plugin_config.%s.%s must be a boolean", providerID, key)
	}
	return value, true, nil
}

func validateOptionalDuration(
	providerConfig port.ProviderConfig,
	providerID, key string,
) error {
	value, present, err := decodeConfigString(providerConfig, providerID, key)
	if err != nil || !present {
		return err
	}
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return usageError("plugin_config.%s.%s must be a positive duration", providerID, key)
	}
	return nil
}

func validateOptionalPositiveInteger(
	providerConfig port.ProviderConfig,
	providerID, key string,
) error {
	raw, present := providerConfig[key]
	if !present {
		return nil
	}
	var value int64
	if err := json.Unmarshal(raw, &value); err != nil || value <= 0 {
		return usageError("plugin_config.%s.%s must be a positive integer", providerID, key)
	}
	return nil
}

func validateOptionalNonNegativeInteger(
	providerConfig port.ProviderConfig,
	providerID, key string,
) error {
	raw, present := providerConfig[key]
	if !present {
		return nil
	}
	var value int64
	if err := json.Unmarshal(raw, &value); err != nil || value < 0 {
		return usageError(
			"plugin_config.%s.%s must be a non-negative integer",
			providerID,
			key,
		)
	}
	return nil
}
