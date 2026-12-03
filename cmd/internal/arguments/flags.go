package arguments

import (
	"io"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/spf13/pflag"
)

var environmentNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// commandFlags contains one command line's parsed flag values.
type commandFlags struct {
	configPath     string
	profile        string
	jsonOutput     bool
	requestTimeout time.Duration
	judgeTimeout   time.Duration
	pollInterval   time.Duration

	captchaProvider  string
	captchaRetries   int
	captchaCommand   string
	captchaArgs      []string
	captchaEndpoint  string
	captchaModel     string
	captchaAPIKeyEnv string
	captchaThinking  bool

	help bool

	account       string
	passwordEnv   string
	passwordStdin bool

	problem     string
	language    string
	sourcePath  string
	sourceCode  string
	sourceStdin bool
	requestO2   bool
	noWait      bool

	raw bool

	force bool
}

// newCommandFlagSet builds the flag set for one command. Common flags are
// accepted by every command; command-specific flags are added by command.
//
// Options use the GNU style: long options carry two leading hyphens and short
// options are single letters.
func newCommandFlagSet(command Command) (*pflag.FlagSet, *commandFlags, error) {
	values := &commandFlags{}
	flagSet := pflag.NewFlagSet(string(command), pflag.ContinueOnError)
	flagSet.SetOutput(io.Discard)
	addCommonFlags(flagSet, values)

	switch command {
	case CommandLogin:
		addLoginFlags(flagSet, values)
	case CommandLogout:
		// Logout has no command-specific options.
	case CommandSubmit:
		addProblemIDFlag(flagSet, values)
		addSubmitFlags(flagSet, values)
	case CommandProblem:
		addProblemIDFlag(flagSet, values)
		addProblemFlags(flagSet, values)
	case CommandConfig, CommandConfigInit:
		addForceFlag(flagSet, values)
	case CommandConfigShow, CommandConfigPath, CommandHelp, CommandVersion:
		// These commands accept only common options.
	default:
		return nil, nil, usageError("unknown command %q", command)
	}

	return flagSet, values, nil
}

// newParserFlagSet builds the union of every command's flags. The complete
// argument list is parsed with this set so that options may appear before or
// after the command token; the selected command then decides which of the
// parsed options are valid.
func newParserFlagSet() (*pflag.FlagSet, *commandFlags) {
	values := &commandFlags{}
	flagSet := pflag.NewFlagSet("lgc", pflag.ContinueOnError)
	flagSet.SetOutput(io.Discard)
	addCommonFlags(flagSet, values)
	addLoginFlags(flagSet, values)
	addProblemIDFlag(flagSet, values)
	addSubmitFlags(flagSet, values)
	addProblemFlags(flagSet, values)
	addForceFlag(flagSet, values)
	return flagSet, values
}

func addCommonFlags(flagSet *pflag.FlagSet, values *commandFlags) {
	flagSet.StringVarP(&values.configPath, "config", "c", "", "path to the configuration file")
	flagSet.StringVarP(&values.profile, "profile", "", "", "session profile name (default from configuration)")
	flagSet.BoolVarP(&values.jsonOutput, "json", "j", false, "emit a machine-readable JSON result")
	flagSet.DurationVarP(&values.requestTimeout, "request-timeout", "", 0, "bound for one HTTP request (default from configuration)")
	flagSet.DurationVarP(&values.judgeTimeout, "judge-timeout", "", 0, "bound for judge observation (default from configuration)")
	flagSet.DurationVarP(&values.pollInterval, "poll-interval", "", 0, "initial judge-record poll interval (default from configuration)")
	flagSet.StringVarP(&values.captchaProvider, "captcha-provider", "", "", "CAPTCHA provider ID (default from configuration)")
	flagSet.IntVarP(&values.captchaRetries, "captcha-retries", "", 0, "CAPTCHA retry bound (default from configuration)")
	flagSet.StringVarP(&values.captchaCommand, "captcha-command", "", "", "executable for the command CAPTCHA provider")
	flagSet.StringArrayVarP(&values.captchaArgs, "captcha-arg", "", nil, "argument for the command CAPTCHA provider (repeatable; exactly one {image} placeholder)")
	flagSet.StringVarP(&values.captchaEndpoint, "captcha-endpoint", "", "", "endpoint URL for the multimodal CAPTCHA provider")
	flagSet.StringVarP(&values.captchaModel, "captcha-model", "", "", "model name for the multimodal CAPTCHA provider")
	flagSet.StringVarP(&values.captchaAPIKeyEnv, "captcha-api-key-env", "", "", "environment variable holding the multimodal API key")
	flagSet.BoolVarP(&values.captchaThinking, "captcha-thinking", "", false, "enable model thinking for the multimodal CAPTCHA provider")
	flagSet.BoolVarP(&values.help, "help", "h", false, "show help")
}

