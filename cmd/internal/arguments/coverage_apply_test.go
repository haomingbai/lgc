package arguments

import (
	"testing"
)

func TestCoverageCommonFlagValueValidation(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		fragment string
	}{
		{"empty config", []string{"login", "--config", ""}, "non-empty path"},
		{"blank config", []string{"login", "--config", "   "}, "non-empty path"},
		{"empty profile", []string{"login", "--profile", ""}, "non-empty name"},
		{"blank profile", []string{"login", "--profile", "  "}, "non-empty name"},
		{"zero request timeout", []string{"login", "--request-timeout", "0s"}, "must be positive"},
		{"negative request timeout", []string{"login", "--request-timeout", "-5s"}, "must be positive"},
		{"zero judge timeout", []string{"login", "--judge-timeout", "0s"}, "must be positive"},
		{"negative judge timeout", []string{"login", "--judge-timeout", "-1s"}, "must be positive"},
		{"zero poll interval", []string{"login", "--poll-interval", "0s"}, "must be positive"},
		{"negative poll interval", []string{"login", "--poll-interval", "-1s"}, "must be positive"},
		{"empty captcha provider", []string{"login", "--captcha-provider", ""}, "non-empty provider ID"},
		{"blank captcha provider", []string{"login", "--captcha-provider", "  "}, "non-empty provider ID"},
		{"negative captcha retries", []string{"login", "--captcha-retries", "-1"}, "must not be negative"},
		{"empty captcha command", []string{"login", "--captcha-command", ""}, "non-empty executable"},
		{"blank captcha command", []string{"login", "--captcha-command", "  "}, "non-empty executable"},
		{"empty captcha endpoint", []string{"login", "--captcha-endpoint", ""}, "non-empty URL"},
		{"empty captcha model", []string{"login", "--captcha-model", ""}, "non-empty model name"},
		{"blank captcha model", []string{"login", "--captcha-model", "  "}, "non-empty model name"},
		{"caption api key env with digit", []string{"login", "--captcha-api-key-env", "1INVALID"}, "valid environment variable name"},
		{"caption api key env with hyphen", []string{"login", "--captcha-api-key-env", "BAD-NAME"}, "valid environment variable name"},
		{"caption api key env whitespace", []string{"login", "--captcha-api-key-env", "BAD NAME"}, "valid environment variable name"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			coverageCLIUsageErrorMatching(t, testCase.fragment, testCase.args...)
		})
	}
}

