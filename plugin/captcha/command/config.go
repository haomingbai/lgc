package command

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/haomingbai/lgc/lib/port"
	"github.com/haomingbai/lgc/plugin/internal/pluginutil"
)

// Config contains the external-command solver settings.
type Config struct {
	Executable     string        `json:"executable"`
	Args           []string      `json:"args"`
	Timeout        time.Duration `json:"timeout"`
	WorkingDir     string        `json:"working_dir"`
	EnvAllowlist   []string      `json:"env_allowlist"`
	MaxStdoutBytes int64         `json:"max_stdout_bytes"`
	MaxStderrBytes int64         `json:"max_stderr_bytes"`
}

type configWire struct {
	Executable     string               `json:"executable"`
	Args           []string             `json:"args"`
	Timeout        *pluginutil.Duration `json:"timeout"`
	WorkingDir     string               `json:"working_dir"`
	EnvAllowlist   []string             `json:"env_allowlist"`
	MaxStdoutBytes *int64               `json:"max_stdout_bytes"`
	MaxStderrBytes *int64               `json:"max_stderr_bytes"`
}

func decodeConfig(providerConfig port.ProviderConfig) (Config, error) {
	var wire configWire
	if err := pluginutil.DecodeStrict(providerConfig, &wire); err != nil {
		return Config{}, err
	}
	if err := validateExecutable(wire.Executable); err != nil {
		return Config{}, err
	}
	if err := validateArgs(wire.Args); err != nil {
		return Config{}, err
	}
	if strings.ContainsRune(wire.WorkingDir, 0) {
		return Config{}, errors.New("working_dir contains an invalid character")
	}
	if err := validateEnvAllowlist(wire.EnvAllowlist); err != nil {
		return Config{}, err
	}

	timeout := defaultTimeout
	if wire.Timeout != nil {
		if wire.Timeout.Duration <= 0 {
			return Config{}, errors.New("timeout must be a positive duration")
		}
		timeout = wire.Timeout.Duration
	}
	maxStdout, err := validateCaptureBound(wire.MaxStdoutBytes, "max_stdout_bytes")
	if err != nil {
		return Config{}, err
	}
	maxStderr, err := validateCaptureBound(wire.MaxStderrBytes, "max_stderr_bytes")
	if err != nil {
		return Config{}, err
	}

	return Config{
		Executable:     wire.Executable,
		Args:           append([]string(nil), wire.Args...),
		Timeout:        timeout,
		WorkingDir:     wire.WorkingDir,
		EnvAllowlist:   append([]string(nil), wire.EnvAllowlist...),
		MaxStdoutBytes: maxStdout,
		MaxStderrBytes: maxStderr,
	}, nil
}

func validateExecutable(executable string) error {
	if strings.TrimSpace(executable) == "" {
		return errors.New("executable is required")
	}
	if strings.ContainsRune(executable, 0) {
		return errors.New("executable contains an invalid character")
	}
	return nil
}

func validateArgs(args []string) error {
	if len(args) == 0 {
		return errors.New("args is required")
	}
	count := 0
	for _, argument := range args {
		if argument == imagePlaceholder {
			count++
		}
	}
	if count != 1 {
		return fmt.Errorf("args must contain exactly one %q argument", imagePlaceholder)
	}
	return nil
}

func validateCaptureBound(value *int64, field string) (int64, error) {
	if value == nil {
		return defaultCaptureBytes, nil
	}
	if *value <= 0 {
		return 0, fmt.Errorf("%s must be positive", field)
	}
	if *value > maxCaptureBytes {
		return 0, fmt.Errorf("%s is unreasonably large", field)
	}
	return *value, nil
}

func validateEnvAllowlist(allowlist []string) error {
	for _, name := range allowlist {
		if name == "" || strings.ContainsAny(name, "=\x00") {
			return errors.New("env_allowlist contains an invalid variable name")
		}
	}
	return nil
}

func validateWorkingDir(path string) error {
	if path == "" {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("working_dir: %w", err)
	}
	if !info.IsDir() {
		return errors.New("working_dir is not a directory")
	}
	return nil
}
