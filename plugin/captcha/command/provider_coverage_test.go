package command

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

// captchaCommandRegistrar records the typed factory registered by Provider.
type captchaCommandRegistrar struct {
	descriptor port.Descriptor
	factory    port.CaptchaFactory
	calls      int
}

func (r *captchaCommandRegistrar) RegisterCaptcha(
	descriptor port.Descriptor,
	factory port.CaptchaFactory,
) error {
	r.calls++
	r.descriptor = descriptor
	r.factory = factory
	return nil
}

func (*captchaCommandRegistrar) RegisterSessionStore(port.Descriptor, port.SessionStoreFactory) error {
	return errors.New("unexpected session store registration")
}

func (*captchaCommandRegistrar) RegisterRecordUpdateSource(port.Descriptor, port.RecordUpdateSourceFactory) error {
	return errors.New("unexpected record update registration")
}

func (*captchaCommandRegistrar) RegisterProblemLoader(port.Descriptor, port.ProblemLoaderFactory) error {
	return errors.New("unexpected problem loader registration")
}

func TestCoverageRegisterNilRegistrar(t *testing.T) {
	err := NewProvider().Register(context.Background(), nil)
	if !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("error = %v, want ErrPlugin", err)
	}
	if !strings.Contains(err.Error(), "registrar is nil") {
		t.Fatalf("error = %v, want registrar diagnostic", err)
	}
}

func TestCoverageRegisterDescriptorAndFactory(t *testing.T) {
	provider := NewProvider()
	descriptor := provider.Descriptor()
	if descriptor.ID != ProviderID || descriptor.APIVersion != APIVersion ||
		descriptor.Kind != port.ProviderCaptcha {
		t.Fatalf("descriptor = %+v", descriptor)
	}

	registrar := &captchaCommandRegistrar{}
	if err := provider.Register(nil, registrar); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if registrar.calls != 1 {
		t.Fatalf("registration calls = %d, want 1", registrar.calls)
	}
	if registrar.descriptor.ID != ProviderID {
		t.Fatalf("registered descriptor = %+v", registrar.descriptor)
	}
	if registrar.factory == nil {
		t.Fatal("registered factory is nil")
	}

	solver, err := registrar.factory(context.Background(), testConfig(t, map[string]any{
		"executable": "/bin/sh",
		"args":       []any{"-c", "printf abcd", "{image}"},
		"timeout":    "5s",
	}))
	if err != nil {
		t.Fatalf("factory: %v", err)
	}
	answer, err := solver.Solve(context.Background(), challenge())
	if err != nil {
		t.Fatalf("Solve through factory: %v", err)
	}
	if answer != "abcd" {
		t.Fatalf("answer = %q", answer)
	}
}

func TestCoverageRegisterRejectsCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	registrar := &captchaCommandRegistrar{}
	err := NewProvider().Register(ctx, registrar)
	if !errors.Is(err, domain.ErrPlugin) || !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want ErrPlugin and context canceled", err)
	}
	if registrar.calls != 0 {
		t.Fatalf("registration calls = %d, want 0", registrar.calls)
	}
}

func TestCoverageNewSolverRejectsCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := NewSolver(ctx, testConfig(t, map[string]any{
		"executable": "/bin/sh",
		"args":       []any{"{image}"},
	}))
	if !errors.Is(err, domain.ErrPlugin) || !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want ErrPlugin and context canceled", err)
	}
}

func TestCoverageProviderValidateAndDefaultConfig(t *testing.T) {
	provider := NewProvider()
	if defaults := provider.DefaultConfig(); defaults != nil {
		t.Fatalf("DefaultConfig() = %v, want nil", defaults)
	}

	valid := testConfig(t, map[string]any{
		"executable":       "/definitely/nonexistent/solver",
		"args":             []any{"--file", "{image}"},
		"working_dir":      "/definitely/nonexistent/dir",
		"timeout":          "10s",
		"max_stdout_bytes": 1024,
		"max_stderr_bytes": 1024,
		"env_allowlist":    []any{"PATH"},
	})
	if err := provider.ValidateConfig(valid); err != nil {
		t.Fatalf("ValidateConfig(valid schema) = %v, want nil", err)
	}

	if err := provider.ValidateConfig(nil); err == nil {
		t.Fatal("ValidateConfig(nil) accepted empty config")
	}
	if err := provider.ValidateConfig(testConfig(t, map[string]any{
		"executable": "/bin/sh",
		"args":       []any{"{image}"},
		"unknown":    true,
	})); err == nil {
		t.Fatal("ValidateConfig accepted unknown field")
	}
}