func addLoginFlags(flagSet *pflag.FlagSet, values *commandFlags) {
	flagSet.StringVarP(&values.account, "account", "a", "", "account name (default from configuration)")
	flagSet.StringVarP(&values.passwordEnv, "password-env", "", "", "environment variable holding the password (default LGC_PASSWORD)")
	flagSet.BoolVarP(&values.passwordStdin, "password-stdin", "", false, "read the password from standard input")
}

func addProblemIDFlag(flagSet *pflag.FlagSet, values *commandFlags) {
	flagSet.StringVarP(&values.problem, "problem", "p", "", "problem ID (alternative to the positional argument)")
}

func addSubmitFlags(flagSet *pflag.FlagSet, values *commandFlags) {
	flagSet.StringVarP(&values.language, "lang", "l", "", "language ID or name (default from configuration)")
	flagSet.StringVarP(&values.sourcePath, "source", "s", "", "read source code from a file")
	flagSet.StringVarP(&values.sourceCode, "code", "", "", "source code supplied as a string")
	flagSet.BoolVarP(&values.sourceStdin, "stdin", "", false, "read source code from standard input")
	flagSet.BoolVarP(&values.requestO2, "o2", "o", false, "request O2 optimization")
	flagSet.BoolVarP(&values.noWait, "no-wait", "n", false, "do not wait for the judge result")
}

func addProblemFlags(flagSet *pflag.FlagSet, values *commandFlags) {
	flagSet.BoolVarP(&values.raw, "raw", "r", false, "emit the problem document as JSON")
}

func addForceFlag(flagSet *pflag.FlagSet, values *commandFlags) {
	flagSet.BoolVarP(&values.force, "force", "f", false, "overwrite an existing configuration file")
}

// singleDashLongOption reports a single-hyphen token that spells a long
// option, such as "-json". pflag would otherwise read it as a shorthand
// cluster, so the reader rejects the token with an explicit hint. Tokens that
// are values of another option are skipped.
func singleDashLongOption(flagSet *pflag.FlagSet, args []string) string {
	for index := 0; index < len(args); index++ {
		argument := args[index]
		if argument == "--" {
			break
		}
		if len(argument) < 2 || argument[0] != '-' {
			continue
		}
		if strings.HasPrefix(argument, "--") {
			name := argument[2:]
			if strings.IndexByte(name, '=') >= 0 {
				continue
			}
			if flagTakesValue(flagSet.Lookup(name)) && index+1 < len(args) {
				index++
			}
			continue
		}
		body := argument[1:]
		name := body
		if equals := strings.IndexByte(name, '='); equals >= 0 {
			name = name[:equals]
		}
		if len(name) > 1 && flagSet.Lookup(name) != nil {
			return name
		}
		if shorthandTakesValue(flagSet, body) && index+1 < len(args) {
			index++
		}
	}
	return ""
}

func flagTakesValue(flagValue *pflag.Flag) bool {
	return flagValue != nil && flagValue.NoOptDefVal == ""
}

// shorthandTakesValue mirrors pflag's shorthand parsing to decide whether the
// next argument is consumed as a value.
func shorthandTakesValue(flagSet *pflag.FlagSet, shorthands string) bool {
	for len(shorthands) > 0 {
		flagValue := flagSet.ShorthandLookup(string(shorthands[0]))
		if flagValue == nil {
			return false
		}
		rest := shorthands[1:]
		if strings.HasPrefix(rest, "=") {
			return false
		}
		if flagValue.NoOptDefVal == "" {
			return len(rest) == 0
		}
		shorthands = rest
	}
	return false
}

// validateCommandFlags rejects flags that were parsed but do not belong to the
// selected command.
func validateCommandFlags(command Command, set map[string]bool) error {
	flagSet, _, err := newCommandFlagSet(command)
	if err != nil {
		return err
	}
	allowed := make(map[string]bool)
	flagSet.VisitAll(func(flagValue *pflag.Flag) {
		allowed[flagValue.Name] = true
	})
	var unknown []string
	for name := range set {
		if !allowed[name] {
			unknown = append(unknown, "--"+name)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return usageError("%s does not accept %s", command, strings.Join(unknown, ", "))
	}
	return nil
}

func setFlagNames(flagSet *pflag.FlagSet) map[string]bool {
	set := make(map[string]bool)
	flagSet.Visit(func(flagValue *pflag.Flag) {
		set[flagValue.Name] = true
	})
	return set
}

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

func invalidCommandError(command Command) error {
	return usageError("unsupported command %q", command)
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
