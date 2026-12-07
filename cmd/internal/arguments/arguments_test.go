package arguments

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/haomingbai/lgc/lib/domain"
)

func readInvocation(t *testing.T, args ...string) Invocation {
	t.Helper()
	invocation, err := NewReader().Read(args)
	if err != nil {
		t.Fatalf("Read(%q) returned error: %v", args, err)
	}
	return invocation
}

func readUsageError(t *testing.T, args ...string) error {
	t.Helper()
	_, err := NewReader().Read(args)
	if err == nil {
		t.Fatalf("Read(%q) unexpectedly succeeded", args)
	}
	if !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("Read(%q) error %v does not wrap ErrUsage", args, err)
	}
	return err
}

func TestReadSubmitPositionalAndOptions(t *testing.T) {
	invocation := readInvocation(
		t,
		"submit",
		"P1001",
		"--lang",
		"C++20",
		"--code",
		"int main() {}",
		"--o2",
	)

	if invocation.Command != CommandSubmit {
		t.Fatalf("command = %q, want %q", invocation.Command, CommandSubmit)
	}
	if !invocation.ProblemIDSet || invocation.ProblemID != "P1001" {
		t.Fatalf("problem ID = %q set=%v", invocation.ProblemID, invocation.ProblemIDSet)
	}
	if !invocation.LanguageSet || invocation.Language != "C++20" {
		t.Fatalf("language = %q set=%v", invocation.Language, invocation.LanguageSet)
	}
	if !invocation.SourceCodeSet || invocation.SourceCode != "int main() {}" {
		t.Fatalf("source code = %q set=%v", invocation.SourceCode, invocation.SourceCodeSet)
	}
	if !invocation.RequestO2 || !invocation.RequestO2Set {
		t.Fatal("--o2 was not recorded")
	}
	if invocation.OutputMode != OutputText {
		t.Fatalf("output mode = %q, want text", invocation.OutputMode)
	}
	if !invocation.Wait {
		t.Fatal("submit should wait by default")
	}
}

func TestReadOptionsBeforeCommand(t *testing.T) {
	invocation := readInvocation(
		t,
		"--json",
		"--config",
		"/tmp/config.json",
		"--request-timeout",
		"5s",
		"submit",
		"--problem",
		"P1002",
		"--source",
		"main.cpp",
	)

	if invocation.Command != CommandSubmit {
		t.Fatalf("command = %q", invocation.Command)
	}
	if invocation.OutputMode != OutputJSON {
		t.Fatalf("output mode = %q, want json", invocation.OutputMode)
	}
	if !invocation.ConfigPathSet || invocation.ConfigPath != "/tmp/config.json" {
		t.Fatalf("config path = %q set=%v", invocation.ConfigPath, invocation.ConfigPathSet)
	}
	if invocation.RequestTimeout != 5*time.Second || !invocation.RequestTimeoutSet {
		t.Fatalf("request timeout = %v set=%v", invocation.RequestTimeout, invocation.RequestTimeoutSet)
	}
	if invocation.ProblemID != "P1002" {
		t.Fatalf("problem ID = %q", invocation.ProblemID)
	}
}

func TestReadShortOptions(t *testing.T) {
	invocation := readInvocation(
		t,
		"submit",
		"-p",
		"P1001",
		"-l",
		"C++20",
		"-s",
		"main.cpp",
		"-o",
		"-n",
		"-j",
	)

	if !invocation.ProblemIDSet || invocation.ProblemID != "P1001" {
		t.Fatalf("problem ID = %q set=%v", invocation.ProblemID, invocation.ProblemIDSet)
	}
	if !invocation.LanguageSet || invocation.Language != "C++20" {
		t.Fatalf("language = %q set=%v", invocation.Language, invocation.LanguageSet)
	}
	if !invocation.SourcePathSet || invocation.SourcePath != "main.cpp" {
		t.Fatalf("source path = %q set=%v", invocation.SourcePath, invocation.SourcePathSet)
	}
	if !invocation.RequestO2 || !invocation.RequestO2Set {
		t.Fatal("-o was not recorded as an O2 request")
	}
	if !invocation.WaitSet || invocation.Wait {
		t.Fatalf("-n wait = %v set=%v", invocation.Wait, invocation.WaitSet)
	}
	if invocation.OutputMode != OutputJSON {
		t.Fatalf("output mode = %q, want json", invocation.OutputMode)
	}
}

