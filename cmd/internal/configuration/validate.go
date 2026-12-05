package configuration

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

func validateFile(file File, catalog ProviderCatalog) error {
	if err := domain.ValidateProfile(file.Profile); err != nil {
		return domain.Wrap(domain.ErrUsage, "configuration", err)
	}
	if err := validateBaseURL(file.BaseURL); err != nil {
		return err
	}
	if file.CaptchaRetries < 0 {
		return usageError("captcha_retries must not be negative")
	}
	if err := validatePluginSelection(file.Plugins, catalog); err != nil {
		return err
	}
	return validatePluginConfigs(file, catalog)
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

func validatePluginSelection(selection PluginSelection, catalog ProviderCatalog) error {
	if selection.RecordUpdate != "" {
		// Pushed record updates are deferred; polling is the first-release
		// observation path. Fail closed instead of silently ignoring a
		// configuration the user believes is active.
		return usageError(
			"plugins.record_update is not available in this build; leave it empty to use polling",
		)
	}
	if catalog == nil {
		return nil
	}
	if selection.Captcha != "" && !catalog.HasProvider(port.ProviderCaptcha, selection.Captcha) {
		return usageError("plugins.captcha selects unknown provider %q", selection.Captcha)
	}
	if selection.SessionStore != "" && !catalog.HasProvider(port.ProviderSessionStore, selection.SessionStore) {
		return usageError("plugins.session_store selects unknown provider %q", selection.SessionStore)
	}
	if selection.ProblemLoader != "" && !catalog.HasProvider(port.ProviderProblemLoader, selection.ProblemLoader) {
		return usageError("plugins.problem_loader selects unknown provider %q", selection.ProblemLoader)
	}
	return nil
}

func validatePluginConfigs(file File, catalog ProviderCatalog) error {
	if catalog == nil {
		return nil
	}
	for providerID := range file.PluginConfig {
		if !catalog.KnownProvider(providerID) {
			return usageError("plugin_config contains unknown provider %q", providerID)
		}
	}
	for _, providerID := range []string{
		file.Plugins.Captcha,
		file.Plugins.SessionStore,
		file.Plugins.ProblemLoader,
	} {
		if providerID == "" {
			continue
		}
		if err := catalog.ValidateConfig(providerID, file.PluginConfig[providerID]); err != nil {
			return domain.Wrap(
				domain.ErrUsage,
				fmt.Sprintf("configuration plugin_config.%s", providerID),
				err,
			)
		}
	}
	return nil
}
