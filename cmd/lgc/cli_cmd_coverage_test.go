package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/haomingbai/lgc/cmd/internal/configuration"
	"github.com/haomingbai/lgc/cmd/internal/executor"
)

func cmdCovWriteConfig(t *testing.T) string {
	t.Helper()
	file := defaultTestFile(t)
	file.BaseURL = "https://example.test"
	file.SessionDir = t.TempDir()
	file.PollInterval = "10ms"
	file.JudgeTimeout = "2s"
	encoded, err := configuration.Encode(file)
	if err != nil {
		t.Fatalf("encode configuration: %v", err)
	}
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, encoded, 0o600); err != nil {
		t.Fatalf("write configuration: %v", err)
	}
	return path
}

func decodeJSONErrorEnvelope(t *testing.T, stdout string) executor.Result {
	t.Helper()
	var result executor.Result
	if err := json.Unmarshal([]byte(stdout), &result); err != nil {
		t.Fatalf("decode JSON error envelope: %v (stdout=%q)", err, stdout)
	}
	if result.SchemaVersion != 1 || result.OK || result.Error == nil {
		t.Fatalf("unexpected error envelope: %+v", result)
	}
	return result
}

func TestCoverageRunWithStreamsUsageErrors(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{name: "unknown command", args: []string{"bogus"}, want: "unknown command"},
		{name: "single dash long option", args: []string{"-help"}, want: "must be written as"},
		{name: "no command", args: nil, want: "no command specified"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			code, stdout, stderr := runCLI(t, nil, testCase.args...)
			if code != int(executor.ExitUsage) {
				t.Fatalf("exit = %d, want %d; stderr = %s",
					code, executor.ExitUsage, stderr)
			}
			if stdout != "" {
				t.Fatalf("stdout = %q, want empty", stdout)
			}
			if !strings.HasPrefix(stderr, "lgc: ") ||
				!strings.Contains(stderr, testCase.want) {
				t.Fatalf("stderr = %q, want prefix and %q", stderr, testCase.want)
			}
		})
	}
}

func TestCoverageRunWithStreamsJSONErrorEnvelopes(t *testing.T) {
	t.Run("argument error with --json", func(t *testing.T) {
		code, stdout, stderr := runCLI(t, nil, "--json", "bogus")
		if code != int(executor.ExitUsage) {
			t.Fatalf("exit = %d, want %d; stderr = %s", code, executor.ExitUsage, stderr)
		}
		if stderr != "" {
			t.Fatalf("stderr = %q, want empty in JSON mode", stderr)
		}
		result := decodeJSONErrorEnvelope(t, stdout)
		if result.Command != "" || result.Error.Category != "usage" ||
			!strings.Contains(result.Error.Message, "unknown command") {
			t.Fatalf("error envelope = %+v", result)
		}
	})

	t.Run("early argument errors preserve detected command", func(t *testing.T) {
		cases := []struct {
			name        string
			args        []string
			wantCommand string
		}{
			{
				name:        "problem invalid id",
				args:        []string{"problem", "P1001 ", "--json"},
				wantCommand: "problem",
			},
			{
				name:        "submit unknown flag",
				args:        []string{"submit", "--unknown-flag", "--json"},
				wantCommand: "submit",
			},
			{
				name:        "config init unknown flag",
				args:        []string{"config", "init", "--unknown-flag", "--json"},
				wantCommand: "config init",
			},
			{
				name:        "config bogus subcommand",
				args:        []string{"config", "bogus", "--json"},
				wantCommand: "config",
			},
			{
				name:        "long --config value skipped",
				args:        []string{"--config", "problem", "login", "--bad", "--json"},
				wantCommand: "login",
			},
			{
				name:        "short -c value skipped",
				args:        []string{"-c", "problem", "login", "--bad", "--json"},
				wantCommand: "login",
			},
			{
				name:        "unknown command remains empty",
				args:        []string{"--json", "bogus"},
				wantCommand: "",
			},
		}
		for _, testCase := range cases {
			t.Run(testCase.name, func(t *testing.T) {
				code, stdout, stderr := runCLI(t, nil, testCase.args...)
				if code != int(executor.ExitUsage) {
					t.Fatalf("exit = %d, want %d; stderr = %s", code, executor.ExitUsage, stderr)
				}
				if stderr != "" {
					t.Fatalf("stderr = %q, want empty in JSON mode", stderr)
				}
				result := decodeJSONErrorEnvelope(t, stdout)
				if result.Command != testCase.wantCommand || result.Error.Category != "usage" {
					t.Fatalf("error envelope = %+v, want command %q and usage category", result, testCase.wantCommand)
				}
			})
		}
	})

	t.Run("configuration error with --json", func(t *testing.T) {
		file := defaultTestFile(t)
		file.BaseURL = "https://example.test"
		file.SessionDir = t.TempDir()
		file.Plugins.SessionStore = "ghost.provider"
		encoded, err := configuration.Encode(file)
		if err != nil {
			t.Fatalf("encode configuration: %v", err)
		}
		path := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(path, encoded, 0o600); err != nil {
			t.Fatalf("write configuration: %v", err)
		}

		code, stdout, stderr := runCLI(t, nil, "logout", "--config", path, "--json")
		if code != int(executor.ExitUsage) {
			t.Fatalf("exit = %d, want 2; stderr = %s", code, stderr)
		}
		if stderr != "" {
			t.Fatalf("stderr = %q, want empty in JSON mode", stderr)
		}
		result := decodeJSONErrorEnvelope(t, stdout)
		if result.Command != "logout" || result.Error.Category != "usage" ||
			!strings.Contains(result.Error.Message, "unknown provider") {
			t.Fatalf("error envelope = %+v", result)
		}
	})

	t.Run("unauthenticated submit with --json", func(t *testing.T) {
		configPath := cmdCovWriteConfig(t)
		code, stdout, stderr := runCLI(
			t, nil,
			"submit", "P1001", "--config", configPath,
			"--code", "int main() {}", "--json",
		)
		if code != int(executor.ExitAuthentication) {
			t.Fatalf("exit = %d, want 3; stderr = %s", code, stderr)
		}
		if stderr != "" {
			t.Fatalf("stderr = %q, want empty in JSON mode", stderr)
		}
		result := decodeJSONErrorEnvelope(t, stdout)
		if result.Command != "submit" || result.Error.Category != "unauthenticated" ||
			!strings.Contains(result.Error.Message, "no saved session") {
			t.Fatalf("error envelope = %+v", result)
		}
	})
}

