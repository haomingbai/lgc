package arguments

import (
	"errors"
	"strings"
	"testing"

	"github.com/haomingbai/lgc/lib/domain"
)

// coverageCLIUsageErrorMatching requires a usage-category error whose message
// mentions fragment. It extends readUsageError for tests that pin the reason.
func coverageCLIUsageErrorMatching(t *testing.T, fragment string, args ...string) {
	t.Helper()
	_, err := NewReader().Read(args)
	if err == nil {
		t.Fatalf("Read(%q) unexpectedly succeeded", args)
	}
	if !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("Read(%q) error %v does not wrap ErrUsage", args, err)
	}
	if !strings.Contains(err.Error(), fragment) {
		t.Fatalf("Read(%q) error %q does not mention %q", args, err, fragment)
	}
}

func TestCoverageHelpTopicResolution(t *testing.T) {
	successes := []struct {
		name  string
		args  []string
		topic Command
	}{
		{"bare help", []string{"help"}, ""},
		{"help login", []string{"help", "login"}, CommandLogin},
		{"help logout", []string{"help", "logout"}, CommandLogout},
		{"help submit", []string{"help", "submit"}, CommandSubmit},
		{"help problem", []string{"help", "problem"}, CommandProblem},
		{"help config", []string{"help", "config"}, CommandConfig},
		{"help config init", []string{"help", "config", "init"}, CommandConfigInit},
		{"help config show", []string{"help", "config", "show"}, CommandConfigShow},
		{"help config path", []string{"help", "config", "path"}, CommandConfigPath},
		{"help version", []string{"help", "version"}, CommandVersion},
		{"help --help", []string{"help", "--help"}, ""},
		{"global --help", []string{"--help"}, ""},
		{"submit --help", []string{"submit", "--help"}, CommandSubmit},
		{"problem --help", []string{"problem", "--help"}, CommandProblem},
		{"login --help", []string{"login", "--help"}, CommandLogin},
		{"logout --help", []string{"logout", "--help"}, CommandLogout},
		{"config --help", []string{"config", "--help"}, CommandConfig},
		{"config path --help", []string{"config", "path", "--help"}, CommandConfigPath},
		{"config unknown --help", []string{"config", "bogus", "--help"}, CommandConfig},
	}
	for _, testCase := range successes {
		t.Run(testCase.name, func(t *testing.T) {
			invocation := readInvocation(t, testCase.args...)
			if invocation.Command != CommandHelp {
				t.Fatalf("command = %q, want help", invocation.Command)
			}
			if invocation.HelpTopic != testCase.topic {
				t.Fatalf("help topic = %q, want %q", invocation.HelpTopic, testCase.topic)
			}
		})
	}

	failures := []struct {
		name     string
		args     []string
		fragment string
	}{
		{"config three words", []string{"help", "config", "init", "extra"}, "unknown help topic"},
		{"config unknown subcommand", []string{"help", "config", "bogus"}, "unknown help topic"},
		{"extra topic word", []string{"help", "submit", "extra"}, "unknown help topic"},
		{"unknown topic", []string{"help", "frobnicate"}, "unknown help topic"},
	}
	for _, testCase := range failures {
		t.Run(testCase.name, func(t *testing.T) {
			coverageCLIUsageErrorMatching(t, testCase.fragment, testCase.args...)
		})
	}
}

func TestCoverageHelpTextForEveryCommand(t *testing.T) {
	topics := []struct {
		command Command
		usage   string
	}{
		{CommandLogin, "lgc login [options]"},
		{CommandLogout, "lgc logout [options]"},
		{CommandSubmit, "lgc submit [options] <problem-id>"},
		{CommandProblem, "lgc problem [options] <problem-id>"},
		{CommandConfig, "lgc config <init|show|path> [options]"},
		{CommandConfigInit, "lgc config init [options]"},
		{CommandConfigShow, "lgc config show [options]"},
		{CommandConfigPath, "lgc config path [options]"},
		{CommandVersion, "lgc version [options]"},
	}
	for _, testCase := range topics {
		t.Run(string(testCase.command), func(t *testing.T) {
			text := HelpText(testCase.command)
			if !strings.Contains(text, testCase.usage) {
				t.Fatalf("help for %q does not contain usage %q:\n%s", testCase.command, testCase.usage, text)
			}
			if !strings.Contains(text, "\nOptions:\n") {
				t.Fatalf("help for %q has no option section:\n%s", testCase.command, text)
			}
		})
	}

	general := HelpText("")
	for _, fragment := range []string{
		"lgc - a command-line client for Luogu",
		"Global options:",
		"-j, --json",
		"--request-timeout",
	} {
		if !strings.Contains(general, fragment) {
			t.Fatalf("general help is missing %q:\n%s", fragment, general)
		}
	}
	if fromHelpCommand := HelpText(CommandHelp); fromHelpCommand != general {
		t.Fatal("HelpText(CommandHelp) differs from the general help text")
	}
	if fromUnknown := HelpText(Command("frobnicate")); fromUnknown != general {
		t.Fatal("HelpText for an unknown topic should fall back to the general help text")
	}
}