func TestReadShortOptionsBeforeCommandAndAttachedValue(t *testing.T) {
	invocation := readInvocation(t, "-j", "problem", "-r", "-pP1002")

	if invocation.Command != CommandProblem {
		t.Fatalf("command = %q", invocation.Command)
	}
	if !invocation.ProblemIDSet || invocation.ProblemID != "P1002" {
		t.Fatalf("problem ID = %q set=%v", invocation.ProblemID, invocation.ProblemIDSet)
	}
	if !invocation.RawProblem || !invocation.RawProblemSet {
		t.Fatal("-r was not recorded")
	}
	if invocation.OutputMode != OutputJSON {
		t.Fatalf("output mode = %q, want json", invocation.OutputMode)
	}

	invocation = readInvocation(t, "problem", "-p=P1003")
	if invocation.ProblemID != "P1003" {
		t.Fatalf("problem ID = %q", invocation.ProblemID)
	}
}

func TestReadRejectsFlagsOutsideSelectedCommand(t *testing.T) {
	readUsageError(t, "login", "--force")
	readUsageError(t, "problem", "--lang", "C++20", "P1001")
	readUsageError(t, "submit", "P1001", "--raw", "--code", "x")
	// Single-hyphen long names are not supported.
	err := readUsageError(t, "problem", "-json", "P1001")
	if !strings.Contains(err.Error(), `must be written as "--json"`) {
		t.Fatalf("error %v does not suggest the long form", err)
	}
	readUsageError(t, "login", "-account", "user")
	// A value that looks like a single-hyphen long name is not misread.
	invocation := readInvocation(t, "submit", "P1001", "--code", "-json")
	if invocation.SourceCode != "-json" {
		t.Fatalf("source code = %q", invocation.SourceCode)
	}
}

func TestHelpTextDocumentsLongAndShortOptions(t *testing.T) {
	text := HelpText(CommandSubmit)
	for _, option := range []string{
		"-c, --config",
		"-h, --help",
		"-j, --json",
		"-l, --lang",
		"-n, --no-wait",
		"-o, --o2",
		"-p, --problem",
		"-s, --source",
		"--code",
		"--stdin",
	} {
		if !strings.Contains(text, option) {
			t.Errorf("submit help does not contain %q", option)
		}
	}
}

func TestReadRepeatableCaptchaArguments(t *testing.T) {
	invocation := readInvocation(
		t,
		"login",
		"--account",
		"user",
		"--captcha-arg",
		"one",
		"--captcha-arg",
		"{image}",
	)
	if !invocation.CaptchaArgsSet {
		t.Fatal("captcha arguments were not recorded as set")
	}
	if len(invocation.CaptchaArgs) != 2 ||
		invocation.CaptchaArgs[0] != "one" ||
		invocation.CaptchaArgs[1] != "{image}" {
		t.Fatalf("captcha arguments = %v", invocation.CaptchaArgs)
	}
}

func TestReadSubmitConflicts(t *testing.T) {
	readUsageError(t, "submit", "P1001", "--problem", "P1002", "--code", "x")
	readUsageError(t, "submit", "P1001", "--source", "a.cpp", "--code", "x")
	readUsageError(t, "submit", "P1001")
	readUsageError(t, "submit", "--code", "x")
	readUsageError(t, "submit", "P1001", "--code", "x", "P1002")
}

func TestReadLoginConflicts(t *testing.T) {
	readUsageError(t, "login", "--password-env", "LGC_PASSWORD", "--password-stdin")
	readUsageError(t, "login", "unexpected")
	readUsageError(t, "login", "--password-env", "not a valid name")
}

func TestReadProblemCommand(t *testing.T) {
	invocation := readInvocation(t, "problem", "P1001", "--raw")
	if invocation.Command != CommandProblem {
		t.Fatalf("command = %q", invocation.Command)
	}
	if !invocation.RawProblem || !invocation.RawProblemSet {
		t.Fatal("--raw was not recorded")
	}
	readUsageError(t, "problem")
}

