package configuration

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/haomingbai/lgc/cmd/internal/arguments"
	"github.com/haomingbai/lgc/lib/port"
)

func applyOverrides(file *File, invocation arguments.Invocation) error {
	applyGeneralOverrides(file, invocation)
	return applyCaptchaOverrides(file, invocation)
}

func applyGeneralOverrides(file *File, invocation arguments.Invocation) {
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
	if invocation.CaptchaStrategySet {
		file.CaptchaStrategy = invocation.CaptchaStrategy
	} else if invocation.CaptchaProviderSet {
		// An explicit --captcha-provider overrides a config-file round_robin
		// strategy unless --captcha-strategy was also supplied.
		file.CaptchaStrategy = CaptchaStrategySingle
	}
	if invocation.CaptchaProvidersSet {
		file.CaptchaProviders = append([]string(nil), invocation.CaptchaProviders...)
	}
	if invocation.CaptchaProviderSet {
		file.Plugins.Captcha = invocation.CaptchaProvider
	}
}

func applyCaptchaOverrides(file *File, invocation arguments.Invocation) error {
	commandOverrides := invocation.CaptchaCommandSet || invocation.CaptchaArgsSet
	ocrOverrides := invocation.CaptchaOCRBaseURLSet ||
		invocation.CaptchaOCRAPISet ||
		invocation.CaptchaOCRPurposeSet ||
		invocation.CaptchaOCRAPIKeySet ||
		invocation.CaptchaOCRRetriesSet
	multimodalOverrides := invocation.CaptchaMultimodalBaseURLSet ||
		invocation.CaptchaMultimodalAPISet ||
		invocation.CaptchaModelSet ||
		invocation.CaptchaMultimodalAPIKeySet ||
		invocation.CaptchaThinkingSet ||
		invocation.CaptchaMultimodalRetriesSet
	if !commandOverrides &&
		!invocation.CaptchaEndpointSet &&
		!invocation.CaptchaAPIKeySet &&
		!ocrOverrides &&
		!multimodalOverrides {
		return nil
	}

	captchaProvider := file.Plugins.Captcha
	isRoundRobin := strings.TrimSpace(file.CaptchaStrategy) == CaptchaStrategyRoundRobin
	if commandOverrides && !hasActiveCaptchaProvider(file, isRoundRobin, CommandCaptchaProviderID) {
		return usageError(
			"--captcha-command and --captcha-arg require CAPTCHA provider %q",
			CommandCaptchaProviderID,
		)
	}
	if invocation.CaptchaEndpointSet && (isRoundRobin || !isAPICaptchaProvider(captchaProvider)) {
		return usageError(
			"--captcha-endpoint requires single strategy with CAPTCHA provider %q or %q",
			DefaultCaptchaProviderID,
			MultimodalCaptchaProviderID,
		)
	}
	var apiKeyTargets []string
	if invocation.CaptchaAPIKeySet {
		var err error
		apiKeyTargets, err = resolveCaptchaAPIKeyTargets(file, isRoundRobin)
		if err != nil {
			return err
		}
	}
	if ocrOverrides && !isRoundRobin && captchaProvider != DefaultCaptchaProviderID {
		return usageError(
			"--captcha-ocr-* flags require CAPTCHA provider %q or round_robin strategy",
			DefaultCaptchaProviderID,
		)
	}
	if multimodalOverrides && !isRoundRobin && captchaProvider != MultimodalCaptchaProviderID {
		return usageError(
			"--captcha-model, --captcha-thinking, and --captcha-multimodal-* flags require CAPTCHA provider %q or round_robin strategy",
			MultimodalCaptchaProviderID,
		)
	}

	if file.PluginConfig == nil {
		file.PluginConfig = make(map[string]port.ProviderConfig)
	}
	if commandOverrides {
		cfg := ensureProviderConfig(file.PluginConfig, CommandCaptchaProviderID)
		if err := applyCommandCaptchaOverrides(cfg, invocation); err != nil {
			return err
		}
	}
	if invocation.CaptchaEndpointSet {
		cfg := ensureProviderConfig(file.PluginConfig, captchaProvider)
		if err := setJSONField(cfg, "endpoint", invocation.CaptchaEndpoint); err != nil {
			return err
		}
	}
	if invocation.CaptchaAPIKeySet {
		for _, providerID := range apiKeyTargets {
			cfg := ensureProviderConfig(file.PluginConfig, providerID)
			if err := setJSONField(cfg, "api_key", invocation.CaptchaAPIKey); err != nil {
				return err
			}
		}
	}
	if ocrOverrides {
		cfg := ensureProviderConfig(file.PluginConfig, DefaultCaptchaProviderID)
		if err := applyOCRCaptchaOverrides(cfg, invocation); err != nil {
			return err
		}
	}
	if multimodalOverrides {
		cfg := ensureProviderConfig(file.PluginConfig, MultimodalCaptchaProviderID)
		if err := applyMultimodalCaptchaOverrides(cfg, invocation); err != nil {
			return err
		}
	}
	return nil
}