func TestCoverageReaderRejectsMalformedOptionValues(t *testing.T) {
	cases := [][]string{
		{"login", "--request-timeout", "soon"},
		{"login", "--request-timeout"},
		{"login", "--judge-timeout"},
		{"login", "--poll-interval"},
		{"login", "--captcha-retries", "many"},
		{"login", "--profile"},
		{"login", "--config"},
		{"login", "-z"},
	}
	for _, args := range cases {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			readUsageError(t, args...)
		})
	}
}

func TestCoverageOptionTokenScanning(t *testing.T) {
	// A long option written with an equals sign must pass the single-dash
	// scanner untouched.
	invocation := readInvocation(t, "problem", "--problem=P1001")
	if !invocation.ProblemIDSet || invocation.ProblemID != "P1001" {
		t.Fatalf("problem ID = %q set=%v", invocation.ProblemID, invocation.ProblemIDSet)
	}

	// The "--" terminator ends option scanning without being rejected.
	invocation = readInvocation(t, "submit", "P1001", "--code", "int main() {}", "--")
	if invocation.Command != CommandSubmit || !invocation.SourceCodeSet {
		t.Fatalf("submit after -- was not parsed: %+v", invocation)
	}

	// A value that starts with a hyphen is consumed as the value of the
	// preceding shorthand option and must not be reported as a long option.
	invocation = readInvocation(t, "problem", "-p", "-json")
	if !invocation.ProblemIDSet || invocation.ProblemID != "-json" {
		t.Fatalf("problem ID = %q set=%v, want the literal -json", invocation.ProblemID, invocation.ProblemIDSet)
	}

	// A single-hyphen long option with an attached value still gets the hint.
	coverageCLIUsageErrorMatching(t, `must be written as "--json"`, "problem", "-json=1", "P1001")
	// A single-hyphen long option that does not spell any flag is an ordinary
	// unknown shorthand from pflag's perspective.
	readUsageError(t, "problem", "-notaflag", "P1001")
}

func TestCoverageCommandFlagSetConstruction(t *testing.T) {
	commands := []Command{
		CommandLogin,
		CommandLogout,
		CommandSubmit,
		CommandProblem,
		CommandConfig,
		CommandConfigInit,
		CommandConfigShow,
		CommandConfigPath,
		CommandHelp,
		CommandVersion,
	}
	for _, command := range commands {
		flagSet, values, err := newCommandFlagSet(command)
		if err != nil {
			t.Fatalf("newCommandFlagSet(%q) returned error: %v", command, err)
		}
		if flagSet == nil || values == nil {
			t.Fatalf("newCommandFlagSet(%q) returned nil parts", command)
		}
	}
	if _, _, err := newCommandFlagSet(Command("bogus")); err == nil ||
		!errors.Is(err, domain.ErrUsage) {
		t.Fatalf("newCommandFlagSet(bogus) error = %v, want ErrUsage", err)
	}
}

func TestCoverageInternalCommandFlagValidation(t *testing.T) {
	if err := validateCommandFlags(Command("bogus"), nil); err == nil ||
		!errors.Is(err, domain.ErrUsage) {
		t.Fatalf("validateCommandFlags(bogus) error = %v, want ErrUsage", err)
	}

	_, values := newParserFlagSet()
	for _, command := range []Command{CommandHelp, Command("bogus")} {
		var invocation Invocation
		err := applyCommandFlags(&invocation, command, values, map[string]bool{}, nil)
		if err == nil || !errors.Is(err, domain.ErrUsage) {
			t.Fatalf("applyCommandFlags(%q) error = %v, want ErrUsage", command, err)
		}
	}
}

func TestHasJSONFlag(t *testing.T) {
	cases := []struct {
		name string
		argv []string
		want bool
	}{
		{"empty", nil, false},
		{"plain command", []string{"login"}, false},
		{"long json", []string{"--json", "unknown"}, true},
		{"long json true", []string{"--json=true", "unknown"}, true},
		{"long json false", []string{"--json=false", "unknown"}, false},
		{"long json invalid bool", []string{"--json=maybe", "unknown"}, false},
		{"long raw", []string{"problem", "--raw"}, true},
		{"short j", []string{"-j", "unknown"}, true},
		{"short j false", []string{"-j=false", "unknown"}, false},
		{"short r", []string{"problem", "-r"}, true},
		{"bundled jr", []string{"problem", "-jr"}, true},
		{"bundled oj", []string{"submit", "-oj"}, true},
		{"stops at double dash", []string{"submit", "--", "--json"}, false},
		{"skips long option value", []string{"submit", "--code", "--json"}, false},
		{"skips long equals value", []string{"submit", "--code=--json"}, false},
		{"skips short option value", []string{"problem", "-p", "-j"}, false},
		{"skips attached short value", []string{"problem", "-pjson"}, false},
		{"unknown shorthand", []string{"problem", "-z"}, false},
		{"single dash long option", []string{"problem", "-json", "P1001"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := HasJSONFlag(tc.argv); got != tc.want {
				t.Fatalf("HasJSONFlag(%q) = %v, want %v", tc.argv, got, tc.want)
			}
		})
	}
}
