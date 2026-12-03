package arguments

import (
	"flag"
	"io"
	"regexp"
	"strings"
	"time"
)

// commandValueFlags lists every flag that consumes a following value. It is
// used only to locate the command token when global options precede it.
var commandValueFlags = map[string]bool{
	"config":              true,
	"profile":             true,
	"request-timeout":     true,
	"judge-timeout":       true,
	"poll-interval":       true,
	"captcha-provider":    true,
	"captcha-retries":     true,
	"captcha-command":     true,
	"captcha-arg":         true,
	"captcha-endpoint":    true,
	"captcha-model":       true,
	"captcha-api-key-env": true,
	"account":             true,
	"password-env":        true,
	"problem":             true,
	"lang":                true,
	"source":              true,
	"code":                true,
}

var environmentNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// stringList accumulates a repeatable flag value.
type stringList []string

// String implements flag.Value.
func (values *stringList) String() string {
	if values == nil {
		return ""
	}
	return strings.Join(*values, ",")
}

// Set implements flag.Value.
func (values *stringList) Set(value string) error {
	*values = append(*values, value)
	return nil
}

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
	captchaArgs      stringList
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
func newCommandFlagSet(command Command) (*flag.FlagSet, *commandFlags, error) {
	values := &commandFlags{}
	flagSet := flag.NewFlagSet(string(command), flag.ContinueOnError)
	flagSet.SetOutput(io.Discard)
	addCommonFlags(flagSet, values)

	switch command {
	case CommandLogin:
		flagSet.StringVar(&values.account, "account", "", "account name (default from configuration)")
		flagSet.StringVar(&values.passwordEnv, "password-env", "", "environment variable holding the password (default LGC_PASSWORD)")
		flagSet.BoolVar(&values.passwordStdin, "password-stdin", false, "read the password from standard input")
	case CommandLogout:
		// Logout has no command-specific options.
	case CommandSubmit:
		flagSet.StringVar(&values.problem, "problem", "", "problem ID (alternative to the positional argument)")
		flagSet.StringVar(&values.language, "lang", "", "language ID or name (default from configuration)")
		flagSet.StringVar(&values.sourcePath, "source", "", "read source code from a file")
		flagSet.StringVar(&values.sourceCode, "code", "", "source code supplied as a string")
		flagSet.BoolVar(&values.sourceStdin, "stdin", false, "read source code from standard input")
		flagSet.BoolVar(&values.requestO2, "o2", false, "request O2 optimization")
		flagSet.BoolVar(&values.noWait, "no-wait", false, "do not wait for the judge result")
	case CommandProblem:
		flagSet.StringVar(&values.problem, "problem", "", "problem ID (alternative to the positional argument)")
		flagSet.BoolVar(&values.raw, "raw", false, "emit the problem document as JSON")
	case CommandConfig:
		flagSet.BoolVar(&values.force, "force", false, "overwrite an existing configuration file (config init)")
	case CommandConfigInit:
		flagSet.BoolVar(&values.force, "force", false, "overwrite an existing configuration file")
	case CommandConfigShow, CommandConfigPath, CommandHelp, CommandVersion:
		// These commands accept only common options.
	default:
		return nil, nil, usageError("unknown command %q", command)
	}

	return flagSet, values, nil
}

