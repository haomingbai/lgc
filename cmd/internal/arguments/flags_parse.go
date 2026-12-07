package arguments

import (
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/pflag"
)

// DetectCommand returns the best-effort command name (such as "submit" or
// "config show") from raw arguments, even when full argument parsing fails.
// Known value-taking flags skip their option values; unknown or non-command
// positionals return "".
func DetectCommand(argv []string) string {
	flagSet, _ := newParserFlagSet()
	var positionals []string
	afterTerminator := false
	for index := 0; index < len(argv); index++ {
		argument := argv[index]
		if !afterTerminator {
			if argument == "--" {
				afterTerminator = true
				continue
			}
			if len(argument) >= 2 && argument[0] == '-' {
				if flagTokenConsumesValue(flagSet, argument) && index+1 < len(argv) {
					index++
				}
				continue
			}
		}
		positionals = append(positionals, argument)
		if len(positionals) == 1 && Command(positionals[0]) != CommandConfig {
			break
		}
		if len(positionals) >= 2 {
			break
		}
	}
	if len(positionals) == 0 {
		return ""
	}
	command, ok := resolveCommand(positionals[0])
	if !ok {
		return ""
	}
	if command == CommandConfig && len(positionals) > 1 {
		if subcommand, ok := configSubcommand(positionals[1]); ok {
			return string(subcommand)
		}
	}
	return string(command)
}

func flagTokenConsumesValue(flagSet *pflag.FlagSet, argument string) bool {
	if strings.HasPrefix(argument, "--") {
		name := argument[2:]
		return strings.IndexByte(name, '=') < 0 && flagTakesValue(flagSet.Lookup(name))
	}
	body := argument[1:]
	name, _, _ := strings.Cut(body, "=")
	if len(name) > 1 && flagSet.Lookup(name) != nil {
		return false
	}
	return shorthandTakesValue(flagSet, body)
}

// HasJSONFlag reports whether raw arguments request JSON output (via --json,
// -j, --raw, or -r) even when full argument parsing fails. Option values and
// tokens after "--" are skipped.
func HasJSONFlag(argv []string) bool {
	flagSet, _ := newParserFlagSet()
	enabled := false
	for index := 0; index < len(argv); index++ {
		argument := argv[index]
		if argument == "--" {
			break
		}
		if len(argument) < 2 || argument[0] != '-' {
			continue
		}
		if strings.HasPrefix(argument, "--") {
			if scanLongJSONFlag(flagSet, argument[2:], &enabled) && index+1 < len(argv) {
				index++
			}
			continue
		}
		if scanShortJSONFlags(flagSet, argument[1:], &enabled) && index+1 < len(argv) {
			index++
		}
	}
	return enabled
}

func scanLongJSONFlag(flagSet *pflag.FlagSet, token string, enabled *bool) bool {
	name, value, hasEquals := strings.Cut(token, "=")
	if name == "json" || name == "raw" {
		if !hasEquals {
			*enabled = true
		} else if parsed, err := strconv.ParseBool(value); err == nil {
			*enabled = parsed
		}
		return false
	}
	if hasEquals {
		return false
	}
	return flagTakesValue(flagSet.Lookup(name))
}

func scanShortJSONFlags(flagSet *pflag.FlagSet, shorthands string, enabled *bool) bool {
	name, _, _ := strings.Cut(shorthands, "=")
	if len(name) > 1 && flagSet.Lookup(name) != nil {
		return false
	}
	for len(shorthands) > 0 {
		ch := shorthands[:1]
		flagValue := flagSet.ShorthandLookup(ch)
		if flagValue == nil {
			return false
		}
		rest := shorthands[1:]
		if value, hasEquals := strings.CutPrefix(rest, "="); hasEquals {
			if ch == "j" || ch == "r" {
				if parsed, err := strconv.ParseBool(value); err == nil {
					*enabled = parsed
				}
			}
			return false
		}
		if flagValue.NoOptDefVal == "" {
			return len(rest) == 0
		}
		if ch == "j" || ch == "r" {
			*enabled = true
		}
		shorthands = rest
	}
	return false
}

// singleDashLongOption reports a single-hyphen token that spells a long
// option, such as "-json". pflag would otherwise read it as a shorthand
// cluster, so the reader rejects the token with an explicit hint. Tokens that
// are values of another option are skipped.
func singleDashLongOption(flagSet *pflag.FlagSet, args []string) string {
	for index := 0; index < len(args); index++ {
		argument := args[index]
		if argument == "--" {
			break
		}
		if len(argument) < 2 || argument[0] != '-' {
			continue
		}
		if strings.HasPrefix(argument, "--") {
			name := argument[2:]
			if strings.IndexByte(name, '=') >= 0 {
				continue
			}
			if flagTakesValue(flagSet.Lookup(name)) && index+1 < len(args) {
				index++
			}
			continue
		}
		body := argument[1:]
		name := body
		if equals := strings.IndexByte(name, '='); equals >= 0 {
			name = name[:equals]
		}
		if len(name) > 1 && flagSet.Lookup(name) != nil {
			return name
		}
		if shorthandTakesValue(flagSet, body) && index+1 < len(args) {
			index++
		}
	}
	return ""
}

func flagTakesValue(flagValue *pflag.Flag) bool {
	return flagValue != nil && flagValue.NoOptDefVal == ""
}

// shorthandTakesValue mirrors pflag's shorthand parsing to decide whether the
// next argument is consumed as a value.
func shorthandTakesValue(flagSet *pflag.FlagSet, shorthands string) bool {
	for len(shorthands) > 0 {
		flagValue := flagSet.ShorthandLookup(string(shorthands[0]))
		if flagValue == nil {
			return false
		}
		rest := shorthands[1:]
		if strings.HasPrefix(rest, "=") {
			return false
		}
		if flagValue.NoOptDefVal == "" {
			return len(rest) == 0
		}
		shorthands = rest
	}
	return false
}

// validateCommandFlags rejects flags that were parsed but do not belong to the
// selected command.
func validateCommandFlags(command Command, set map[string]bool) error {
	flagSet, _, err := newCommandFlagSet(command)
	if err != nil {
		return err
	}
	allowed := make(map[string]bool)
	flagSet.VisitAll(func(flagValue *pflag.Flag) {
		allowed[flagValue.Name] = true
	})
	var unknown []string
	for name := range set {
		if !allowed[name] {
			unknown = append(unknown, "--"+name)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return usageError("%s does not accept %s", command, strings.Join(unknown, ", "))
	}
	return nil
}

func setFlagNames(flagSet *pflag.FlagSet) map[string]bool {
	set := make(map[string]bool)
	flagSet.Visit(func(flagValue *pflag.Flag) {
		set[flagValue.Name] = true
	})
	return set
}

func invalidCommandError(command Command) error {
	return usageError("unsupported command %q", command)
}
