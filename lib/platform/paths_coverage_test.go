package platform

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCoverageConfigDirPolicy(t *testing.T) {
	longApp := strings.Repeat("a", 64)
	cases := []struct {
		name    string
		goos    string
		env     Environment
		app     string
		want    string
		wantErr bool
	}{
		{
			name: "linux absolute xdg with trailing slash",
			goos: "linux",
			env:  Environment{XDGConfigHome: "/xdg/config/", Home: "/home/demo"},
			want: "/xdg/config/lgc",
		},
		{
			name: "linux whitespace xdg falls back to home",
			goos: "linux",
			env:  Environment{XDGConfigHome: "   ", Home: "/home/demo"},
			want: "/home/demo/.config/lgc",
		},
		{
			name:    "linux blank home and relative xdg",
			goos:    "linux",
			env:     Environment{XDGConfigHome: "relative", Home: "   "},
			wantErr: true,
		},
		{
			name: "unknown goos follows xdg policy",
			goos: "freebsd",
			env:  Environment{XDGConfigHome: "/xdg/config", Home: "/home/demo"},
			want: "/xdg/config/lgc",
		},
		{
			name: "darwin ignores xdg",
			goos: "darwin",
			env:  Environment{XDGConfigHome: "/xdg/config", Home: "/Users/demo"},
			want: "/Users/demo/Library/Application Support/lgc",
		},
		{
			name:    "darwin whitespace home",
			goos:    "darwin",
			env:     Environment{Home: "  "},
			wantErr: true,
		},
		{
			name: "windows whitespace roaming falls back to home",
			goos: "windows",
			env:  Environment{RoamingAppData: "  ", Home: `C:\Users\demo`},
			want: `C:\Users\demo\AppData\Roaming\lgc`,
		},
		{
			name:    "windows blank roaming and home",
			goos:    "windows",
			env:     Environment{RoamingAppData: " ", Home: "\t"},
			wantErr: true,
		},
		{
			name: "windows ignores xdg",
			goos: "windows",
			env:  Environment{XDGConfigHome: "/xdg/config", RoamingAppData: `C:\Roaming`},
			want: `C:\Roaming\lgc`,
		},
		{
			name: "maximum application name length",
			goos: "linux",
			env:  Environment{Home: "/home/demo"},
			app:  longApp,
			want: "/home/demo/.config/" + longApp,
		},
		{
			name:    "application name with space",
			goos:    "linux",
			env:     Environment{Home: "/home/demo"},
			app:     "bad name",
			wantErr: true,
		},
		{
			name:    "application name with slash",
			goos:    "linux",
			env:     Environment{Home: "/home/demo"},
			app:     "a/b",
			wantErr: true,
		},
		{
			name:    "application name with backslash",
			goos:    "linux",
			env:     Environment{Home: "/home/demo"},
			app:     `a\b`,
			wantErr: true,
		},
		{
			name:    "application name too long",
			goos:    "linux",
			env:     Environment{Home: "/home/demo"},
			app:     strings.Repeat("a", 65),
			wantErr: true,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			app := testCase.app
			if app == "" {
				app = "lgc"
			}
			got, err := ConfigDirFor(testCase.goos, testCase.env, app)
			if testCase.wantErr {
				if err == nil {
					t.Fatalf("ConfigDirFor succeeded with %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ConfigDirFor: %v", err)
			}
			if got != testCase.want {
				t.Fatalf("got %q, want %q", got, testCase.want)
			}
		})
	}
}

