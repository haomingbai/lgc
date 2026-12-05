// Package executor runs exactly one prepared LGC command.
package executor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/haomingbai/lgc/cmd/internal/resources"
	"github.com/haomingbai/lgc/lib/domain"
)

// schemaVersion is the structured-result envelope version.
const schemaVersion = 1

// Version is the LGC release version reported by "lgc version". Release builds
// may override it at link time with -ldflags "-X .../executor.Version=...".
var Version = "0.2.0-dev"

// ExitCode is the stable process exit category.
type ExitCode int

const (
	ExitSuccess            ExitCode = 0
	ExitInternal           ExitCode = 1
	ExitUsage              ExitCode = 2
	ExitAuthentication     ExitCode = 3
	ExitSubmission         ExitCode = 4
	ExitObservationTimeout ExitCode = 5
)

// ErrorInfo is the safe error portion of the structured result.
type ErrorInfo struct {
	Category string `json:"category"`
	Message  string `json:"message"`
}

// Result is the versioned machine-readable command result.
type Result struct {
	SchemaVersion int        `json:"schema_version"`
	Command       string     `json:"command"`
	OK            bool       `json:"ok"`
	Data          any        `json:"data,omitempty"`
	Error         *ErrorInfo `json:"error,omitempty"`
}

// Executor owns command workflow execution, output, and exit classification.
type Executor struct {
	output io.Writer
	stderr io.Writer
	stdin  io.Reader
}

// NewExecutor creates one executor with a single structured-output writer.
func NewExecutor(output io.Writer) *Executor {
	return NewExecutorWithStreams(output, io.Discard, os.Stdin)
}

// NewExecutorWithStreams creates one executor with explicit output and input
// streams. Diagnostics and prompts are written to stderr; structured output is
// written only to stdout.
func NewExecutorWithStreams(output, stderr io.Writer, stdin io.Reader) *Executor {
	if output == nil {
		output = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	if stdin == nil {
		stdin = os.Stdin
	}
	return &Executor{output: output, stderr: stderr, stdin: stdin}
}

// WriteError emits a failure produced before command execution using the same
// JSON envelope or stderr diagnostic format as Execute.
func (e *Executor) WriteError(
	command string,
	jsonOutput bool,
	err error,
) (Result, ExitCode) {
	if err == nil {
		return Result{
			SchemaVersion: schemaVersion,
			Command:       command,
			OK:            true,
		}, ExitSuccess
	}
	result := Result{
		SchemaVersion: schemaVersion,
		Command:       command,
		OK:            false,
		Error: &ErrorInfo{
			Category: errorCategory(err),
			Message:  err.Error(),
		},
	}
	if jsonOutput {
		if writeErr := e.writeJSON(result); writeErr != nil {
			return result, ExitInternal
		}
	} else {
		e.writeDiagnostic(err)
	}
	return result, ExitCodeForError(err)
}

// Execute runs the selected workflow against an already-generated bundle.
func (e *Executor) Execute(
	ctx context.Context,
	bundle *resources.ExecutionResources,
) (Result, ExitCode) {
	if bundle == nil {
		return e.WriteError("", true, internalError("missing execution resources"))
	}
	// The executor owns bundle cleanup on every path. Close is idempotent, so
	// the process entry point may also defer it defensively.
	defer func() {
		_ = bundle.Close()
	}()

	data, runErr := e.run(ctx, bundle)
	result := Result{
		SchemaVersion: schemaVersion,
		Command:       bundle.Command,
		OK:            runErr == nil,
		Data:          data,
	}
	if runErr != nil {
		result.Error = &ErrorInfo{
			Category: errorCategory(runErr),
			Message:  runErr.Error(),
		}
	}

	if bundle.OutputJSON {
		if err := e.writeJSON(result); err != nil {
			return result, ExitInternal
		}
	} else {
		if data != nil {
			e.writeText(data)
		}
		if runErr != nil {
			e.writeDiagnostic(runErr)
		}
	}

	if runErr != nil {
		return result, ExitCodeForError(runErr)
	}
	return result, ExitSuccess
}

func (e *Executor) writeJSON(result Result) error {
	encoder := json.NewEncoder(e.output)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(result); err != nil {
		fmt.Fprintf(e.stderr, "lgc: write result: %v\n", err)
		return err
	}
	return nil
}

func (e *Executor) writeDiagnostic(err error) {
	fmt.Fprintf(e.stderr, "lgc: %v\n", err)
}

func (e *Executor) progress(format string, args ...any) {
	fmt.Fprintf(e.stderr, "lgc: "+format+"\n", args...)
}

func (e *Executor) warning(format string, args ...any) {
	fmt.Fprintf(e.stderr, "lgc: warning: "+format+"\n", args...)
}

// ExitCodeForError maps stable error categories to process exit status.
func ExitCodeForError(err error) ExitCode {
	if err == nil {
		return ExitSuccess
	}
	switch {
	case errors.Is(err, domain.ErrUsage):
		return ExitUsage
	case errors.Is(err, domain.ErrUnauthenticated),
		errors.Is(err, domain.ErrPlugin),
		errors.Is(err, domain.ErrCaptchaRequired):
		return ExitAuthentication
	case errors.Is(err, domain.ErrSubmissionRejected),
		errors.Is(err, domain.ErrMalformedUpstream),
		errors.Is(err, domain.ErrInvalidLanguage),
		errors.Is(err, domain.ErrO2Unsupported):
		return ExitSubmission
	case errors.Is(err, domain.ErrJudgeTimeout):
		return ExitObservationTimeout
	default:
		return ExitInternal
	}
}

func errorCategory(err error) string {
	switch {
	case errors.Is(err, domain.ErrUsage):
		return "usage"
	case errors.Is(err, domain.ErrUnauthenticated):
		return "unauthenticated"
	case errors.Is(err, domain.ErrPlugin):
		return "plugin"
	case errors.Is(err, domain.ErrCaptchaRequired):
		return "captcha_required"
	case errors.Is(err, domain.ErrInvalidLanguage):
		return "invalid_language"
	case errors.Is(err, domain.ErrO2Unsupported):
		return "o2_unsupported"
	case errors.Is(err, domain.ErrSubmissionRejected):
		return "submission_rejected"
	case errors.Is(err, domain.ErrMalformedUpstream):
		return "malformed_upstream"
	case errors.Is(err, domain.ErrJudgeTimeout):
		return "judge_timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline_exceeded"
	default:
		return "internal"
	}
}
