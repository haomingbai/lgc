package arguments

import (
	"regexp"
	"strings"
)

var environmentNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func applyCommonFlags(invocation *Invocation, values *commandFlags, set map[string]bool) error {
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
	if set["captcha-provider"] {
		if strings.TrimSpace(values.captchaProvider) == "" {
			return usageError("--captcha-provider requires a non-empty provider ID")
		}
		invocation.CaptchaProvider = values.captchaProvider
		invocation.CaptchaProviderSet = true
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
	if set["captcha-endpoint"] {
		if strings.TrimSpace(values.captchaEndpoint) == "" {
			return usageError("--captcha-endpoint requires a non-empty URL")
		}
		invocation.CaptchaEndpoint = values.captchaEndpoint
		invocation.CaptchaEndpointSet = true
	}
	if set["captcha-model"] {
		if strings.TrimSpace(values.captchaModel) == "" {
			return usageError("--captcha-model requires a non-empty model name")
		}
		invocation.CaptchaModel = values.captchaModel
		invocation.CaptchaModelSet = true
	}
	if set["captcha-api-key-env"] {
		if !environmentNamePattern.MatchString(values.captchaAPIKeyEnv) {
			return usageError("--captcha-api-key-env requires a valid environment variable name")
		}
		invocation.CaptchaAPIKeyEnv = values.captchaAPIKeyEnv
		invocation.CaptchaAPIKeyEnvSet = true
	}
	if set["captcha-thinking"] {
		invocation.CaptchaThinking = values.captchaThinking
		invocation.CaptchaThinkingSet = true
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
		if len(positionals) != 0 {
			return usageError("login does not accept positional arguments: %s", strings.Join(positionals, " "))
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
	case CommandLogout:
		if len(positionals) != 0 {
			return usageError("logout does not accept positional arguments: %s", strings.Join(positionals, " "))
		}
	case CommandSubmit:
		if set["problem"] {
			if len(positionals) != 0 {
				return usageError("the problem ID is given both positionally and with --problem")
			}
			invocation.ProblemID = values.problem
			invocation.ProblemIDSet = true
		} else if len(positionals) > 1 {
			return usageError("submit accepts one positional problem ID, got %d", len(positionals))
		} else if len(positionals) == 1 {
			invocation.ProblemID = positionals[0]
			invocation.ProblemIDSet = true
		}
		if !invocation.ProblemIDSet {
			return usageError("submit requires a problem ID: pass it positionally or with --problem")
		}
		if err := validateProblemID(invocation.ProblemID); err != nil {
			return err
		}
		if set["lang"] {
			if strings.TrimSpace(values.language) == "" {
				return usageError("--lang requires a non-empty language ID or name")
			}
			invocation.Language = values.language
			invocation.LanguageSet = true
		}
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
		}
		if set["o2"] {
			invocation.RequestO2 = values.requestO2
			invocation.RequestO2Set = true
		}
		if set["no-wait"] {
			invocation.Wait = !values.noWait
			invocation.WaitSet = true
		}
	case CommandProblem:
		if set["problem"] {
			if len(positionals) != 0 {
				return usageError("the problem ID is given both positionally and with --problem")
			}
			invocation.ProblemID = values.problem
			invocation.ProblemIDSet = true
		} else if len(positionals) > 1 {
			return usageError("problem accepts one positional problem ID, got %d", len(positionals))
		} else if len(positionals) == 1 {
			invocation.ProblemID = positionals[0]
			invocation.ProblemIDSet = true
		}
		if !invocation.ProblemIDSet {
			return usageError("problem requires a problem ID: pass it positionally or with --problem")
		}
		if err := validateProblemID(invocation.ProblemID); err != nil {
			return err
		}
		if set["raw"] {
			invocation.RawProblem = values.raw
			invocation.RawProblemSet = true
		}
	case CommandVersion, CommandConfigInit, CommandConfigShow, CommandConfigPath:
		if len(positionals) != 0 {
			return usageError("%s does not accept positional arguments: %s", command, strings.Join(positionals, " "))
		}
	case CommandHelp:
		// Help is handled before this function.
		return invalidCommandError(command)
	default:
		return invalidCommandError(command)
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

func validateProblemID(problemID string) error {
	if problemID == "" {
		return usageError("problem ID must not be empty")
	}
	if strings.TrimSpace(problemID) != problemID {
		return usageError("problem ID must not contain surrounding whitespace")
	}
	for _, character := range problemID {
		switch {
		case character >= 'A' && character <= 'Z':
		case character >= 'a' && character <= 'z':
		case character >= '0' && character <= '9':
		case character == '_', character == '-', character == '.':
		default:
			return usageError("problem ID %q contains an invalid character", problemID)
		}
	}
	return nil
}