func TestCoverageStateDirPolicy(t *testing.T) {
	cases := []struct {
		name    string
		goos    string
		env     Environment
		app     string
		want    string
		wantErr bool
	}{
		{
			name: "linux absolute xdg state with trailing slash",
			goos: "linux",
			env:  Environment{XDGStateHome: "/xdg/state/", Home: "/home/demo"},
			want: "/xdg/state/lgc",
		},
		{
			name: "linux whitespace xdg state falls back to home",
			goos: "linux",
			env:  Environment{XDGStateHome: "   ", Home: "/home/demo"},
			want: "/home/demo/.local/state/lgc",
		},
		{
			name:    "linux relative xdg state and blank home",
			goos:    "linux",
			env:     Environment{XDGStateHome: "relative", Home: "  "},
			wantErr: true,
		},
		{
			name: "unknown goos follows xdg state policy",
			goos: "freebsd",
			env:  Environment{XDGStateHome: "/xdg/state", Home: "/home/demo"},
			want: "/xdg/state/lgc",
		},
		{
			name: "darwin ignores xdg state",
			goos: "darwin",
			env:  Environment{XDGStateHome: "/xdg/state", Home: "/Users/demo"},
			want: "/Users/demo/Library/Application Support/lgc",
		},
		{
			name:    "darwin missing home",
			goos:    "darwin",
			env:     Environment{},
			wantErr: true,
		},
		{
			name: "windows whitespace local appdata falls back to home",
			goos: "windows",
			env:  Environment{LocalAppData: "  ", Home: `C:\Users\demo`},
			want: `C:\Users\demo\AppData\Local\lgc`,
		},
		{
			name: "windows local and home blank falls back to roaming",
			goos: "windows",
			env: Environment{
				LocalAppData:   " ",
				Home:           " ",
				RoamingAppData: `C:\Roaming`,
			},
			want: `C:\Roaming\lgc`,
		},
		{
			name:    "windows all appdata blank",
			goos:    "windows",
			env:     Environment{LocalAppData: " ", Home: " ", RoamingAppData: "  "},
			wantErr: true,
		},
		{
			name: "windows ignores xdg state",
			goos: "windows",
			env:  Environment{XDGStateHome: "/xdg/state", LocalAppData: `C:\Local`},
			want: `C:\Local\lgc`,
		},
		{
			name:    "application name with space",
			goos:    "linux",
			env:     Environment{Home: "/home/demo"},
			app:     "bad name",
			wantErr: true,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			app := testCase.app
			if app == "" {
				app = "lgc"
			}
			got, err := StateDirFor(testCase.goos, testCase.env, app)
			if testCase.wantErr {
				if err == nil {
					t.Fatalf("StateDirFor succeeded with %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("StateDirFor: %v", err)
			}
			if got != testCase.want {
				t.Fatalf("got %q, want %q", got, testCase.want)
			}
		})
	}
}

func TestCoverageSessionDirPolicyAndErrors(t *testing.T) {
	valid := []struct {
		name string
		goos string
		env  Environment
		want string
	}{
		{
			name: "linux xdg state",
			goos: "linux",
			env:  Environment{XDGStateHome: "/xdg/state/", Home: "/home/demo"},
			want: "/xdg/state/lgc/sessions",
		},
		{
			name: "unknown goos",
			goos: "freebsd",
			env:  Environment{XDGStateHome: "/xdg/state", Home: "/home/demo"},
			want: "/xdg/state/lgc/sessions",
		},
		{
			name: "darwin",
			goos: "darwin",
			env:  Environment{Home: "/Users/demo"},
			want: "/Users/demo/Library/Application Support/lgc/sessions",
		},
		{
			name: "windows",
			goos: "windows",
			env:  Environment{LocalAppData: `C:\Local`},
			want: `C:\Local\lgc\sessions`,
		},
	}
	for _, testCase := range valid {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := SessionDirFor(testCase.goos, testCase.env, "lgc")
			if err != nil {
				t.Fatalf("SessionDirFor: %v", err)
			}
			if got != testCase.want {
				t.Fatalf("got %q, want %q", got, testCase.want)
			}
		})
	}

	invalid := []struct {
		name string
		goos string
		env  Environment
		app  string
	}{
		{name: "linux missing home", goos: "linux", env: Environment{}, app: "lgc"},
		{name: "darwin missing home", goos: "darwin", env: Environment{}, app: "lgc"},
		{name: "windows missing appdata", goos: "windows", env: Environment{}, app: "lgc"},
		{name: "invalid app", goos: "linux", env: Environment{Home: "/home/demo"}, app: "../lgc"},
	}
	for _, testCase := range invalid {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := SessionDirFor(testCase.goos, testCase.env, testCase.app)
			if err == nil {
				t.Fatalf("SessionDirFor succeeded with %q", got)
			}
		})
	}
}

func TestCoverageConfigPathValidation(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("LOCALAPPDATA", filepath.Join(base, "local"))
	t.Setenv("APPDATA", filepath.Join(base, "roaming"))

	for _, filename := range []string{"", "sub/config.json", `sub\config.json`, "../escape.json"} {
		if _, err := ConfigPath("lgc", filename); err == nil {
			t.Fatalf("ConfigPath accepted filename %q", filename)
		}
	}
	if _, err := ConfigPath("bad app", "config.json"); err == nil {
		t.Fatal("ConfigPath accepted an invalid application name")
	}

	directory, err := ConfigDirFor(runtime.GOOS, CurrentEnvironment(), "lgc")
	if err != nil {
		t.Fatalf("ConfigDirFor: %v", err)
	}
	got, err := ConfigPath("lgc", "config.json")
	if err != nil {
		t.Fatalf("ConfigPath: %v", err)
	}
	want := filepath.Join(directory, "config.json")
	if got != want {
		t.Fatalf("path = %q, want %q", got, want)
	}
}

func TestCoverageConfigPathPropagatesDirectoryError(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "")
	t.Setenv("LOCALAPPDATA", "")
	t.Setenv("APPDATA", "")

	if _, err := ConfigPath("lgc", "config.json"); err == nil {
		t.Fatal("ConfigPath succeeded without any user directory")
	}
}

