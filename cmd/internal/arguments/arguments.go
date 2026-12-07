// Package arguments owns process-argument interpretation for the LGC command.
package arguments

import (
	"fmt"
	"strings"
	"time"

	"github.com/haomingbai/lgc/lib/domain"
)

// Command is one supported command-line operation.
type Command string

const (
	CommandLogin      Command = "login"
	CommandLogout     Command = "logout"
	CommandSubmit     Command = "submit"
	CommandProblem    Command = "problem"
	CommandConfig     Command = "config"
	CommandConfigInit Command = "config init"
	CommandConfigShow Command = "config show"
	CommandConfigPath Command = "config path"
	CommandHelp       Command = "help"
	CommandVersion    Command = "version"
)

// OutputMode selects the structured or human-readable command presentation.
type OutputMode string

const (
	OutputText OutputMode = "text"
	OutputJSON OutputMode = "json"
)

// Invocation is the immutable result of argument interpretation.
//
// Every optional field that can also appear in configuration records whether
// the user supplied it explicitly. The configuration reader applies command
// line values over file values only for fields marked as set.
type Invocation struct {
	Command Command

	ConfigPath    string
	ConfigPathSet bool
	ConfigForce   bool

	OutputMode OutputMode

	// Common overrides.
	Profile           string
	ProfileSet        bool
	RequestTimeout    time.Duration
	RequestTimeoutSet bool
	JudgeTimeout      time.Duration
	JudgeTimeoutSet   bool
	PollInterval      time.Duration
	PollIntervalSet   bool

	// Login.
	Account          string
	AccountSet       bool
	PasswordEnv      string
	PasswordEnvSet   bool
	PasswordStdin    bool
	PasswordStdinSet bool

	// Submit.
	ProblemID      string
	ProblemIDSet   bool
	Language       string
	LanguageSet    bool
	SourcePath     string
	SourcePathSet  bool
	SourceCode     string
	SourceCodeSet  bool
	SourceStdin    bool
	SourceStdinSet bool
	RequestO2      bool
	RequestO2Set   bool
	Wait           bool
	WaitSet        bool

	// CAPTCHA overrides.
	CaptchaProvider             string
	CaptchaProviderSet          bool
	CaptchaStrategy             string
	CaptchaStrategySet          bool
	CaptchaProviders            []string
	CaptchaProvidersSet         bool
	CaptchaRetries              int
	CaptchaRetriesSet           bool
	CaptchaCommand              string
	CaptchaCommandSet           bool
	CaptchaArgs                 []string
	CaptchaArgsSet              bool
	CaptchaEndpoint             string
	CaptchaEndpointSet          bool
	CaptchaModel                string
	CaptchaModelSet             bool
	CaptchaAPIKey               string
	CaptchaAPIKeySet            bool
	CaptchaThinking             bool
	CaptchaThinkingSet          bool
	CaptchaOCRBaseURL           string
	CaptchaOCRBaseURLSet        bool
	CaptchaOCRAPI               string
	CaptchaOCRAPISet            bool
	CaptchaOCRPurpose           string
	CaptchaOCRPurposeSet        bool
	CaptchaOCRAPIKey            string
	CaptchaOCRAPIKeySet         bool
	CaptchaOCRRetries           int
	CaptchaOCRRetriesSet        bool
	CaptchaMultimodalBaseURL    string
	CaptchaMultimodalBaseURLSet bool
	CaptchaMultimodalAPI        string
	CaptchaMultimodalAPISet     bool
	CaptchaMultimodalAPIKey     string
	CaptchaMultimodalAPIKeySet  bool
	CaptchaMultimodalRetries    int
	CaptchaMultimodalRetriesSet bool

	// Problem output.
	RawProblem    bool
	RawProblemSet bool

	// HelpTopic selects the command whose help was requested. It is set only
	// for CommandHelp.
	HelpTopic Command
}

// Reader validates command grammar without performing I/O.
type Reader struct{}

// NewReader creates an argument reader.
func NewReader() *Reader {
	return &Reader{}
}

// Read converts raw process arguments into one invocation.
//
// Options follow the GNU convention: long options use a double hyphen and
// short options use a single letter. Options may precede or follow the
// command and its positional operands.
func (*Reader) Read(args []string) (Invocation, error) {
	invocation := Invocation{
		OutputMode: OutputText,
		Wait:       true,
	}

	flagSet, values := newParserFlagSet()
	if name := singleDashLongOption(flagSet, args); name != "" {
		return Invocation{}, usageError("option %q must be written as %q", "-"+name, "--"+name)
	}
	if err := flagSet.Parse(args); err != nil {
		return Invocation{}, usageError("%v", err)
	}
	set := setFlagNames(flagSet)
	positionals := flagSet.Args()

	if len(positionals) == 0 {
		if values.help {
			invocation.Command = CommandHelp
			return invocation, nil
		}
		return Invocation{}, usageError("no command specified; run %q for usage", "lgc help")
	}

	name := positionals[0]
	command, ok := resolveCommand(name)
	if !ok {
		return Invocation{}, usageError("unknown command %q; run %q for usage", name, "lgc help")
	}
	if err := validateCommandFlags(command, set); err != nil {
		return Invocation{}, err
	}

	topic := command
	if command == CommandConfig && len(positionals) > 1 {
		if subcommand, ok := configSubcommand(positionals[1]); ok {
			topic = subcommand
		}
	}
	if values.help {
		invocation.Command = CommandHelp
		if topic != CommandHelp {
			invocation.HelpTopic = topic
		}
		return invocation, nil
	}

	if err := applyCommonFlags(&invocation, values, set); err != nil {
		return Invocation{}, err
	}

	switch command {
	case CommandConfig:
		if err := applyConfigCommand(&invocation, values, set, positionals[1:]); err != nil {
			return Invocation{}, err
		}
	case CommandHelp:
		topic, err := resolveHelpTopic(positionals[1:])
		if err != nil {
			return Invocation{}, err
		}
		invocation.Command = CommandHelp
		invocation.HelpTopic = topic
	default:
		if err := applyCommandFlags(&invocation, command, values, set, positionals[1:]); err != nil {
			return Invocation{}, err
		}
	}

	return invocation, nil
}

func resolveCommand(name string) (Command, bool) {
	switch Command(name) {
	case CommandLogin, CommandLogout, CommandSubmit, CommandProblem,
		CommandConfig, CommandHelp, CommandVersion:
		return Command(name), true
	default:
		return "", false
	}
}

func configSubcommand(name string) (Command, bool) {
	switch name {
	case "init":
		return CommandConfigInit, true
	case "show":
		return CommandConfigShow, true
	case "path":
		return CommandConfigPath, true
	default:
		return "", false
	}
}

func resolveHelpTopic(positionals []string) (Command, error) {
	if len(positionals) == 0 {
		return "", nil
	}
	if positionals[0] == "config" {
		if len(positionals) == 1 {
			return CommandConfig, nil
		}
		if len(positionals) == 2 {
			if subcommand, ok := configSubcommand(positionals[1]); ok {
				return subcommand, nil
			}
		}
		return "", usageError("unknown help topic %q", strings.Join(positionals, " "))
	}
	if len(positionals) > 1 {
		return "", usageError("unknown help topic %q", strings.Join(positionals, " "))
	}
	command, ok := resolveCommand(positionals[0])
	if !ok {
		return "", usageError("unknown help topic %q", positionals[0])
	}
	return command, nil
}

// usageError wraps a safe message in the stable usage category.
func usageError(format string, args ...any) error {
	return domain.Wrap(domain.ErrUsage, "arguments", fmt.Errorf(format, args...))
}