func TestCoverageCommonFlagsAccepted(t *testing.T) {
	invocation := readInvocation(
		t,
		"login",
		"--config", "/tmp/lgc.json",
		"--profile", "work",
		"--judge-timeout", "2s",
		"--poll-interval", "500ms",
		"--captcha-provider", "lgc.captcha.command",
		"--captcha-retries", "3",
		"--captcha-command", "/bin/true",
		"--captcha-arg", "{image}",
		"--captcha-endpoint", "https://example.test/chat",
		"--captcha-model", "model-x",
		"--captcha-api-key-env", "LGC_KEY",
		"--captcha-thinking",
	)

	if !invocation.ConfigPathSet || invocation.ConfigPath != "/tmp/lgc.json" {
		t.Fatalf("config path = %q set=%v", invocation.ConfigPath, invocation.ConfigPathSet)
	}
	if !invocation.ProfileSet || invocation.Profile != "work" {
		t.Fatalf("profile = %q set=%v", invocation.Profile, invocation.ProfileSet)
	}
	if !invocation.JudgeTimeoutSet || invocation.JudgeTimeout.String() != "2s" {
		t.Fatalf("judge timeout = %v set=%v", invocation.JudgeTimeout, invocation.JudgeTimeoutSet)
	}
	if !invocation.PollIntervalSet || invocation.PollInterval.String() != "500ms" {
		t.Fatalf("poll interval = %v set=%v", invocation.PollInterval, invocation.PollIntervalSet)
	}
	if !invocation.CaptchaProviderSet || invocation.CaptchaProvider != "lgc.captcha.command" {
		t.Fatalf("captcha provider = %q set=%v", invocation.CaptchaProvider, invocation.CaptchaProviderSet)
	}
	if !invocation.CaptchaRetriesSet || invocation.CaptchaRetries != 3 {
		t.Fatalf("captcha retries = %d set=%v", invocation.CaptchaRetries, invocation.CaptchaRetriesSet)
	}
	if !invocation.CaptchaCommandSet || invocation.CaptchaCommand != "/bin/true" {
		t.Fatalf("captcha command = %q set=%v", invocation.CaptchaCommand, invocation.CaptchaCommandSet)
	}
	if !invocation.CaptchaArgsSet || len(invocation.CaptchaArgs) != 1 ||
		invocation.CaptchaArgs[0] != "{image}" {
		t.Fatalf("captcha args = %v set=%v", invocation.CaptchaArgs, invocation.CaptchaArgsSet)
	}
	if !invocation.CaptchaEndpointSet || invocation.CaptchaEndpoint != "https://example.test/chat" {
		t.Fatalf("captcha endpoint = %q set=%v", invocation.CaptchaEndpoint, invocation.CaptchaEndpointSet)
	}
	if !invocation.CaptchaModelSet || invocation.CaptchaModel != "model-x" {
		t.Fatalf("captcha model = %q set=%v", invocation.CaptchaModel, invocation.CaptchaModelSet)
	}
	if !invocation.CaptchaAPIKeyEnvSet || invocation.CaptchaAPIKeyEnv != "LGC_KEY" {
		t.Fatalf("captcha api key env = %q set=%v", invocation.CaptchaAPIKeyEnv, invocation.CaptchaAPIKeyEnvSet)
	}
	if !invocation.CaptchaThinkingSet || !invocation.CaptchaThinking {
		t.Fatalf("captcha thinking = %v set=%v", invocation.CaptchaThinking, invocation.CaptchaThinkingSet)
	}
}

func TestCoverageLoginAndLogoutCommand(t *testing.T) {
	invocation := readInvocation(t, "login", "--account", "alice", "--password-env", "LGC_PASSWORD")
	if invocation.Command != CommandLogin {
		t.Fatalf("command = %q", invocation.Command)
	}
	if !invocation.AccountSet || invocation.Account != "alice" {
		t.Fatalf("account = %q set=%v", invocation.Account, invocation.AccountSet)
	}
	if !invocation.PasswordEnvSet || invocation.PasswordEnv != "LGC_PASSWORD" {
		t.Fatalf("password env = %q set=%v", invocation.PasswordEnv, invocation.PasswordEnvSet)
	}

	passwordStdin := readInvocation(t, "login", "--password-stdin")
	if !passwordStdin.PasswordStdinSet || !passwordStdin.PasswordStdin {
		t.Fatalf("password stdin = %v set=%v", passwordStdin.PasswordStdin, passwordStdin.PasswordStdinSet)
	}

	logout := readInvocation(t, "logout")
	if logout.Command != CommandLogout {
		t.Fatalf("command = %q, want logout", logout.Command)
	}

	coverageCLIUsageErrorMatching(t, "non-empty account name", "login", "--account", "")
	coverageCLIUsageErrorMatching(t, "does not accept positional arguments", "login", "unexpected")
	coverageCLIUsageErrorMatching(t, "does not accept positional arguments", "logout", "unexpected")
}

