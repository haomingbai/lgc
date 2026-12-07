package arguments

import (
	"regexp"
	"strings"

	"github.com/haomingbai/lgc/lib/domain"
)

var environmentNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func applyCommonFlags(invocation *Invocation, values *commandFlags, set map[string]bool) error {
	if err := applyCoreCommonFlags(invocation, values, set); err != nil {
		return err
	}
	if err := applyTimeoutFlags(invocation, values, set); err != nil {
		return err
	}
	return applyCaptchaCommonFlags(invocation, values, set)
}

func applyCoreCommonFlags(invocation *Invocation, values *commandFlags, set map[string]bool) error {
	if set["config"] {
		if strings.TrimSpace(values.configPath) == "" {
			return usageError("--config requires a non-empty path")
		}
		invocation.ConfigPath = values.configPath
		invocation.ConfigPathSet = true
	}
	if set["profile"] {
		if strings.TrimSpace(values.profile) == "" {
			return usageError("--profile requires a non-empty name")
		}
		invocation.Profile = values.profile
		invocation.ProfileSet = true
	}
	if values.jsonOutput {
		invocation.OutputMode = OutputJSON
	}
	return nil
}

func applyTimeoutFlags(invocation *Invocation, values *commandFlags, set map[string]bool) error {
	if set["request-timeout"] {
		if values.requestTimeout <= 0 {
			return usageError("--request-timeout must be positive")
		}
		invocation.RequestTimeout = values.requestTimeout
		invocation.RequestTimeoutSet = true
	}
	if set["judge-timeout"] {
		if values.judgeTimeout <= 0 {
			return usageError("--judge-timeout must be positive")
		}
		invocation.JudgeTimeout = values.judgeTimeout
		invocation.JudgeTimeoutSet = true
	}
	if set["poll-interval"] {
		if values.pollInterval <= 0 {
			return usageError("--poll-interval must be positive")
		}
		invocation.PollInterval = values.pollInterval
		invocation.PollIntervalSet = true
	}
	return nil
}

func applyCaptchaCommonFlags(
	invocation *Invocation,
	values *commandFlags,
	set map[string]bool,
) error {
	if set["captcha-provider"] {
		if strings.TrimSpace(values.captchaProvider) == "" {
			return usageError("--captcha-provider requires a non-empty provider ID")
		}
		invocation.CaptchaProvider = values.captchaProvider
		invocation.CaptchaProviderSet = true
	}
	if set["captcha-strategy"] {
		if strings.TrimSpace(values.captchaStrategy) == "" {
			return usageError("--captcha-strategy requires single or round_robin")
		}
		invocation.CaptchaStrategy = strings.TrimSpace(values.captchaStrategy)
		invocation.CaptchaStrategySet = true
	}
	if set["captcha-providers"] {
		var providers []string
		for _, item := range values.captchaProviders {
			for _, part := range strings.Split(item, ",") {
				trimmed := strings.TrimSpace(part)
				if trimmed != "" {
					providers = append(providers, trimmed)
				}
			}
		}
		if len(providers) == 0 {
			return usageError("--captcha-providers requires at least one non-empty provider ID")
		}
		invocation.CaptchaProviders = providers
		invocation.CaptchaProvidersSet = true
	}
	if set["captcha-retries"] {
		if values.captchaRetries < 0 {
			return usageError("--captcha-retries must not be negative")
		}
		invocation.CaptchaRetries = values.captchaRetries
		invocation.CaptchaRetriesSet = true
	}
	if set["captcha-command"] {
		if strings.TrimSpace(values.captchaCommand) == "" {
			return usageError("--captcha-command requires a non-empty executable")
		}
		invocation.CaptchaCommand = values.captchaCommand
		invocation.CaptchaCommandSet = true
	}
	if set["captcha-arg"] {
		invocation.CaptchaArgs = append([]string(nil), values.captchaArgs...)
		invocation.CaptchaArgsSet = true
	}
	if err := applyOCRCaptchaFlags(invocation, values, set); err != nil {
		return err
	}
	return applyMultimodalCaptchaFlags(invocation, values, set)
}