func addCommonFlags(flagSet *flag.FlagSet, values *commandFlags) {
	flagSet.StringVar(&values.configPath, "config", "", "path to the configuration file")
	flagSet.StringVar(&values.profile, "profile", "", "session profile name (default from configuration)")
	flagSet.BoolVar(&values.jsonOutput, "json", false, "emit a machine-readable JSON result")
	flagSet.DurationVar(&values.requestTimeout, "request-timeout", 0, "bound for one HTTP request (default from configuration)")
	flagSet.DurationVar(&values.judgeTimeout, "judge-timeout", 0, "bound for judge observation (default from configuration)")
	flagSet.DurationVar(&values.pollInterval, "poll-interval", 0, "initial judge-record poll interval (default from configuration)")
	flagSet.StringVar(&values.captchaProvider, "captcha-provider", "", "CAPTCHA provider ID (default from configuration)")
	flagSet.IntVar(&values.captchaRetries, "captcha-retries", 0, "CAPTCHA retry bound (default from configuration)")
	flagSet.StringVar(&values.captchaCommand, "captcha-command", "", "executable for the command CAPTCHA provider")
	flagSet.Var(&values.captchaArgs, "captcha-arg", "argument for the command CAPTCHA provider (repeatable; exactly one {image} placeholder)")
	flagSet.StringVar(&values.captchaEndpoint, "captcha-endpoint", "", "endpoint URL for the multimodal CAPTCHA provider")
	flagSet.StringVar(&values.captchaModel, "captcha-model", "", "model name for the multimodal CAPTCHA provider")
	flagSet.StringVar(&values.captchaAPIKeyEnv, "captcha-api-key-env", "", "environment variable holding the multimodal API key")
	flagSet.BoolVar(&values.captchaThinking, "captcha-thinking", false, "enable model thinking for the multimodal CAPTCHA provider")
	flagSet.BoolVar(&values.help, "help", false, "show help")
	flagSet.BoolVar(&values.help, "h", false, "show help")
}

// splitCommand locates the first non-flag token and returns it with the
// remaining arguments. Global value flags that precede the command are
// skipped so that options may be supplied before or after it.
func splitCommand(args []string) (string, []string) {
	for index := 0; index < len(args); index++ {
		argument := args[index]
		if argument == "--" {
			if index+1 < len(args) {
				return args[index+1], joinArguments(args[:index], args[index+2:])
			}
			return "", args[:index]
		}
		if argument == "" || argument == "-" || !strings.HasPrefix(argument, "-") {
			return argument, joinArguments(args[:index], args[index+1:])
		}
		name := strings.TrimLeft(argument, "-")
		if equals := strings.IndexByte(name, '='); equals >= 0 {
			name = name[:equals]
			continue
		}
		if commandValueFlags[name] {
			index++
		}
	}
	return "", args
}

func joinArguments(first, second []string) []string {
	joined := make([]string, 0, len(first)+len(second))
	joined = append(joined, first...)
	joined = append(joined, second...)
	return joined
}

// reorderArgs separates flags from positional operands so that options may
// appear before or after a positional problem ID.
func reorderArgs(flagSet *flag.FlagSet, args []string) ([]string, []string) {
	var flags []string
	var positionals []string
	for index := 0; index < len(args); index++ {
		argument := args[index]
		if argument == "--" {
			positionals = append(positionals, args[index+1:]...)
			return flags, positionals
		}
		if argument == "" || argument == "-" || !strings.HasPrefix(argument, "-") {
			positionals = append(positionals, argument)
			continue
		}
		name := strings.TrimLeft(argument, "-")
		if equals := strings.IndexByte(name, '='); equals >= 0 {
			flags = append(flags, argument)
			continue
		}
		flags = append(flags, argument)
		if flagTakesValue(flagSet, name) && index+1 < len(args) {
			index++
			flags = append(flags, args[index])
		}
	}
	return flags, positionals
}

func flagTakesValue(flagSet *flag.FlagSet, name string) bool {
	defined := flagSet.Lookup(name)
	if defined == nil {
		return false
	}
	if boolean, ok := defined.Value.(interface{ IsBoolFlag() bool }); ok && boolean.IsBoolFlag() {
		return false
	}
	return true
}

func setFlagNames(flagSet *flag.FlagSet) map[string]bool {
	set := make(map[string]bool)
	flagSet.Visit(func(flagValue *flag.Flag) {
		set[flagValue.Name] = true
	})
	return set
}

func hasHelpFlag(args []string) bool {
	for _, argument := range args {
		if argument == "--" {
			break
		}
		if !strings.HasPrefix(argument, "-") || argument == "-" {
			continue
		}
		name := strings.TrimLeft(argument, "-")
		value := "true"
		if equals := strings.IndexByte(name, '='); equals >= 0 {
			value = name[equals+1:]
			name = name[:equals]
		}
		if (name == "help" || name == "h") && value != "false" {
			return true
		}
	}
	return false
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
