// Package platform centralizes per-user configuration and state directory
// policy for the platforms LGC supports.
//
// The configuration location follows the platform convention documented by Go's
// os.UserConfigDir:
//   - Linux/Unix: $XDG_CONFIG_HOME or $HOME/.config
//   - macOS: $HOME/Library/Application Support
//   - Windows: %AppData%
//
// State (session snapshots) is not a configuration document. It uses the XDG
// state directory on Unix, Application Support on macOS, and the local (non-
// roaming) AppData directory on Windows. See docs/design/cmd.md for the
// user-facing table.
package platform

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// Environment contains the environment values that affect user directory
// selection. It is explicit so the policy can be tested for every GOOS on one
// host.
type Environment struct {
	XDGConfigHome  string
	XDGStateHome   string
	Home           string
	LocalAppData   string
	RoamingAppData string
}

// CurrentEnvironment reads the process environment once.
func CurrentEnvironment() Environment {
	return Environment{
		XDGConfigHome:  getenv("XDG_CONFIG_HOME"),
		XDGStateHome:   getenv("XDG_STATE_HOME"),
		Home:           getenv("HOME"),
		LocalAppData:   getenv("LOCALAPPDATA"),
		RoamingAppData: getenv("APPDATA"),
	}
}

var appNamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// ConfigDir returns the per-user configuration directory for app.
func ConfigDir(app string) (string, error) {
	return ConfigDirFor(runtime.GOOS, CurrentEnvironment(), app)
}

// ConfigPath returns the path of one configuration file under ConfigDir.
func ConfigPath(app, filename string) (string, error) {
	if filename == "" || filename != filepath.Base(filename) ||
		strings.ContainsAny(filename, `/\`) {
		return "", errors.New("configuration filename must be a base name")
	}
	directory, err := ConfigDir(app)
	if err != nil {
		return "", err
	}
	return filepath.Join(directory, filename), nil
}

// StateDir returns the per-user state directory for app.
func StateDir(app string) (string, error) {
	return StateDirFor(runtime.GOOS, CurrentEnvironment(), app)
}

// SessionDir returns the per-user session-snapshot directory for app.
func SessionDir(app string) (string, error) {
	return SessionDirFor(runtime.GOOS, CurrentEnvironment(), app)
}

// ConfigDirFor implements the documented configuration-directory policy for
// one GOOS and environment.
func ConfigDirFor(goos string, env Environment, app string) (string, error) {
	if err := validateApp(app); err != nil {
		return "", err
	}
	var base string
	switch goos {
	case "windows":
		base = firstNonEmpty(
			env.RoamingAppData,
			homeJoin(env.Home, "AppData", "Roaming"),
		)
		if base == "" {
			return "", errors.New("APPDATA (or USERPROFILE) is not set")
		}
	case "darwin":
		base = homeJoin(env.Home, "Library", "Application Support")
		if base == "" {
			return "", errors.New("HOME is not set")
		}
	default:
		// Linux and other Unix-like systems follow the XDG base directory
		// specification. A relative XDG value is invalid and is ignored.
		if isAbsolute(goos, env.XDGConfigHome) {
			base = env.XDGConfigHome
		} else {
			base = homeJoin(env.Home, ".config")
		}
		if base == "" {
			return "", errors.New("HOME is not set")
		}
	}
	return joinFor(goos, base, app), nil
}

// StateDirFor implements the documented state-directory policy for one GOOS
// and environment.
func StateDirFor(goos string, env Environment, app string) (string, error) {
	if err := validateApp(app); err != nil {
		return "", err
	}
	var base string
	switch goos {
	case "windows":
		base = firstNonEmpty(
			env.LocalAppData,
			homeJoin(env.Home, "AppData", "Local"),
			env.RoamingAppData,
			homeJoin(env.Home, "AppData", "Roaming"),
		)
		if base == "" {
			return "", errors.New("LOCALAPPDATA (or USERPROFILE) is not set")
		}
	case "darwin":
		base = homeJoin(env.Home, "Library", "Application Support")
		if base == "" {
			return "", errors.New("HOME is not set")
		}
	default:
		if isAbsolute(goos, env.XDGStateHome) {
			base = env.XDGStateHome
		} else {
			base = homeJoin(env.Home, ".local", "state")
		}
		if base == "" {
			return "", errors.New("HOME is not set")
		}
	}
	return joinFor(goos, base, app), nil
}

// SessionDirFor returns the session directory under StateDirFor.
func SessionDirFor(goos string, env Environment, app string) (string, error) {
	stateDirectory, err := StateDirFor(goos, env, app)
	if err != nil {
		return "", err
	}
	return joinFor(goos, stateDirectory, "sessions"), nil
}

func validateApp(app string) error {
	if !appNamePattern.MatchString(app) {
		return fmt.Errorf("application name %q must match [A-Za-z0-9._-]{1,64}", app)
	}
	if app == "." || app == ".." {
		return errors.New("application name must not be a directory reference")
	}
	return nil
}

func homeJoin(home string, elements ...string) string {
	home = strings.TrimSpace(home)
	if home == "" {
		return ""
	}
	parts := append([]string{home}, elements...)
	return path.Join(parts...)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// isAbsolute validates an XDG environment value. XDG requires absolute paths;
// a relative value must be ignored rather than resolved against the process
// working directory.
func isAbsolute(goos, value string) bool {
	value = strings.TrimSpace(value)
	if value == "" {
		return false
	}
	if goos == "windows" {
		// Drive-letter or UNC absolute form.
		if len(value) >= 3 && value[1] == ':' && (value[2] == '\\' || value[2] == '/') {
			return true
		}
		return strings.HasPrefix(value, `\\`) || strings.HasPrefix(value, `//`)
	}
	return filepath.IsAbs(value)
}

// joinFor joins with the separator convention of the requested GOOS, so the
// policy can be tested from any host. Production paths go through
// filepath.FromSlash on the real host.
func joinFor(goos string, elements ...string) string {
	joined := path.Join(elements...)
	if goos == "windows" {
		return strings.ReplaceAll(joined, "/", `\`)
	}
	return joined
}

func getenv(name string) string {
	// os.Getenv is wrapped to keep the policy functions free of direct process
	// global access and to make the environment dependency explicit.
	return os.Getenv(name)
}
