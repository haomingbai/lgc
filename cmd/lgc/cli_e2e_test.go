package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/haomingbai/lgc/cmd/internal/configuration"
)

func TestCLIEndToEnd(t *testing.T) {
	fake := newFakeLuogu(t)
	configDirectory := t.TempDir()
	stateDirectory := t.TempDir()
	homeDirectory := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configDirectory)
	t.Setenv("XDG_STATE_HOME", stateDirectory)
	t.Setenv("HOME", homeDirectory)
	t.Setenv("APPDATA", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())
	t.Setenv("LGC_PASSWORD", "secret")

	// Default configuration is silently written on first config-backed command.
	defaultConfigPath, err := configuration.DefaultPath()
	if err != nil {
		t.Fatalf("resolve default config path: %v", err)
	}
	code, _, stderr := runCLI(t, nil, "config", "show", "--json")
	if code != 0 {
		t.Fatalf("config show exit = %d, stderr = %s", code, stderr)
	}
	if _, err := os.Stat(defaultConfigPath); err != nil {
		t.Fatalf("config show did not silently initialize default config: %v", err)
	}

	// Removed config init subcommand is rejected as a usage error.
	code, _, _ = runCLI(t, nil, "config", "init", "--json")
	if code != 2 {
		t.Fatalf("config init exit = %d, want 2", code)
	}

	configPath := filepath.Join(configDirectory, "lgc", "custom-config.json")
	sessionDirectory := writeTestConfig(
		t, fake.server.URL, configPath, "config-account-should-lose", "Python 3", "5s",
	)

	// The CLI account must override the deliberately wrong configured account.
	code, _, stderr = runCLI(t, nil, "login", "--config", configPath, "--account", "tester", "--json")
	if code != 0 {
		t.Fatalf("login exit = %d, stderr = %s", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(sessionDirectory, "default.json")); err != nil {
		t.Fatalf("login did not save the profile: %v", err)
	}

	// Anonymous problem fetch works without a saved profile.
	code, stdout, stderr := runCLI(t, nil, "problem", "P1001", "--config", configPath, "--profile", "anonymous", "--json")
	if code != 0 {
		t.Fatalf("anonymous problem exit = %d, stderr = %s", code, stderr)
	}
	var problemResult struct {
		OK   bool `json:"ok"`
		Data struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(stdout), &problemResult); err != nil {
		t.Fatalf("decode problem result: %v", err)
	}
	if !problemResult.OK || problemResult.Data.ID != "P1001" || problemResult.Data.Name != "A+B Problem" {
		t.Fatalf("problem result = %+v", problemResult)
	}

	// CLI language overrides the configured Python 3; the fake server records
	// the final JSON payload.
	code, stdout, stderr = runCLI(
		t, nil,
		"submit", "P1001",
		"--config", configPath,
		"--lang", "C++20",
		"--o2",
		"--code", "int main() {}",
		"--json",
	)
	if code != 0 {
		t.Fatalf("submit exit = %d, stderr = %s", code, stderr)
	}
	var submitResult struct {
		OK   bool `json:"ok"`
		Data struct {
			LanguageID     int    `json:"language_id"`
			Status         int    `json:"status"`
			Verdict        string `json:"verdict"`
			Score          int    `json:"score"`
			SubmitAccepted bool   `json:"submit_accepted"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(stdout), &submitResult); err != nil {
		t.Fatalf("decode submit result: %v", err)
	}
	if !submitResult.OK || !submitResult.Data.SubmitAccepted ||
		submitResult.Data.LanguageID != 27 || submitResult.Data.Status != 12 ||
		submitResult.Data.Verdict != "Accepted" || submitResult.Data.Score != 100 {
		t.Fatalf("submit result = %+v", submitResult)
	}
	if lang, _ := fake.lastSubmission(t)["lang"].(float64); int(lang) != 27 {
		t.Fatalf("submitted lang = %v, want 27", fake.lastSubmission(t)["lang"])
	}

	// Standard-input source.
	code, _, stderr = runCLI(
		t, strings.NewReader("stdin source"),
		"submit", "P1001", "--config", configPath, "--lang", "C++20",
		"--stdin", "--json",
	)
	if code != 0 {
		t.Fatalf("stdin submit exit = %d, stderr = %s", code, stderr)
	}
	if code, _ := fake.lastSubmission(t)["code"].(string); code != "stdin source" {
		t.Fatalf("stdin source = %q", code)
	}

	// File source.
	sourcePath := filepath.Join(t.TempDir(), "main.cpp")
	if err := os.WriteFile(sourcePath, []byte("file source"), 0o600); err != nil {
		t.Fatalf("write source: %v", err)
	}
	code, _, stderr = runCLI(
		t, nil,
		"submit", "P1001", "--config", configPath, "--lang", "C++20",
		"--source", sourcePath, "--json",
	)
	if code != 0 {
		t.Fatalf("file submit exit = %d, stderr = %s", code, stderr)
	}
	if code, _ := fake.lastSubmission(t)["code"].(string); code != "file source" {
		t.Fatalf("file source = %q", code)
	}
}

func TestCLISubmitWaitContracts(t *testing.T) {
	fake := newFakeLuogu(t)
	configDirectory := t.TempDir()
	stateDirectory := t.TempDir()
	homeDirectory := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configDirectory)
	t.Setenv("XDG_STATE_HOME", stateDirectory)
	t.Setenv("HOME", homeDirectory)
	t.Setenv("LGC_PASSWORD", "secret")

	configPath := filepath.Join(configDirectory, "lgc", "config.json")
	sessionDirectory := writeTestConfig(
		t, fake.server.URL, configPath, "tester", "C++20", "150ms",
	)

	// Login without --account and submit without --lang exercise the
	// configuration-file defaults.
	code, _, stderr := runCLI(t, nil, "login", "--config", configPath, "--json")
	if code != 0 {
		t.Fatalf("login exit = %d, stderr = %s", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(sessionDirectory, "default.json")); err != nil {
		t.Fatalf("login did not save the profile: %v", err)
	}

	// A pending record plus a short judge timeout is a partial success.
	fake.setRecordStatus(0)
	fake.resetRecordRequests()
	code, stdout, stderr := runCLI(
		t, nil,
		"submit", "P1001", "--config", configPath,
		"--code", "int main() {}", "--json",
	)
	if code != 5 {
		t.Fatalf("timeout submit exit = %d, want 5; stderr = %s", code, stderr)
	}
	var timeoutResult struct {
		OK   bool `json:"ok"`
		Data struct {
			RID            string `json:"rid"`
			SubmitAccepted bool   `json:"submit_accepted"`
			Terminal       bool   `json:"terminal"`
		} `json:"data"`
		Error *struct {
			Category string `json:"category"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(stdout), &timeoutResult); err != nil {
		t.Fatalf("decode timeout result: %v", err)
	}
	if timeoutResult.OK || timeoutResult.Error == nil ||
		timeoutResult.Error.Category != "judge_timeout" {
		t.Fatalf("timeout result = %+v", timeoutResult)
	}
	if timeoutResult.Data.RID == "" || !timeoutResult.Data.SubmitAccepted ||
		timeoutResult.Data.Terminal {
		t.Fatalf("timeout data = %+v", timeoutResult.Data)
	}
	if fake.recordRequestCount() == 0 {
		t.Fatal("timeout observation made no record requests")
	}

	// --no-wait returns the RID without polling.
	fake.setRecordStatus(12)
	fake.resetRecordRequests()
	code, stdout, stderr = runCLI(
		t, nil,
		"submit", "P1001", "--config", configPath,
		"--code", "int main() {}", "--no-wait", "--json",
	)
	if code != 0 {
		t.Fatalf("no-wait submit exit = %d, stderr = %s", code, stderr)
	}
	var noWaitResult struct {
		OK   bool `json:"ok"`
		Data struct {
			RID     string `json:"rid"`
			Waiting bool   `json:"waiting"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(stdout), &noWaitResult); err != nil {
		t.Fatalf("decode no-wait result: %v", err)
	}
	if !noWaitResult.OK || noWaitResult.Data.RID == "" || !noWaitResult.Data.Waiting {
		t.Fatalf("no-wait result = %+v", noWaitResult)
	}
	if fake.recordRequestCount() != 0 {
		t.Fatalf("no-wait made %d record requests", fake.recordRequestCount())
	}

	// Human-readable submit output uses the configured language.
	code, stdout, stderr = runCLI(
		t, nil,
		"submit", "P1001", "--config", configPath, "--code", "int main() {}",
	)
	if code != 0 {
		t.Fatalf("text submit exit = %d, stderr = %s", code, stderr)
	}
	if !strings.Contains(stdout, "Verdict: Accepted") ||
		!strings.Contains(stdout, "Language: 27") {
		t.Fatalf("text submit output = %q", stdout)
	}

	// Human-readable problem output and --raw both work.
	code, stdout, stderr = runCLI(
		t, nil,
		"problem", "P1001", "--config", configPath, "--profile", "anonymous",
	)
	if code != 0 {
		t.Fatalf("text problem exit = %d, stderr = %s", code, stderr)
	}
	if !strings.Contains(stdout, "A+B Problem") || !strings.Contains(stdout, "Sample 1 input") {
		t.Fatalf("text problem output = %q", stdout)
	}

	code, stdout, stderr = runCLI(
		t, nil,
		"problem", "P1001", "--config", configPath, "--profile", "anonymous", "--raw",
	)
	if code != 0 {
		t.Fatalf("raw problem exit = %d, stderr = %s", code, stderr)
	}
	var rawResult struct {
		OK   bool `json:"ok"`
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(stdout), &rawResult); err != nil {
		t.Fatalf("decode raw problem: %v", err)
	}
	if !rawResult.OK || rawResult.Data.ID != "P1001" {
		t.Fatalf("raw problem result = %+v", rawResult)
	}
}

func TestCLICaptchaRetryConfigWiring(t *testing.T) {
	fake := newFakeLuogu(t)
	configDirectory := t.TempDir()
	stateDirectory := t.TempDir()
	homeDirectory := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configDirectory)
	t.Setenv("XDG_STATE_HOME", stateDirectory)
	t.Setenv("HOME", homeDirectory)
	t.Setenv("LGC_PASSWORD", "secret")

	configPath := filepath.Join(configDirectory, "lgc", "config.json")
	writeTestConfig(t, fake.server.URL, configPath, "tester", "C++20", "5s")
	if code, _, stderr := runCLI(t, nil, "login", "--config", configPath, "--json"); code != 0 {
		t.Fatalf("login exit = %d, stderr = %s", code, stderr)
	}

	// The generated configuration requests two submission CAPTCHA retries.
	// Reject the first solved retry; a client that ignored captcha_retries
	// would stop after one retry and fail this submission.
	fake.setCaptchaRejects(1)
	code, stdout, stderr := runCLI(
		t, nil,
		"submit", "P1001", "--config", configPath,
		"--code", "int main() {}", "--json",
	)
	if code != 0 {
		t.Fatalf("submit exit = %d, stderr = %s", code, stderr)
	}
	var result struct {
		OK   bool `json:"ok"`
		Data struct {
			Status  int    `json:"status"`
			Verdict string `json:"verdict"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("decode result: %v", err)
	}
	if !result.OK || result.Data.Status != 12 || result.Data.Verdict != "Accepted" {
		t.Fatalf("result = %+v", result)
	}
	if got := fake.challengeFetches(); got != 2 {
		t.Fatalf("challenge fetches = %d, want 2", got)
	}
	if got := fake.submitPostsCount(); got != 3 {
		t.Fatalf("submit posts = %d, want 3", got)
	}
}

func TestCLICaptchaRetriesZeroOnLoginAndSubmit(t *testing.T) {
	fake := newFakeLuogu(t)
	configDirectory := t.TempDir()
	stateDirectory := t.TempDir()
	homeDirectory := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configDirectory)
	t.Setenv("XDG_STATE_HOME", stateDirectory)
	t.Setenv("HOME", homeDirectory)
	t.Setenv("LGC_PASSWORD", "secret")

	configPath := filepath.Join(configDirectory, "lgc", "config.json")
	writeTestConfig(t, fake.server.URL, configPath, "tester", "C++20", "5s")

	// With --captcha-retries 0, login must attempt only once and fail on CAPTCHA rejection.
	fake.setLoginCaptchaRejects(1)
	fake.resetCounters()
	code, stdout, _ := runCLI(
		t, nil,
		"login", "--config", configPath, "--captcha-retries", "0", "--json",
	)
	if code != 3 {
		t.Fatalf("login --captcha-retries 0 exit = %d, want 3; stdout = %s", code, stdout)
	}
	if got := fake.loginPostsCount(); got != 1 {
		t.Fatalf("login posts = %d, want 1", got)
	}
	if got := fake.loginCaptchaFetchesCount(); got != 1 {
		t.Fatalf("login captcha fetches = %d, want 1", got)
	}

	// Succeed login with normal retries so we have a saved session for submit.
	fake.setLoginCaptchaRejects(0)
	if code, _, stderr := runCLI(t, nil, "login", "--config", configPath, "--json"); code != 0 {
		t.Fatalf("login exit = %d, stderr = %s", code, stderr)
	}

	// With --captcha-retries 0, submit must not fetch a CAPTCHA challenge when
	// the initial POST receives InvalidCaptchaException.
	fake.resetCounters()
	code, stdout, _ = runCLI(
		t, nil,
		"submit", "P1001", "--config", configPath,
		"--code", "int main() {}", "--captcha-retries", "0", "--json",
	)
	if code != 4 {
		t.Fatalf("submit --captcha-retries 0 exit = %d, want 4; stdout = %s", code, stdout)
	}
	if got := fake.submitPostsCount(); got != 1 {
		t.Fatalf("submit posts = %d, want 1", got)
	}
	if got := fake.challengeFetches(); got != 0 {
		t.Fatalf("submit challenge fetches = %d, want 0", got)
	}
}

func TestCLISubmitInfersLanguageFromSourceExtension(t *testing.T) {
	fake := newFakeLuogu(t)
	configDirectory := t.TempDir()
	stateDirectory := t.TempDir()
	homeDirectory := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", configDirectory)
	t.Setenv("XDG_STATE_HOME", stateDirectory)
	t.Setenv("HOME", homeDirectory)
	t.Setenv("LGC_PASSWORD", "secret")

	configPath := filepath.Join(configDirectory, "lgc", "config.json")
	writeTestConfig(t, fake.server.URL, configPath, "tester", "", "5s")
	if code, _, stderr := runCLI(t, nil, "login", "--config", configPath, "--json"); code != 0 {
		t.Fatalf("login exit = %d, stderr = %s", code, stderr)
	}

	sourcePath := filepath.Join(t.TempDir(), "main.cpp")
	if err := os.WriteFile(sourcePath, []byte("int main() { return 0; }"), 0o600); err != nil {
		t.Fatalf("write source: %v", err)
	}

	code, stdout, stderr := runCLI(
		t, nil,
		"submit", "P1001", "--config", configPath,
		"--source", sourcePath, "--o2", "--json",
	)
	if code != 0 {
		t.Fatalf("submit exit = %d, stderr = %s, stdout = %s", code, stderr, stdout)
	}
	var submitResult struct {
		OK   bool `json:"ok"`
		Data struct {
			LanguageID     int  `json:"language_id"`
			SubmitAccepted bool `json:"submit_accepted"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(stdout), &submitResult); err != nil {
		t.Fatalf("decode submit result: %v", err)
	}
	if !submitResult.OK || !submitResult.Data.SubmitAccepted || submitResult.Data.LanguageID != 27 {
		t.Fatalf("submit result = %+v, want language_id=27", submitResult)
	}
	if lang, _ := fake.lastSubmission(t)["lang"].(float64); int(lang) != 27 {
		t.Fatalf("submitted lang = %v, want 27", fake.lastSubmission(t)["lang"])
	}

	fake.resetCounters()
	code, stdout, _ = runCLI(
		t, nil,
		"submit", "P1001", "--config", configPath,
		"--code", "int main() {}", "--json",
	)
	if code != 2 {
		t.Fatalf("submit without language or source extension exit = %d, want 2; stdout = %s", code, stdout)
	}
	var errResult struct {
		OK    bool `json:"ok"`
		Error *struct {
			Category string `json:"category"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(stdout), &errResult); err != nil {
		t.Fatalf("decode error result: %v", err)
	}
	if errResult.OK || errResult.Error == nil || errResult.Error.Category != "usage" {
		t.Fatalf("error result = %+v, want usage", errResult)
	}
	if got := fake.submitPostsCount(); got != 0 {
		t.Fatalf("submit posts = %d, want 0", got)
	}
}

func TestCLISubmitLazyCaptchaWithEmptyAPIKey(t *testing.T) {
	fake := newFakeLuogu(t)
	configPath := setupCLIEnv(t)
	writeTestConfigWithOCRKey(t, fake.server.URL, configPath, "tester", "C++20", "5s", "")

	code, _, stderr := runCLI(
		t, nil,
		"login", "--config", configPath, "--captcha-api-key", "test-api-key", "--json",
	)
	if code != 0 {
		t.Fatalf("login exit = %d, stderr = %s", code, stderr)
	}

	fake.setSkipSubmitCaptcha(true)
	fake.resetCounters()
	code, stdout, stderr := runCLI(
		t, nil,
		"submit", "P1001", "--config", configPath, "--code", "int main() {}", "--json",
	)
	if code != 0 {
		t.Fatalf("unchallenged submit exit = %d, stderr = %s, stdout = %s", code, stderr, stdout)
	}
	if got := fake.challengeFetches(); got != 0 {
		t.Fatalf("unchallenged challenge fetches = %d, want 0", got)
	}

	fake.setSkipSubmitCaptcha(false)
	code, stdout, _ = runCLI(
		t, nil,
		"submit", "P1001", "--config", configPath, "--code", "int main() {}", "--json",
	)
	if code != 3 {
		t.Fatalf("challenged submit exit = %d, want 3; stdout = %s", code, stdout)
	}
	var errResult struct {
		OK    bool `json:"ok"`
		Error *struct {
			Category string `json:"category"`
			Message  string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(stdout), &errResult); err != nil {
		t.Fatalf("decode error result: %v", err)
	}
	if errResult.OK || errResult.Error == nil || errResult.Error.Category != "plugin" ||
		!strings.Contains(errResult.Error.Message, "api_key is required") {
		t.Fatalf("error result = %+v, want plugin error containing api_key is required", errResult)
	}
}
