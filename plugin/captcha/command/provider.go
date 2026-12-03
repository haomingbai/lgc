// Package command provides the external-command CAPTCHA solver.
package command

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/haomingbai/lgc/lib/captcha"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

const (
	// ProviderID is the stable configuration identifier for this provider.
	ProviderID = "lgc.captcha.command"
	// APIVersion is the extension API version implemented by this provider.
	APIVersion = 1

	imagePlaceholder       = "{image}"
	defaultCaptureBytes    = 4096
	defaultTimeout         = 20 * time.Second
	maxCaptureBytes        = 16 << 20
	maxChallengeImageBytes = 8 << 20
	waitDelay              = 2 * time.Second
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

// Provider registers the external-command CAPTCHA solver.
type Provider struct{}

// NewProvider creates the bundled provider entry point.
func NewProvider() *Provider {
	return &Provider{}
}

// Descriptor returns the provider compatibility identity.
func (*Provider) Descriptor() port.Descriptor {
	return port.Descriptor{
		ID:         ProviderID,
		Version:    "0.0.0",
		APIVersion: APIVersion,
		Kind:       port.ProviderCaptcha,
	}
}

// Register registers the provider's typed factory.
func (p *Provider) Register(ctx context.Context, registrar port.Registrar) error {
	const operation = "register " + ProviderID
	if registrar == nil {
		return domain.Wrap(domain.ErrPlugin, operation, errors.New("registrar is nil"))
	}
	if err := contextError(ctx); err != nil {
		return domain.Wrap(domain.ErrPlugin, operation, err)
	}
	return registrar.RegisterCaptcha(p.Descriptor(), NewSolver)
}

// NewSolver opens one configured external-command solver.
func NewSolver(
	ctx context.Context,
	providerConfig port.ProviderConfig,
) (port.CaptchaSolver, error) {
	const operation = "captcha command open"
	if err := contextError(ctx); err != nil {
		return nil, domain.Wrap(domain.ErrPlugin, operation, err)
	}
	config, err := decodeConfig(providerConfig)
	if err != nil {
		return nil, domain.Wrap(domain.ErrPlugin, operation, err)
	}
	resolved, err := exec.LookPath(config.Executable)
	if err != nil {
		return nil, domain.Wrap(
			domain.ErrPlugin,
			operation,
			fmt.Errorf("resolve executable: %w", err),
		)
	}
	config.Executable = resolved
	return &Solver{config: config}, nil
}

// Solver implements the command-based CAPTCHA capability.
type Solver struct {
	config Config
}

// Solve sends one fetched challenge to the configured trusted program.
func (s *Solver) Solve(
	ctx context.Context,
	challenge domain.CaptchaChallenge,
) (string, error) {
	const operation = "captcha command solve"
	if ctx == nil {
		ctx = context.Background()
	}
	if len(challenge.Image) == 0 {
		return "", domain.Wrap(
			domain.ErrCaptchaRequired,
			operation,
			errors.New("challenge image is empty"),
		)
	}
	if len(challenge.Image) > maxChallengeImageBytes {
		return "", domain.Wrap(
			domain.ErrCaptchaRequired,
			operation,
			errors.New("challenge image exceeds the supported bound"),
		)
	}

	runCtx, cancel := context.WithTimeout(ctx, s.config.Timeout)
	defer cancel()

	directory, err := os.MkdirTemp("", "lgc-captcha-*")
	if err != nil {
		return "", domain.Wrap(domain.ErrCaptchaRequired, operation, err)
	}
	defer func() {
		_ = os.RemoveAll(directory)
	}()
	if err := os.Chmod(directory, 0o700); err != nil {
		return "", domain.Wrap(domain.ErrCaptchaRequired, operation, err)
	}

	imagePath, err := filepath.Abs(filepath.Join(directory, "captcha"+imageExtension(challenge.MediaType)))
	if err != nil {
		return "", domain.Wrap(domain.ErrCaptchaRequired, operation, err)
	}
	if err := os.WriteFile(imagePath, challenge.Image, 0o600); err != nil {
		return "", domain.Wrap(domain.ErrCaptchaRequired, operation, err)
	}
	// WriteFile honors the process umask; enforce the intended mode exactly.
	if err := os.Chmod(imagePath, 0o600); err != nil {
		return "", domain.Wrap(domain.ErrCaptchaRequired, operation, err)
	}

	arguments := make([]string, len(s.config.Args))
	for index, argument := range s.config.Args {
		if argument == imagePlaceholder {
			arguments[index] = imagePath
			continue
		}
		arguments[index] = argument
	}

	command := exec.CommandContext(runCtx, s.config.Executable, arguments...)
	configureProcessGroup(command)
	command.Cancel = func() error {
		return killProcess(command)
	}
	command.WaitDelay = waitDelay
	if s.config.WorkingDir != "" {
		command.Dir = s.config.WorkingDir
	}
	command.Env = childEnvironment(s.config.EnvAllowlist)
	stdout := &boundedBuffer{limit: s.config.MaxStdoutBytes}
	stderr := &boundedBuffer{limit: s.config.MaxStderrBytes}
	command.Stdout = stdout
	command.Stderr = stderr

	runErr := command.Run()
	if runErr != nil {
		if runCtx.Err() != nil {
			return "", domain.Wrap(domain.ErrCaptchaRequired, operation, contextCause(ctx, runCtx))
		}
		return "", domain.Wrap(domain.ErrCaptchaRequired, operation, safeRunError(runErr))
	}
	if stdout.overflow {
		return "", domain.Wrap(
			domain.ErrCaptchaRequired,
			operation,
			errors.New("solver output exceeds the configured bound"),
		)
	}

	answer, err := captcha.NormalizeAnswer(stdout.String(), int(s.config.MaxStdoutBytes))
	if err != nil {
		return "", domain.Wrap(domain.ErrCaptchaRequired, operation, err)
	}
	return answer, nil
}

func contextCause(parent, run context.Context) error {
	if parent.Err() != nil {
		return parent.Err()
	}
	return run.Err()
}

func safeRunError(err error) error {
	var exitError *exec.ExitError
	if errors.As(err, &exitError) {
		return fmt.Errorf("solver exited with status %d", exitError.ExitCode())
	}
	var startError *exec.Error
	if errors.As(err, &startError) {
		return errors.New("solver could not be started")
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		return errors.New("solver left descendant processes behind")
	}
	return errors.New("solver failed")
}

func imageExtension(mediaType string) string {
	parsed, _, err := mime.ParseMediaType(strings.TrimSpace(mediaType))
	if err != nil {
		return ""
	}
	if parsed == "image/jpeg" {
		return ".jpg"
	}
	return ""
}

func childEnvironment(allowlist []string) []string {
	environment := make([]string, 0, len(allowlist))
	for _, name := range allowlist {
		value, present := os.LookupEnv(name)
		if present {
			environment = append(environment, name+"="+value)
		}
	}
	return environment
}

// boundedBuffer captures at most limit bytes and records whether more data was
// discarded. It never blocks the child by returning an error from Write.
type boundedBuffer struct {
	buffer   bytes.Buffer
	limit    int64
	overflow bool
}

func (b *boundedBuffer) Write(data []byte) (int, error) {
	if b.limit <= 0 {
		b.overflow = true
		return len(data), nil
	}
	remaining := b.limit - int64(b.buffer.Len())
	if remaining <= 0 {
		b.overflow = true
		return len(data), nil
	}
	if int64(len(data)) > remaining {
		_, _ = b.buffer.Write(data[:int(remaining)])
		b.overflow = true
		return len(data), nil
	}
	_, _ = b.buffer.Write(data)
	return len(data), nil
}

func (b *boundedBuffer) String() string {
	return b.buffer.String()
}

type durationConfig struct {
	time.Duration
}

func (d *durationConfig) UnmarshalJSON(data []byte) error {
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return errors.New(`duration must be a string such as "20s"`)
	}
	parsed, err := time.ParseDuration(text)
	if err != nil {
		return fmt.Errorf("invalid duration: %w", err)
	}
	d.Duration = parsed
	return nil
}