func TestCoverageDecodeEmptyConfig(t *testing.T) {
	if _, err := decodeConfig(nil); err == nil ||
		!strings.Contains(err.Error(), "executable is required") {
		t.Fatalf("decodeConfig(nil) error = %v, want executable diagnostic", err)
	}
	if _, err := NewSolver(context.Background(), nil); !errors.Is(err, domain.ErrPlugin) {
		t.Fatalf("NewSolver(nil config) error = %v, want ErrPlugin", err)
	}
}

func TestCoverageDecodeInvalidRawConfig(t *testing.T) {
	config := port.ProviderConfig{"executable": json.RawMessage("not-json")}
	if _, err := decodeConfig(config); err == nil ||
		!strings.Contains(err.Error(), "encode provider configuration") {
		t.Fatalf("decodeConfig error = %v, want encode diagnostic", err)
	}
}

func TestCoverageConfigRejectsInvalidDocuments(t *testing.T) {
	workingDirFile := filepath.Join(t.TempDir(), "regular-file")
	if err := os.WriteFile(workingDirFile, nil, 0o600); err != nil {
		t.Fatalf("write working dir file: %v", err)
	}

	base := func() map[string]any {
		return map[string]any{
			"executable": "/bin/sh",
			"args":       []any{"{image}"},
			"timeout":    "5s",
		}
	}
	cases := []struct {
		name   string
		mutate func(map[string]any)
		want   string
	}{
		{"blank executable", func(v map[string]any) { v["executable"] = "   " }, "executable is required"},
		{"nul executable", func(v map[string]any) { v["executable"] = "/bin/sh\x00evil" }, "invalid character"},
		{"missing args", func(v map[string]any) { delete(v, "args") }, "args is required"},
		{"empty args", func(v map[string]any) { v["args"] = []any{} }, "args is required"},
		{"numeric timeout", func(v map[string]any) { v["timeout"] = 5 }, "duration must be a string"},
		{"malformed timeout", func(v map[string]any) { v["timeout"] = "soon" }, "invalid duration"},
		{"huge stdout bound", func(v map[string]any) { v["max_stdout_bytes"] = maxCaptureBytes + 1 }, "max_stdout_bytes is unreasonably large"},
		{"zero stderr bound", func(v map[string]any) { v["max_stderr_bytes"] = 0 }, "max_stderr_bytes must be positive"},
		{"negative stderr bound", func(v map[string]any) { v["max_stderr_bytes"] = -1 }, "max_stderr_bytes must be positive"},
		{"huge stderr bound", func(v map[string]any) { v["max_stderr_bytes"] = maxCaptureBytes + 1 }, "max_stderr_bytes is unreasonably large"},
		{"nul working dir", func(v map[string]any) { v["working_dir"] = "bad\x00dir" }, "working_dir contains an invalid character"},
		{"file working dir", func(v map[string]any) { v["working_dir"] = workingDirFile }, "working_dir is not a directory"},
		{"empty env name", func(v map[string]any) { v["env_allowlist"] = []any{""} }, "env_allowlist contains an invalid variable name"},
		{"env name with equals", func(v map[string]any) { v["env_allowlist"] = []any{"A=B"} }, "env_allowlist contains an invalid variable name"},
		{"env name with nul", func(v map[string]any) { v["env_allowlist"] = []any{"A\x00B"} }, "env_allowlist contains an invalid variable name"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			values := base()
			testCase.mutate(values)
			_, err := NewSolver(context.Background(), testConfig(t, values))
			if !errors.Is(err, domain.ErrPlugin) {
				t.Fatalf("error = %v, want ErrPlugin", err)
			}
			if !strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("error = %v, want %q", err, testCase.want)
			}
		})
	}
}

