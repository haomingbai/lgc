package command

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"mime"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/haomingbai/lgc/lib/captcha"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/plugin/internal/pluginutil"
)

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

	imagePath, err := writeChallengeFile(directory, challenge)
	if err != nil {
		return "", domain.Wrap(domain.ErrCaptchaRequired, operation, err)
	}

	output, err := s.runSolverProcess(ctx, runCtx, imagePath)
	if err != nil {
		return "", domain.Wrap(domain.ErrCaptchaRequired, operation, err)
	}
	answer, err := captcha.NormalizeAnswer(output, int(s.config.MaxStdoutBytes))
	if err != nil {
		return "", domain.Wrap(domain.ErrCaptchaRequired, operation, err)
	}
	return answer, nil
}

func writeChallengeFile(directory string, challenge domain.CaptchaChallenge) (string, error) {
	if err := os.Chmod(directory, 0o700); err != nil {
		return "", err
	}
	imagePath, err := filepath.Abs(filepath.Join(directory, "captcha"+imageExtension(challenge.MediaType)))
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(imagePath, challenge.Image, 0o600); err != nil {
		return "", err
	}
	// WriteFile honors the process umask; enforce the intended mode exactly.
	if err := os.Chmod(imagePath, 0o600); err != nil {
		return "", err
	}
	return imagePath, nil
}

func (s *Solver) runSolverProcess(
	parentCtx, runCtx context.Context,
	imagePath string,
) (string, error) {
	command := exec.CommandContext(runCtx, s.config.Executable, substituteArgs(s.config.Args, imagePath)...)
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

	if err := command.Run(); err != nil {
		if runCtx.Err() != nil {
			return "", pluginutil.ContextCause(parentCtx, runCtx)
		}
		return "", safeRunError(err)
	}
	if stdout.overflow {
		return "", errors.New("solver output exceeds the configured bound")
	}
	return stdout.String(), nil
}

func substituteArgs(template []string, imagePath string) []string {
	arguments := make([]string, len(template))
	for index, argument := range template {
		if argument == imagePlaceholder {
			arguments[index] = imagePath
			continue
		}
		arguments[index] = argument
	}
	return arguments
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
	switch parsed {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	default:
		return ""
	}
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