func decodeConfig(providerConfig port.ProviderConfig) (Config, error) {
	var wire struct {
		Executable     string          `json:"executable"`
		Args           []string        `json:"args"`
		Timeout        *durationConfig `json:"timeout"`
		WorkingDir     string          `json:"working_dir"`
		EnvAllowlist   []string        `json:"env_allowlist"`
		MaxStdoutBytes *int64          `json:"max_stdout_bytes"`
		MaxStderrBytes *int64          `json:"max_stderr_bytes"`
	}
	if len(providerConfig) > 0 {
		raw, err := json.Marshal(providerConfig)
		if err != nil {
			return Config{}, fmt.Errorf("encode provider configuration: %w", err)
		}
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&wire); err != nil {
			return Config{}, fmt.Errorf("decode provider configuration: %w", err)
		}
	}

	config := Config{
		Executable:   wire.Executable,
		Args:         append([]string(nil), wire.Args...),
		Timeout:      defaultTimeout,
		WorkingDir:   wire.WorkingDir,
		EnvAllowlist: append([]string(nil), wire.EnvAllowlist...),
	}
	if strings.TrimSpace(config.Executable) == "" {
		return Config{}, errors.New("executable is required")
	}
	if strings.ContainsRune(config.Executable, 0) {
		return Config{}, errors.New("executable contains an invalid character")
	}
	if wire.Timeout != nil {
		if wire.Timeout.Duration <= 0 {
			return Config{}, errors.New("timeout must be a positive duration")
		}
		config.Timeout = wire.Timeout.Duration
	}
	count := 0
	for _, argument := range config.Args {
		if argument == imagePlaceholder {
			count++
		}
	}
	if len(config.Args) == 0 {
		return Config{}, errors.New("args is required")
	}
	if count != 1 {
		return Config{}, fmt.Errorf("args must contain exactly one %q argument", imagePlaceholder)
	}
	config.MaxStdoutBytes = defaultCaptureBytes
	if wire.MaxStdoutBytes != nil {
		if *wire.MaxStdoutBytes <= 0 {
			return Config{}, errors.New("max_stdout_bytes must be positive")
		}
		if *wire.MaxStdoutBytes > maxCaptureBytes {
			return Config{}, errors.New("max_stdout_bytes is unreasonably large")
		}
		config.MaxStdoutBytes = *wire.MaxStdoutBytes
	}
	config.MaxStderrBytes = defaultCaptureBytes
	if wire.MaxStderrBytes != nil {
		if *wire.MaxStderrBytes <= 0 {
			return Config{}, errors.New("max_stderr_bytes must be positive")
		}
		if *wire.MaxStderrBytes > maxCaptureBytes {
			return Config{}, errors.New("max_stderr_bytes is unreasonably large")
		}
		config.MaxStderrBytes = *wire.MaxStderrBytes
	}

	if config.WorkingDir != "" {
		if strings.ContainsRune(config.WorkingDir, 0) {
			return Config{}, errors.New("working_dir contains an invalid character")
		}
		info, err := os.Stat(config.WorkingDir)
		if err != nil {
			return Config{}, fmt.Errorf("working_dir: %w", err)
		}
		if !info.IsDir() {
			return Config{}, errors.New("working_dir is not a directory")
		}
	}
	for _, name := range config.EnvAllowlist {
		if name == "" || strings.ContainsAny(name, "=\x00") {
			return Config{}, errors.New("env_allowlist contains an invalid variable name")
		}
	}
	return config, nil
}

func contextError(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	return ctx.Err()
}

var (
	_ port.Provider      = (*Provider)(nil)
	_ port.CaptchaSolver = (*Solver)(nil)
)