func isAPICaptchaProvider(id string) bool {
	return id == DefaultCaptchaProviderID || id == MultimodalCaptchaProviderID
}

func hasActiveCaptchaProvider(file *File, isRoundRobin bool, target string) bool {
	if !isRoundRobin {
		return file.Plugins.Captcha == target
	}
	return slices.Contains(effectiveRoundRobinProviders(file), target)
}

func effectiveRoundRobinProviders(file *File) []string {
	if len(file.CaptchaProviders) == 0 {
		return []string{DefaultCaptchaProviderID, MultimodalCaptchaProviderID}
	}
	return file.CaptchaProviders
}

func resolveCaptchaAPIKeyTargets(file *File, isRoundRobin bool) ([]string, error) {
	if !isRoundRobin {
		if !isAPICaptchaProvider(file.Plugins.Captcha) {
			return nil, usageError(
				"--captcha-api-key requires CAPTCHA provider %q or %q",
				DefaultCaptchaProviderID,
				MultimodalCaptchaProviderID,
			)
		}
		return []string{file.Plugins.Captcha}, nil
	}

	providers := effectiveRoundRobinProviders(file)
	var targets []string
	seen := make(map[string]struct{}, len(providers))
	for _, providerID := range providers {
		if !isAPICaptchaProvider(providerID) {
			continue
		}
		if _, ok := seen[providerID]; ok {
			continue
		}
		seen[providerID] = struct{}{}
		targets = append(targets, providerID)
	}
	if len(targets) == 0 {
		return nil, usageError(
			"--captcha-api-key requires CAPTCHA provider %q or %q",
			DefaultCaptchaProviderID,
			MultimodalCaptchaProviderID,
		)
	}
	return targets, nil
}

func ensureProviderConfig(configs map[string]port.ProviderConfig, id string) port.ProviderConfig {
	cfg := configs[id]
	if cfg == nil {
		cfg = make(port.ProviderConfig)
		configs[id] = cfg
	}
	return cfg
}

func applyCommandCaptchaOverrides(
	providerConfig port.ProviderConfig,
	invocation arguments.Invocation,
) error {
	if invocation.CaptchaCommandSet {
		if err := setJSONField(providerConfig, "executable", invocation.CaptchaCommand); err != nil {
			return err
		}
	}
	if invocation.CaptchaArgsSet {
		if err := setJSONField(providerConfig, "args", invocation.CaptchaArgs); err != nil {
			return err
		}
	}
	return nil
}

func applyOCRCaptchaOverrides(
	providerConfig port.ProviderConfig,
	invocation arguments.Invocation,
) error {
	if invocation.CaptchaOCRBaseURLSet {
		if err := setJSONField(providerConfig, "base_url", invocation.CaptchaOCRBaseURL); err != nil {
			return err
		}
		delete(providerConfig, "endpoint")
	}
	if invocation.CaptchaOCRAPISet {
		if err := setJSONField(providerConfig, "api", invocation.CaptchaOCRAPI); err != nil {
			return err
		}
	}
	if invocation.CaptchaOCRPurposeSet {
		if err := setJSONField(providerConfig, "purpose", invocation.CaptchaOCRPurpose); err != nil {
			return err
		}
	}
	if invocation.CaptchaOCRAPIKeySet {
		if err := setJSONField(providerConfig, "api_key", invocation.CaptchaOCRAPIKey); err != nil {
			return err
		}
	}
	if invocation.CaptchaOCRRetriesSet {
		if err := setJSONField(providerConfig, "max_transport_retries", invocation.CaptchaOCRRetries); err != nil {
			return err
		}
	}
	return nil
}

func applyMultimodalCaptchaOverrides(
	providerConfig port.ProviderConfig,
	invocation arguments.Invocation,
) error {
	if invocation.CaptchaMultimodalBaseURLSet {
		if err := setJSONField(providerConfig, "base_url", invocation.CaptchaMultimodalBaseURL); err != nil {
			return err
		}
		delete(providerConfig, "endpoint")
	}
	if invocation.CaptchaMultimodalAPISet {
		if err := setJSONField(providerConfig, "api", invocation.CaptchaMultimodalAPI); err != nil {
			return err
		}
	}
	if invocation.CaptchaModelSet {
		if err := setJSONField(providerConfig, "model", invocation.CaptchaModel); err != nil {
			return err
		}
	}
	if invocation.CaptchaMultimodalAPIKeySet {
		if err := setJSONField(providerConfig, "api_key", invocation.CaptchaMultimodalAPIKey); err != nil {
			return err
		}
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
	if invocation.CaptchaMultimodalRetriesSet {
		if err := setJSONField(providerConfig, "max_transport_retries", invocation.CaptchaMultimodalRetries); err != nil {
			return err
		}
	}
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
