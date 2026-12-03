package platform

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestConfigDirFor(t *testing.T) {
	cases := []struct {
		name string
		goos string
		env  Environment
		want string
		bad  bool
	}{
		{
			name: "linux xdg",
			goos: "linux",
			env:  Environment{XDGConfigHome: "/xdg/config", Home: "/home/demo"},
			want: "/xdg/config/lgc",
		},
		{
			name: "linux xdg relative is ignored",
			goos: "linux",
			env:  Environment{XDGConfigHome: "relative", Home: "/home/demo"},
			want: "/home/demo/.config/lgc",
		},
		{
			name: "linux missing home",
			goos: "linux",
			env:  Environment{},
			bad:  true,
		},
		{
			name: "darwin application support",
			goos: "darwin",
			env:  Environment{Home: "/Users/demo"},
			want: "/Users/demo/Library/Application Support/lgc",
		},
		{
			name: "darwin missing home",
			goos: "darwin",
			env:  Environment{},
			bad:  true,
		},
		{
			name: "windows roaming appdata",
			goos: "windows",
			env:  Environment{RoamingAppData: `C:\Users\demo\AppData\Roaming`},
			want: `C:\Users\demo\AppData\Roaming\lgc`,
		},
		{
			name: "windows home fallback",
			goos: "windows",
			env:  Environment{Home: `C:\Users\demo`},
			want: `C:\Users\demo\AppData\Roaming\lgc`,
		},
		{
			name: "windows missing appdata",
			goos: "windows",
			env:  Environment{},
			bad:  true,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := ConfigDirFor(testCase.goos, testCase.env, "lgc")
			if testCase.bad {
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

func TestStateDirFor(t *testing.T) {
	cases := []struct {
		name string
		goos string
		env  Environment
		want string
		bad  bool
	}{
		{
			name: "linux xdg state",
			goos: "linux",
			env:  Environment{XDGStateHome: "/xdg/state", Home: "/home/demo"},
			want: "/xdg/state/lgc",
		},
		{
			name: "linux xdg state relative is ignored",
			goos: "linux",
			env:  Environment{XDGStateHome: "relative", Home: "/home/demo"},
			want: "/home/demo/.local/state/lgc",
		},
		{
			name: "linux missing home",
			goos: "linux",
			env:  Environment{},
			bad:  true,
		},
		{
			name: "darwin application support",
			goos: "darwin",
			env:  Environment{Home: "/Users/demo"},
			want: "/Users/demo/Library/Application Support/lgc",
		},
		{
			name: "windows local appdata",
			goos: "windows",
			env:  Environment{LocalAppData: `C:\Users\demo\AppData\Local`},
			want: `C:\Users\demo\AppData\Local\lgc`,
		},
		{
			name: "windows home local fallback",
			goos: "windows",
			env:  Environment{Home: `C:\Users\demo`},
			want: `C:\Users\demo\AppData\Local\lgc`,
		},
		{
			name: "windows roaming fallback",
			goos: "windows",
			env:  Environment{RoamingAppData: `C:\Users\demo\AppData\Roaming`},
			want: `C:\Users\demo\AppData\Roaming\lgc`,
		},
		{
			name: "windows missing appdata",
			goos: "windows",
			env:  Environment{},
			bad:  true,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := StateDirFor(testCase.goos, testCase.env, "lgc")
			if testCase.bad {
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

func TestSessionDirFor(t *testing.T) {
	cases := []struct {
		name string
		goos string
		env  Environment
		want string
	}{
		{
			name: "linux",
			goos: "linux",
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
			env:  Environment{LocalAppData: `C:\Users\demo\AppData\Local`},
			want: `C:\Users\demo\AppData\Local\lgc\sessions`,
		},
	}
	for _, testCase := range cases {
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
}

func TestConfigPathUsesCurrentPlatform(t *testing.T) {
	directory := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", directory)
	t.Setenv("HOME", directory)
	t.Setenv("APPDATA", filepath.Join(directory, "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(directory, "Local"))

	base, err := ConfigDirFor(runtime.GOOS, CurrentEnvironment(), "lgc")
	if err != nil {
		t.Fatalf("ConfigDirFor: %v", err)
	}
	path, err := ConfigPath("lgc", "config.json")
	if err != nil {
		t.Fatalf("ConfigPath: %v", err)
	}
	want := filepath.Join(base, "config.json")
	if path != want {
		t.Fatalf("path = %q, want %q", path, want)
	}
	if _, err := ConfigPath("lgc", "../escape.json"); err == nil {
		t.Fatal("ConfigPath accepted a non-base filename")
	}
}

func TestInvalidAppName(t *testing.T) {
	for _, app := range []string{"", ".", "..", "../lgc", `lgc\sub`, strings.Repeat("a", 65)} {
		if _, err := ConfigDirFor("linux", Environment{Home: "/home/demo"}, app); err == nil {
			t.Fatalf("ConfigDirFor accepted app name %q", app)
		}
		if _, err := StateDirFor("linux", Environment{Home: "/home/demo"}, app); err == nil {
			t.Fatalf("StateDirFor accepted app name %q", app)
		}
	}
}