func TestCoverageCurrentEnvironmentReadsProcessValues(t *testing.T) {
	want := Environment{
		XDGConfigHome:  "/test/xdg-config",
		XDGStateHome:   "/test/xdg-state",
		Home:           "/test/home",
		LocalAppData:   "/test/local-appdata",
		RoamingAppData: "/test/roaming-appdata",
	}
	t.Setenv("XDG_CONFIG_HOME", want.XDGConfigHome)
	t.Setenv("XDG_STATE_HOME", want.XDGStateHome)
	t.Setenv("HOME", want.Home)
	t.Setenv("LOCALAPPDATA", want.LocalAppData)
	t.Setenv("APPDATA", want.RoamingAppData)

	got := CurrentEnvironment()
	if got != want {
		t.Fatalf("CurrentEnvironment() = %+v, want %+v", got, want)
	}
}

func TestCoverageCurrentPlatformWrappers(t *testing.T) {
	base := t.TempDir()
	configHome := filepath.Join(base, "config")
	stateHome := filepath.Join(base, "state")
	t.Setenv("XDG_CONFIG_HOME", configHome)
	t.Setenv("XDG_STATE_HOME", stateHome)
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("LOCALAPPDATA", filepath.Join(base, "local"))
	t.Setenv("APPDATA", filepath.Join(base, "roaming"))

	env := CurrentEnvironment()

	wantConfig, err := ConfigDirFor(runtime.GOOS, env, "lgc")
	if err != nil {
		t.Fatalf("ConfigDirFor: %v", err)
	}
	gotConfig, err := ConfigDir("lgc")
	if err != nil {
		t.Fatalf("ConfigDir: %v", err)
	}
	if gotConfig != wantConfig {
		t.Fatalf("ConfigDir = %q, want %q", gotConfig, wantConfig)
	}

	wantState, err := StateDirFor(runtime.GOOS, env, "lgc")
	if err != nil {
		t.Fatalf("StateDirFor: %v", err)
	}
	gotState, err := StateDir("lgc")
	if err != nil {
		t.Fatalf("StateDir: %v", err)
	}
	if gotState != wantState {
		t.Fatalf("StateDir = %q, want %q", gotState, wantState)
	}

	wantSession := joinFor(runtime.GOOS, wantState, "sessions")
	gotSession, err := SessionDir("lgc")
	if err != nil {
		t.Fatalf("SessionDir: %v", err)
	}
	if gotSession != wantSession {
		t.Fatalf("SessionDir = %q, want %q", gotSession, wantSession)
	}
}

func TestCoverageCurrentPlatformWrapperErrors(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("HOME", "")
	t.Setenv("LOCALAPPDATA", "")
	t.Setenv("APPDATA", "")

	if _, err := ConfigDir("lgc"); err == nil {
		t.Fatal("ConfigDir succeeded without any user directory")
	}
	if _, err := StateDir("lgc"); err == nil {
		t.Fatal("StateDir succeeded without any user directory")
	}
	if _, err := SessionDir("lgc"); err == nil {
		t.Fatal("SessionDir succeeded without any user directory")
	}
}

func TestCoverageIsAbsolutePolicy(t *testing.T) {
	cases := []struct {
		name  string
		goos  string
		value string
		want  bool
	}{
		{name: "windows drive backslash", goos: "windows", value: `C:\Users\demo`, want: true},
		{name: "windows drive slash", goos: "windows", value: `C:/Users/demo`, want: true},
		{name: "windows drive only", goos: "windows", value: `C:`, want: false},
		{name: "windows drive relative", goos: "windows", value: `C:relative`, want: false},
		{name: "windows unc backslash", goos: "windows", value: `\\server\share`, want: true},
		{name: "windows unc slash", goos: "windows", value: `//server/share`, want: true},
		{name: "windows relative", goos: "windows", value: `relative`, want: false},
		{name: "windows empty", goos: "windows", value: "", want: false},
		{name: "windows whitespace", goos: "windows", value: "   ", want: false},
		{name: "unix absolute", goos: "linux", value: "/var/config", want: true},
		{name: "unix relative", goos: "linux", value: "var/config", want: false},
		{name: "unix whitespace relative", goos: "linux", value: "   var/config", want: false},
		{name: "unix absolute with padding", goos: "linux", value: " /var/config ", want: true},
		{name: "empty", goos: "linux", value: "", want: false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := isAbsolute(testCase.goos, testCase.value); got != testCase.want {
				t.Fatalf("isAbsolute(%q, %q) = %v, want %v",
					testCase.goos, testCase.value, got, testCase.want)
			}
		})
	}
}

func TestCoverageJoinForPlatformSeparators(t *testing.T) {
	if got := joinFor("windows", `C:\Users\demo`, "lgc"); got != `C:\Users\demo\lgc` {
		t.Fatalf("joinFor(windows) = %q", got)
	}
	if got := joinFor("linux", "/home/demo", "lgc"); got != "/home/demo/lgc" {
		t.Fatalf("joinFor(linux) = %q", got)
	}
	if got := joinFor("darwin", "/Users/demo", "lgc"); got != "/Users/demo/lgc" {
		t.Fatalf("joinFor(darwin) = %q", got)
	}
}