func TestCoverageConfigAcceptsWorkingDirAndBounds(t *testing.T) {
	directory := t.TempDir()
	config, err := decodeConfig(testConfig(t, map[string]any{
		"executable":       "/bin/sh",
		"args":             []any{"{image}"},
		"timeout":          "2s",
		"working_dir":      directory,
		"env_allowlist":    []any{"HOME"},
		"max_stdout_bytes": 8,
		"max_stderr_bytes": 16,
	}))
	if err != nil {
		t.Fatalf("decodeConfig: %v", err)
	}
	if config.WorkingDir != directory {
		t.Fatalf("WorkingDir = %q, want %q", config.WorkingDir, directory)
	}
	if config.MaxStdoutBytes != 8 || config.MaxStderrBytes != 16 {
		t.Fatalf("bounds = %d/%d", config.MaxStdoutBytes, config.MaxStderrBytes)
	}
}

func TestCoverageImageExtensionInvalidMediaType(t *testing.T) {
	if got := imageExtension("image/jpeg; charset"); got != "" {
		t.Fatalf("imageExtension(invalid) = %q, want empty", got)
	}
}

func TestCoverageChildEnvironmentSkipsUnsetNames(t *testing.T) {
	const name = "LGC_CAPTCHA_COVERAGE_DEFINITELY_UNSET"
	previous, present := os.LookupEnv(name)
	if err := os.Unsetenv(name); err != nil {
		t.Fatalf("unset environment: %v", err)
	}
	t.Cleanup(func() {
		if present {
			_ = os.Setenv(name, previous)
			return
		}
		_ = os.Unsetenv(name)
	})

	environment := childEnvironment([]string{name})
	if environment == nil {
		t.Fatal("environment must be non-nil to prevent inheritance")
	}
	if len(environment) != 0 {
		t.Fatalf("environment = %v, want empty", environment)
	}
}

func TestCoverageBoundedBufferZeroLimit(t *testing.T) {
	buffer := &boundedBuffer{limit: 0}
	written, err := buffer.Write([]byte("abc"))
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	if written != 3 {
		t.Fatalf("written = %d, want 3", written)
	}
	if !buffer.overflow || buffer.String() != "" {
		t.Fatalf("buffer = %q, overflow = %v", buffer.String(), buffer.overflow)
	}
}

func TestCoverageBoundedBufferAtLimit(t *testing.T) {
	buffer := &boundedBuffer{limit: 4}
	if _, err := buffer.Write([]byte("abcd")); err != nil {
		t.Fatalf("first Write: %v", err)
	}
	if _, err := buffer.Write([]byte("e")); err != nil {
		t.Fatalf("second Write: %v", err)
	}
	if buffer.String() != "abcd" || !buffer.overflow {
		t.Fatalf("buffer = %q, overflow = %v", buffer.String(), buffer.overflow)
	}
}

func TestCoverageSafeRunErrorCategories(t *testing.T) {
	exitCmd := exec.Command("/bin/sh", "-c", "exit 7")
	exitErr := exitCmd.Run()
	if exitErr == nil {
		t.Fatal("expected a non-zero exit error")
	}
	if got := safeRunError(exitErr).Error(); !strings.Contains(got, "status 7") {
		t.Fatalf("exit error = %q, want status", got)
	}

	startErr := &exec.Error{Name: "solver", Err: exec.ErrNotFound}
	if got := safeRunError(startErr).Error(); got != "solver could not be started" {
		t.Fatalf("start error = %q", got)
	}

	if got := safeRunError(exec.ErrWaitDelay).Error(); got != "solver left descendant processes behind" {
		t.Fatalf("wait delay error = %q", got)
	}

	if got := safeRunError(errors.New("boom")).Error(); got != "solver failed" {
		t.Fatalf("generic error = %q", got)
	}
}
