package arguments

import (
	"io"
	"time"

	"github.com/spf13/pflag"
)

// commandFlags contains one command line's parsed flag values.
type commandFlags struct {
	configPath     string
	profile        string
	jsonOutput     bool
	requestTimeout time.Duration
	judgeTimeout   time.Duration
	pollInterval   time.Duration

	captchaProvider            string
	captchaStrategy            string
	captchaProviders           []string
	captchaRetries             int
	captchaCommand             string
	captchaArgs                []string
	captchaEndpoint            string
	captchaModel               string
	captchaAPIKeyEnv           string
	captchaThinking            bool
	captchaOCRBaseURL          string
	captchaOCRAPI              string
	captchaOCRPurpose          string
	captchaOCRAPIKeyEnv        string
	captchaOCRRetries          int
	captchaMultimodalBaseURL   string
	captchaMultimodalAPI       string
	captchaMultimodalModel     string
	captchaMultimodalAPIKeyEnv string
	captchaMultimodalThinking  bool
	captchaMultimodalRetries   int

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
	flagSet.StringVarP(&values.captchaStrategy, "captcha-strategy", "", "", "CAPTCHA provider strategy: single or round_robin")
	flagSet.StringArrayVarP(&values.captchaProviders, "captcha-providers", "", nil, "CAPTCHA provider IDs for round_robin strategy (repeatable)")
	flagSet.IntVarP(&values.captchaRetries, "captcha-retries", "", 0, "CAPTCHA retry bound (default from configuration)")
	flagSet.StringVarP(&values.captchaCommand, "captcha-command", "", "", "executable for the command CAPTCHA provider")
	flagSet.StringArrayVarP(&values.captchaArgs, "captcha-arg", "", nil, "argument for the command CAPTCHA provider (repeatable; exactly one {image} placeholder)")
	flagSet.StringVarP(&values.captchaEndpoint, "captcha-endpoint", "", "", "endpoint URL for the selected API CAPTCHA provider")
	flagSet.StringVarP(&values.captchaModel, "captcha-model", "", "", "model name for the multimodal CAPTCHA provider")
	flagSet.StringVarP(&values.captchaAPIKeyEnv, "captcha-api-key-env", "", "", "environment variable holding the API key for the selected CAPTCHA provider")
	flagSet.BoolVarP(&values.captchaThinking, "captcha-thinking", "", false, "enable model thinking for the multimodal CAPTCHA provider")
	flagSet.StringVarP(&values.captchaOCRBaseURL, "captcha-ocr-base-url", "", "", "base URL for the OCR CAPTCHA provider")
	flagSet.StringVarP(&values.captchaOCRAPI, "captcha-ocr-api", "", "", "OCR API backend: deepseek")
	flagSet.StringVarP(&values.captchaOCRPurpose, "captcha-ocr-purpose", "", "", "OCR purpose: text_recognition or rich_layout_recognition")
	flagSet.StringVarP(&values.captchaOCRAPIKeyEnv, "captcha-ocr-api-key-env", "", "", "environment variable holding the OCR API key")
	flagSet.IntVarP(&values.captchaOCRRetries, "captcha-ocr-retries", "", 0, "transport retry bound for the OCR CAPTCHA provider")
	flagSet.StringVarP(&values.captchaMultimodalBaseURL, "captcha-multimodal-base-url", "", "", "base URL for the multimodal CAPTCHA provider")
	flagSet.StringVarP(&values.captchaMultimodalAPI, "captcha-multimodal-api", "", "", "multimodal API protocol: chat_completions, responses, or anthropics")
	flagSet.StringVarP(&values.captchaMultimodalModel, "captcha-multimodal-model", "", "", "model name for the multimodal CAPTCHA provider")
	flagSet.StringVarP(&values.captchaMultimodalAPIKeyEnv, "captcha-multimodal-api-key-env", "", "", "environment variable holding the multimodal CAPTCHA API key")
	flagSet.BoolVarP(&values.captchaMultimodalThinking, "captcha-multimodal-thinking", "", false, "enable model thinking for the multimodal CAPTCHA provider")
	flagSet.IntVarP(&values.captchaMultimodalRetries, "captcha-multimodal-retries", "", 0, "transport retry bound for the multimodal CAPTCHA provider")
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
