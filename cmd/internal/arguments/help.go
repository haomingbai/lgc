package arguments

import (
	"fmt"
	"strings"
)

const generalHelp = `lgc - a command-line client for Luogu

Usage:
  lgc <command> [options]

Commands:
  login             Authenticate with Luogu and save a session snapshot
  logout            Delete a saved session snapshot
  submit            Submit source code and optionally wait for the result
  problem           Fetch and display a problem statement
  config init       Write the default configuration file
  config show       Print the effective non-secret configuration
  config path       Print the resolved configuration path
  help              Show help for a command
  version           Print the version

Run "lgc help <command>" for command-specific options.
`

// HelpText renders the help message for one command. An empty or unknown topic
// produces the general help message.
//
// Help text is produced from the same flag definitions that the reader uses,
// so the documented options cannot drift from the accepted options.
func HelpText(topic Command) string {
	if topic == "" || topic == CommandHelp {
		var builder strings.Builder
		builder.WriteString(generalHelp)
		builder.WriteString("\nGlobal options:\n")
		if flagSet, _, err := newCommandFlagSet(CommandHelp); err == nil {
			flagSet.SetOutput(&builder)
			flagSet.PrintDefaults()
		}
		return builder.String()
	}

	usage, summary, ok := commandDescription(topic)
	if !ok {
		return HelpText("")
	}

	var builder strings.Builder
	fmt.Fprintf(&builder, "Usage: %s\n\n%s\n", usage, summary)
	if flagSet, _, err := newCommandFlagSet(topic); err == nil {
		builder.WriteString("\nOptions:\n")
		flagSet.SetOutput(&builder)
		flagSet.PrintDefaults()
	}
	return builder.String()
}

func commandDescription(command Command) (string, string, bool) {
	switch command {
	case CommandLogin:
		return "lgc login [options]",
			"Authenticate with Luogu and save a session snapshot.\n" +
				"The password is read from an environment variable, from standard input,\n" +
				"or from a hidden terminal prompt; it is never accepted as a command argument.",
			true
	case CommandLogout:
		return "lgc logout [options]",
			"Delete the saved session snapshot for the configured profile.\n" +
				"Deleting an absent snapshot succeeds.",
			true
	case CommandSubmit:
		return "lgc submit [options] <problem-id>",
			"Submit source code and optionally wait for the judge result.\n" +
				"The problem ID may also be supplied with --problem, and exactly one of\n" +
				"--source, --code, or --stdin supplies the source text.",
			true
	case CommandProblem:
		return "lgc problem [options] <problem-id>",
			"Fetch a problem statement from Luogu and print it.\n" +
				"A saved session is used when present; anonymous access is allowed.",
			true
	case CommandConfig:
		return "lgc config <init|show|path> [options]",
			"Inspect or create the LGC configuration.",
			true
	case CommandConfigInit:
		return "lgc config init [options]",
			"Write the default JSON configuration file.\n" +
				"An existing file is not overwritten unless --force is given.",
			true
	case CommandConfigShow:
		return "lgc config show [options]",
			"Print the effective non-secret configuration as JSON.",
			true
	case CommandConfigPath:
		return "lgc config path [options]",
			"Print the resolved configuration file path.",
			true
	case CommandVersion:
		return "lgc version [options]",
			"Print the LGC version.",
			true
	default:
		return "", "", false
	}
}
