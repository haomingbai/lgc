// Command lgc submits source code to Luogu and observes the judge result.
package main

import (
	"context"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/haomingbai/lgc/cmd/internal/arguments"
	"github.com/haomingbai/lgc/cmd/internal/configuration"
	"github.com/haomingbai/lgc/cmd/internal/executor"
	"github.com/haomingbai/lgc/cmd/internal/resources"
)

func main() {
	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	os.Exit(runWithStreams(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// run executes one command with standard input from the process.
func run(
	ctx context.Context,
	argv []string,
	stdout io.Writer,
	stderr io.Writer,
) int {
	return runWithStreams(ctx, argv, os.Stdin, stdout, stderr)
}

// runWithStreams executes the four-stage pipeline with explicit streams.
func runWithStreams(
	ctx context.Context,
	argv []string,
	stdin io.Reader,
	stdout io.Writer,
	stderr io.Writer,
) int {
	exec := executor.NewExecutorWithStreams(stdout, stderr, stdin)

	invocation, err := arguments.NewReader().Read(argv)
	if err != nil {
		_, exitCode := exec.WriteError(arguments.DetectCommand(argv), arguments.HasJSONFlag(argv), err)
		return int(exitCode)
	}

	command := string(invocation.Command)
	jsonOutput := invocation.OutputMode == arguments.OutputJSON ||
		(invocation.Command == arguments.CommandProblem && invocation.RawProblem)

	registry, err := resources.NewBundledRegistry()
	if err != nil {
		_, exitCode := exec.WriteError(command, jsonOutput, err)
		return int(exitCode)
	}

	configurationValue, err := configuration.NewReader(registry).Read(ctx, invocation)
	if err != nil {
		_, exitCode := exec.WriteError(command, jsonOutput, err)
		return int(exitCode)
	}

	bundle, err := resources.NewGenerator(registry).
		WithStdin(stdin).
		Generate(ctx, invocation, configurationValue)
	if err != nil {
		_, exitCode := exec.WriteError(command, jsonOutput, err)
		return int(exitCode)
	}
	defer bundle.Close()

	_, exitCode := exec.Execute(ctx, bundle)
	return int(exitCode)
}