func TestCoverageRunWithStreamsConfigurationErrors(t *testing.T) {
	t.Run("missing explicit file", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "absent.json")
		code, stdout, stderr := runCLI(
			t, nil,
			"problem", "P1001", "--config", missing,
		)
		if code != int(executor.ExitUsage) {
			t.Fatalf("exit = %d, want 2; stderr = %s", code, stderr)
		}
		if stdout != "" {
			t.Fatalf("stdout = %q, want empty", stdout)
		}
		if !strings.Contains(stderr, "read configuration") {
			t.Fatalf("stderr = %q", stderr)
		}
	})

	t.Run("malformed document", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "bad.json")
		if err := os.WriteFile(path, []byte(`{"unknown_field":true}`), 0o600); err != nil {
			t.Fatalf("write configuration: %v", err)
		}
		code, stdout, stderr := runCLI(
			t, nil,
			"problem", "P1001", "--config", path,
		)
		if code != int(executor.ExitUsage) {
			t.Fatalf("exit = %d, want 2; stderr = %s", code, stderr)
		}
		if stdout != "" {
			t.Fatalf("stdout = %q, want empty", stdout)
		}
		if !strings.Contains(stderr, "parse configuration") {
			t.Fatalf("stderr = %q", stderr)
		}
	})

	t.Run("empty explicit path", func(t *testing.T) {
		code, _, stderr := runCLI(
			t, nil,
			"problem", "P1001", "--config", "",
		)
		if code != int(executor.ExitUsage) {
			t.Fatalf("exit = %d, want 2; stderr = %s", code, stderr)
		}
		if !strings.Contains(stderr, "--config requires a non-empty path") {
			t.Fatalf("stderr = %q", stderr)
		}
	})
}

func TestCoverageRunWithStreamsGenerateErrors(t *testing.T) {
	t.Run("submit without a saved session text mode", func(t *testing.T) {
		configPath := cmdCovWriteConfig(t)
		code, stdout, stderr := runCLI(
			t, nil,
			"submit", "P1001", "--config", configPath,
			"--code", "int main() {}",
		)
		if code != int(executor.ExitAuthentication) {
			t.Fatalf("exit = %d, want 3; stderr = %s", code, stderr)
		}
		if stdout != "" {
			t.Fatalf("stdout = %q, want empty", stdout)
		}
		if !strings.Contains(stderr, "no saved session") {
			t.Fatalf("stderr = %q", stderr)
		}
	})
}

func TestCoverageRunWithStreamsSuccess(t *testing.T) {
	t.Run("version", func(t *testing.T) {
		code, stdout, stderr := runCLI(t, nil, "version")
		if code != int(executor.ExitSuccess) {
			t.Fatalf("exit = %d, want 0; stderr = %s", code, stderr)
		}
		if !strings.Contains(stdout, executor.Version) {
			t.Fatalf("stdout = %q, want version %q", stdout, executor.Version)
		}
		if stderr != "" {
			t.Fatalf("stderr = %q, want empty", stderr)
		}
	})

	t.Run("help", func(t *testing.T) {
		code, stdout, stderr := runCLI(t, nil, "help")
		if code != int(executor.ExitSuccess) {
			t.Fatalf("exit = %d, want 0; stderr = %s", code, stderr)
		}
		if !strings.Contains(stdout, "Usage") {
			t.Fatalf("stdout = %q, want usage text", stdout)
		}
	})

	t.Run("config path", func(t *testing.T) {
		configHome := t.TempDir()
		t.Setenv("XDG_CONFIG_HOME", configHome)
		t.Setenv("HOME", t.TempDir())

		code, stdout, stderr := runCLI(t, nil, "config", "path", "--json")
		if code != int(executor.ExitSuccess) {
			t.Fatalf("exit = %d, want 0; stderr = %s", code, stderr)
		}
		var result struct {
			OK   bool `json:"ok"`
			Data struct {
				Path string `json:"path"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(stdout), &result); err != nil {
			t.Fatalf("decode result: %v", err)
		}
		wantPath, err := configuration.DefaultPath()
		if err != nil {
			t.Fatalf("resolve default path: %v", err)
		}
		if !result.OK || result.Data.Path != wantPath {
			t.Fatalf("config path result = %+v, want %q", result, wantPath)
		}
	})

	t.Run("logout with the file provider", func(t *testing.T) {
		configPath := cmdCovWriteConfig(t)
		code, stdout, stderr := runCLI(t, nil, "logout", "--config", configPath)
		if code != int(executor.ExitSuccess) {
			t.Fatalf("exit = %d, want 0; stderr = %s", code, stderr)
		}
		if !strings.Contains(stdout, "Removed the saved session for profile default.") {
			t.Fatalf("stdout = %q", stdout)
		}
		if stderr != "" {
			t.Fatalf("stderr = %q, want empty", stderr)
		}
	})
}