func applyOCRCaptchaFlags(
	invocation *Invocation,
	values *commandFlags,
	set map[string]bool,
) error {
	if set["captcha-ocr-base-url"] {
		if strings.TrimSpace(values.captchaOCRBaseURL) == "" {
			return usageError("--captcha-ocr-base-url requires a non-empty URL")
		}
		invocation.CaptchaOCRBaseURL = values.captchaOCRBaseURL
		invocation.CaptchaOCRBaseURLSet = true
	}
	if set["captcha-ocr-api"] {
		if strings.TrimSpace(values.captchaOCRAPI) == "" {
			return usageError("--captcha-ocr-api requires a non-empty API backend")
		}
		invocation.CaptchaOCRAPI = values.captchaOCRAPI
		invocation.CaptchaOCRAPISet = true
	}
	if set["captcha-ocr-purpose"] {
		if strings.TrimSpace(values.captchaOCRPurpose) == "" {
			return usageError("--captcha-ocr-purpose requires a non-empty purpose")
		}
		invocation.CaptchaOCRPurpose = values.captchaOCRPurpose
		invocation.CaptchaOCRPurposeSet = true
	}
	if set["captcha-ocr-api-key-env"] {
		if !environmentNamePattern.MatchString(values.captchaOCRAPIKeyEnv) {
			return usageError("--captcha-ocr-api-key-env requires a valid environment variable name")
		}
		invocation.CaptchaOCRAPIKeyEnv = values.captchaOCRAPIKeyEnv
		invocation.CaptchaOCRAPIKeyEnvSet = true
	}
	if set["captcha-ocr-retries"] {
		if values.captchaOCRRetries < 0 {
			return usageError("--captcha-ocr-retries must not be negative")
		}
		invocation.CaptchaOCRRetries = values.captchaOCRRetries
		invocation.CaptchaOCRRetriesSet = true
	}
	return nil
}

func applyMultimodalCaptchaFlags(
	invocation *Invocation,
	values *commandFlags,
	set map[string]bool,
) error {
	if set["captcha-endpoint"] {
		if strings.TrimSpace(values.captchaEndpoint) == "" {
			return usageError("--captcha-endpoint requires a non-empty URL")
		}
		invocation.CaptchaEndpoint = values.captchaEndpoint
		invocation.CaptchaEndpointSet = true
	}
	if set["captcha-multimodal-base-url"] {
		if strings.TrimSpace(values.captchaMultimodalBaseURL) == "" {
			return usageError("--captcha-multimodal-base-url requires a non-empty URL")
		}
		invocation.CaptchaMultimodalBaseURL = values.captchaMultimodalBaseURL
		invocation.CaptchaMultimodalBaseURLSet = true
	}
	if set["captcha-multimodal-api"] {
		if strings.TrimSpace(values.captchaMultimodalAPI) == "" {
			return usageError("--captcha-multimodal-api requires a non-empty API protocol")
		}
		invocation.CaptchaMultimodalAPI = values.captchaMultimodalAPI
		invocation.CaptchaMultimodalAPISet = true
	}
	if set["captcha-model"] {
		if strings.TrimSpace(values.captchaModel) == "" {
			return usageError("--captcha-model requires a non-empty model name")
		}
		invocation.CaptchaModel = values.captchaModel
		invocation.CaptchaModelSet = true
	}
	if set["captcha-multimodal-model"] {
		if strings.TrimSpace(values.captchaMultimodalModel) == "" {
			return usageError("--captcha-multimodal-model requires a non-empty model name")
		}
		invocation.CaptchaModel = values.captchaMultimodalModel
		invocation.CaptchaModelSet = true
	}
	if set["captcha-api-key-env"] {
		if !environmentNamePattern.MatchString(values.captchaAPIKeyEnv) {
			return usageError("--captcha-api-key-env requires a valid environment variable name")
		}
		invocation.CaptchaAPIKeyEnv = values.captchaAPIKeyEnv
		invocation.CaptchaAPIKeyEnvSet = true
	}
	if set["captcha-multimodal-api-key-env"] {
		if !environmentNamePattern.MatchString(values.captchaMultimodalAPIKeyEnv) {
			return usageError("--captcha-multimodal-api-key-env requires a valid environment variable name")
		}
		invocation.CaptchaAPIKeyEnv = values.captchaMultimodalAPIKeyEnv
		invocation.CaptchaAPIKeyEnvSet = true
	}
	if set["captcha-thinking"] {
		invocation.CaptchaThinking = values.captchaThinking
		invocation.CaptchaThinkingSet = true
	}
	if set["captcha-multimodal-thinking"] {
		invocation.CaptchaThinking = values.captchaMultimodalThinking
		invocation.CaptchaThinkingSet = true
	}
	if set["captcha-multimodal-retries"] {
		if values.captchaMultimodalRetries < 0 {
			return usageError("--captcha-multimodal-retries must not be negative")
		}
		invocation.CaptchaMultimodalRetries = values.captchaMultimodalRetries
		invocation.CaptchaMultimodalRetriesSet = true
	}
	return nil
}

func applyCommandFlags(
	invocation *Invocation,
	command Command,
	values *commandFlags,
	set map[string]bool,
	positionals []string,
) error {
	invocation.Command = command

	switch command {
	case CommandLogin:
		return applyLoginFlags(invocation, values, set, positionals)
	case CommandSubmit:
		return applySubmitFlags(invocation, values, set, positionals)
	case CommandProblem:
		return applyProblemFlags(invocation, values, set, positionals)
	case CommandLogout, CommandVersion, CommandConfigInit, CommandConfigShow, CommandConfigPath:
		if len(positionals) != 0 {
			return usageError(
				"%s does not accept positional arguments: %s",
				command,
				strings.Join(positionals, " "),
			)
		}
		return nil
	default:
		return invalidCommandError(command)
	}
}

