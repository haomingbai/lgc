package configuration

import (
	"encoding/json"
	"fmt"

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
	if invocation.CaptchaProviderSet {
		file.Plugins.Captcha = invocation.CaptchaProvider
	}
}

func applyCaptchaOverrides(file *File, invocation arguments.Invocation) error {
	commandOverrides := invocation.CaptchaCommandSet || invocation.CaptchaArgsSet
	multimodalOverrides := invocation.CaptchaEndpointSet ||
		invocation.CaptchaModelSet ||
		invocation.CaptchaAPIKeyEnvSet ||
		invocation.CaptchaThinkingSet
	if !commandOverrides && !multimodalOverrides {
		return nil
	}

	captchaProvider := file.Plugins.Captcha
	if commandOverrides && captchaProvider != CommandCaptchaProviderID {
		return usageError(
			"--captcha-command and --captcha-arg require CAPTCHA provider %q",
			CommandCaptchaProviderID,
		)
	}
	if multimodalOverrides && captchaProvider != DefaultCaptchaProviderID {
		return usageError(
			"--captcha-endpoint, --captcha-model, --captcha-api-key-env, and "+
				"--captcha-thinking require CAPTCHA provider %q",
			DefaultCaptchaProviderID,
		)
	}

	providerConfig := file.PluginConfig[captchaProvider]
	if providerConfig == nil {
		providerConfig = make(port.ProviderConfig)
	}
	if err := applyCommandCaptchaOverrides(providerConfig, invocation); err != nil {
		return err
	}
	if err := applyMultimodalCaptchaOverrides(providerConfig, invocation); err != nil {
		return err
	}
	if file.PluginConfig == nil {
		file.PluginConfig = make(map[string]port.ProviderConfig)
	}
	file.PluginConfig[captchaProvider] = providerConfig
	return nil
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

func applyMultimodalCaptchaOverrides(
	providerConfig port.ProviderConfig,
	invocation arguments.Invocation,
) error {
	if invocation.CaptchaEndpointSet {
		if err := setJSONField(providerConfig, "endpoint", invocation.CaptchaEndpoint); err != nil {
			return err
		}
	}
	if invocation.CaptchaModelSet {
		if err := setJSONField(providerConfig, "model", invocation.CaptchaModel); err != nil {
			return err
		}
	}
	if invocation.CaptchaAPIKeyEnvSet {
		if err := setJSONField(providerConfig, "api_key_ref", "env:"+invocation.CaptchaAPIKeyEnv); err != nil {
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