func TestCoverageSubmitInputSelection(t *testing.T) {
	stdin := readInvocation(t, "submit", "P1001", "--stdin")
	if !stdin.SourceStdinSet || !stdin.SourceStdin {
		t.Fatalf("stdin = %v set=%v", stdin.SourceStdin, stdin.SourceStdinSet)
	}

	disabled := readInvocation(t, "submit", "P1001", "--code", "int main() {}", "--stdin=false")
	if !disabled.SourceStdinSet || disabled.SourceStdin {
		t.Fatalf("stdin = %v set=%v, want an explicitly disabled stdin", disabled.SourceStdin, disabled.SourceStdinSet)
	}
	if !disabled.SourceCodeSet || disabled.SourceCode != "int main() {}" {
		t.Fatalf("source code = %q set=%v", disabled.SourceCode, disabled.SourceCodeSet)
	}

	coverageCLIUsageErrorMatching(t, "exactly one of", "submit", "P1001", "--stdin=false")
	coverageCLIUsageErrorMatching(t, "cannot be used together", "submit", "P1001", "--source", "a.cpp", "--stdin")
	coverageCLIUsageErrorMatching(t, "non-empty file path", "submit", "P1001", "--source", "  ")
	coverageCLIUsageErrorMatching(t, "non-empty language", "submit", "P1001", "--code", "x", "--lang", "  ")
}

func TestCoverageProblemIdentifierRules(t *testing.T) {
	valid := []struct {
		name string
		args []string
		want string
	}{
		{"lowercase and punctuation", []string{"submit", "abc_123-xyz.9", "--code", "main"}, "abc_123-xyz.9"},
		{"problem command lowercase", []string{"problem", "p1001"}, "p1001"},
		{"problem via flag", []string{"submit", "--problem", "P1001", "--code", "main"}, "P1001"},
	}
	for _, testCase := range valid {
		t.Run(testCase.name, func(t *testing.T) {
			invocation := readInvocation(t, testCase.args...)
			if !invocation.ProblemIDSet || invocation.ProblemID != testCase.want {
				t.Fatalf("problem ID = %q set=%v, want %q", invocation.ProblemID, invocation.ProblemIDSet, testCase.want)
			}
		})
	}

	invalid := []struct {
		name     string
		args     []string
		fragment string
	}{
		{"empty positional", []string{"submit", "", "--code", "main"}, "must not be empty"},
		{"empty flag value", []string{"submit", "--problem", "", "--code", "main"}, "must not be empty"},
		{"leading whitespace", []string{"problem", " P1001"}, "surrounding whitespace"},
		{"trailing whitespace", []string{"problem", "P1001 "}, "surrounding whitespace"},
		{"symbol problem command", []string{"problem", "P@1001"}, "invalid character"},
		{"symbol submit", []string{"submit", "P1!", "--code", "main"}, "invalid character"},
		{"internal space via flag", []string{"problem", "--problem", "P 1"}, "invalid character"},
		{"dot problem ID", []string{"problem", "."}, "path traversal"},
		{"dotdot problem ID", []string{"submit", "..", "--code", "main"}, "path traversal"},
		{"two positional", []string{"problem", "P1", "P2"}, "accepts one positional problem ID"},
		{"two positional submit", []string{"submit", "P1", "P2", "--code", "main"}, "accepts one positional problem ID"},
		{"positional and flag", []string{"problem", "P1", "--problem", "P2"}, "given both positionally"},
		{"submit positional and flag", []string{"submit", "P1", "--problem", "P2", "--code", "main"}, "given both positionally"},
	}
	for _, testCase := range invalid {
		t.Run(testCase.name, func(t *testing.T) {
			coverageCLIUsageErrorMatching(t, testCase.fragment, testCase.args...)
		})
	}
}

func TestCoverageVersionAndConfigGrammars(t *testing.T) {
	version := readInvocation(t, "version")
	if version.Command != CommandVersion {
		t.Fatalf("command = %q, want version", version.Command)
	}
	coverageCLIUsageErrorMatching(t, "does not accept positional arguments", "version", "extra")
	coverageCLIUsageErrorMatching(t, "accepts one subcommand", "config", "show", "path")

	initCommand := readInvocation(t, "config", "init", "--force")
	if initCommand.Command != CommandConfigInit || !initCommand.ConfigForce {
		t.Fatalf("config init command = %q force=%v", initCommand.Command, initCommand.ConfigForce)
	}
	coverageCLIUsageErrorMatching(t, "requires a subcommand", "config", "--force")
}