func applyLoginFlags(
	invocation *Invocation,
	values *commandFlags,
	set map[string]bool,
	positionals []string,
) error {
	if len(positionals) != 0 {
		return usageError(
			"login does not accept positional arguments: %s",
			strings.Join(positionals, " "),
		)
	}
	if set["account"] {
		if strings.TrimSpace(values.account) == "" {
			return usageError("--account requires a non-empty account name")
		}
		invocation.Account = values.account
		invocation.AccountSet = true
	}
	if set["password-env"] {
		if !environmentNamePattern.MatchString(values.passwordEnv) {
			return usageError("--password-env requires a valid environment variable name")
		}
		invocation.PasswordEnv = values.passwordEnv
		invocation.PasswordEnvSet = true
	}
	if set["password-stdin"] {
		invocation.PasswordStdin = values.passwordStdin
		invocation.PasswordStdinSet = true
	}
	if invocation.PasswordStdin && invocation.PasswordEnvSet {
		return usageError("--password-env and --password-stdin cannot be used together")
	}
	return nil
}

func applySubmitFlags(
	invocation *Invocation,
	values *commandFlags,
	set map[string]bool,
	positionals []string,
) error {
	if err := applyProblemID(invocation, CommandSubmit, values, set, positionals); err != nil {
		return err
	}
	if set["lang"] {
		if strings.TrimSpace(values.language) == "" {
			return usageError("--lang requires a non-empty language ID or name")
		}
		invocation.Language = values.language
		invocation.LanguageSet = true
	}
	if err := applySourceFlags(invocation, values, set); err != nil {
		return err
	}
	if set["o2"] {
		invocation.RequestO2 = values.requestO2
		invocation.RequestO2Set = true
	}
	if set["no-wait"] {
		invocation.Wait = !values.noWait
		invocation.WaitSet = true
	}
	return nil
}

func applySourceFlags(invocation *Invocation, values *commandFlags, set map[string]bool) error {
	sources := 0
	if set["source"] {
		if strings.TrimSpace(values.sourcePath) == "" {
			return usageError("--source requires a non-empty file path")
		}
		invocation.SourcePath = values.sourcePath
		invocation.SourcePathSet = true
		sources++
	}
	if set["code"] {
		invocation.SourceCode = values.sourceCode
		invocation.SourceCodeSet = true
		sources++
	}
	if set["stdin"] {
		invocation.SourceStdin = values.sourceStdin
		invocation.SourceStdinSet = true
		if values.sourceStdin {
			sources++
		}
	}
	switch {
	case sources == 0:
		return usageError("submit requires exactly one of --source, --code, or --stdin")
	case sources > 1:
		return usageError("--source, --code, and --stdin cannot be used together")
	default:
		return nil
	}
}

func applyProblemFlags(
	invocation *Invocation,
	values *commandFlags,
	set map[string]bool,
	positionals []string,
) error {
	if err := applyProblemID(invocation, CommandProblem, values, set, positionals); err != nil {
		return err
	}
	if set["raw"] {
		invocation.RawProblem = values.raw
		invocation.RawProblemSet = true
	}
	return nil
}

func applyProblemID(
	invocation *Invocation,
	command Command,
	values *commandFlags,
	set map[string]bool,
	positionals []string,
) error {
	if set["problem"] {
		if len(positionals) != 0 {
			return usageError("the problem ID is given both positionally and with --problem")
		}
		invocation.ProblemID = values.problem
		invocation.ProblemIDSet = true
	} else if len(positionals) > 1 {
		return usageError("%s accepts one positional problem ID, got %d", command, len(positionals))
	} else if len(positionals) == 1 {
		invocation.ProblemID = positionals[0]
		invocation.ProblemIDSet = true
	}
	if !invocation.ProblemIDSet {
		return usageError("%s requires a problem ID: pass it positionally or with --problem", command)
	}
	if err := domain.ValidateProblemID(invocation.ProblemID); err != nil {
		return domain.Wrap(domain.ErrUsage, "arguments", err)
	}
	return nil
}

func applyConfigCommand(
	invocation *Invocation,
	values *commandFlags,
	set map[string]bool,
	positionals []string,
) error {
	if len(positionals) == 0 {
		return usageError("config requires a subcommand: init, show, or path")
	}
	if len(positionals) > 1 {
		return usageError("config accepts one subcommand, got %d", len(positionals))
	}
	subcommand, ok := configSubcommand(positionals[0])
	if !ok {
		return usageError("unknown config subcommand %q; expected init, show, or path", positionals[0])
	}
	invocation.Command = subcommand
	if set["force"] {
		invocation.ConfigForce = values.force
	}
	if invocation.ConfigForce && subcommand != CommandConfigInit {
		return usageError("--force is only valid with %q", "lgc config init")
	}
	return nil
}