func TestReadConfigSubcommands(t *testing.T) {
	invocation := readInvocation(t, "config", "init", "--force")
	if invocation.Command != CommandConfigInit {
		t.Fatalf("command = %q, want %q", invocation.Command, CommandConfigInit)
	}
	if !invocation.ConfigForce {
		t.Fatal("--force was not recorded")
	}
	if command := readInvocation(t, "config", "show").Command; command != CommandConfigShow {
		t.Fatalf("command = %q", command)
	}
	if command := readInvocation(t, "config", "path").Command; command != CommandConfigPath {
		t.Fatalf("command = %q", command)
	}
	readUsageError(t, "config")
	readUsageError(t, "config", "unknown")
	readUsageError(t, "config", "show", "--force")
}

func TestReadHelpRequests(t *testing.T) {
	invocation := readInvocation(t, "help", "submit")
	if invocation.Command != CommandHelp || invocation.HelpTopic != CommandSubmit {
		t.Fatalf("help command = %q topic = %q", invocation.Command, invocation.HelpTopic)
	}
	invocation = readInvocation(t, "submit", "--help")
	if invocation.Command != CommandHelp || invocation.HelpTopic != CommandSubmit {
		t.Fatalf("submit --help command = %q topic = %q", invocation.Command, invocation.HelpTopic)
	}
	invocation = readInvocation(t, "config", "init", "--help")
	if invocation.Command != CommandHelp || invocation.HelpTopic != CommandConfigInit {
		t.Fatalf("config init --help command = %q topic = %q", invocation.Command, invocation.HelpTopic)
	}
	invocation = readInvocation(t, "--help")
	if invocation.Command != CommandHelp || invocation.HelpTopic != "" {
		t.Fatalf("--help command = %q topic = %q", invocation.Command, invocation.HelpTopic)
	}
	readUsageError(t, "help", "unknown-topic")
}

func TestReadRejectsUnknownCommand(t *testing.T) {
	readUsageError(t, "frobnicate")
	readUsageError(t)
}

func TestReadDurationValidation(t *testing.T) {
	readUsageError(t, "login", "--request-timeout", "-1s")
	readUsageError(t, "login", "--judge-timeout", "0s")
	readUsageError(t, "login", "--captcha-retries", "-1")
	// --no-wait is defined only for submit; other commands must reject it.
	readUsageError(t, "login", "--no-wait")
}

func TestDetectCommand(t *testing.T) {
	cases := []struct {
		name string
		argv []string
		want string
	}{
		{name: "empty", argv: nil, want: ""},
		{name: "only flags", argv: []string{"--json", "--help"}, want: ""},
		{name: "unknown command", argv: []string{"--json", "bogus"}, want: ""},
		{name: "problem with invalid id", argv: []string{"problem", "P1001 ", "--json"}, want: "problem"},
		{name: "submit with unknown flag", argv: []string{"submit", "--unknown-flag", "--json"}, want: "submit"},
		{name: "config init with unknown flag", argv: []string{"config", "init", "--unknown-flag", "--json"}, want: "config init"},
		{name: "config show", argv: []string{"config", "show", "--bad"}, want: "config show"},
		{name: "config path", argv: []string{"config", "path", "--bad"}, want: "config path"},
		{name: "config with interleaved flag", argv: []string{"config", "--force", "init", "--unknown"}, want: "config init"},
		{name: "config with bogus subcommand", argv: []string{"config", "bogus", "--json"}, want: "config"},
		{name: "bare config", argv: []string{"config", "--json"}, want: "config"},
		{name: "skips long flag value", argv: []string{"--config", "problem", "login", "--bad", "--json"}, want: "login"},
		{name: "skips long equals value", argv: []string{"--config=problem", "login", "--bad", "--json"}, want: "login"},
		{name: "skips short flag value", argv: []string{"-c", "problem", "login", "--bad", "--json"}, want: "login"},
		{name: "skips clustered short flag value", argv: []string{"-jc", "problem", "login", "--bad"}, want: "login"},
		{name: "skips attached short flag value", argv: []string{"-cproblem", "login", "--bad"}, want: "login"},
		{name: "skips single dash long option", argv: []string{"-json", "problem", "P1001"}, want: "problem"},
		{name: "double dash treats remaining tokens as positionals", argv: []string{"--", "config", "init"}, want: "config init"},
		{name: "double dash before flag-like positional", argv: []string{"--", "--json"}, want: ""},
		{name: "single hyphen positional", argv: []string{"-"}, want: ""},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := DetectCommand(testCase.argv); got != testCase.want {
				t.Fatalf("DetectCommand(%q) = %q, want %q", testCase.argv, got, testCase.want)
			}
		})
	}
}
