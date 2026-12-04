package executor

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/haomingbai/lgc/cmd/internal/arguments"
	"github.com/haomingbai/lgc/cmd/internal/configuration"
	"github.com/haomingbai/lgc/cmd/internal/resources"
	"github.com/haomingbai/lgc/lib/session"
)

func covExecutorNewLoginSession(t *testing.T, baseURL string) *session.LuoguSession {
	t.Helper()
	created, err := session.NewSession(session.SessionOptions{
		BaseURL:       baseURL,
		CaptchaSolver: &covExecutorSolver{answer: "abcd"},
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	t.Cleanup(func() { _ = created.Close() })
	return created
}

func TestCoverageLoginSuccessWithEnvironmentPassword(t *testing.T) {
	server := covExecutorLoginServer(t, covExecutorLoginOptions{
		username:       "alice",
		locked:         true,
		setCookies:     true,
		loginPageToken: true,
	})
	t.Setenv("LGC_PASSWORD", "secret")
	store := &covExecutorStore{}
	bundle := &resources.ExecutionResources{
		Invocation: arguments.Invocation{
			Command:    arguments.CommandLogin,
			OutputMode: arguments.OutputText,
		},
		Configuration: configuration.Configuration{
			Profile: "work",
			Account: "  bob  ",
		},
		LuoguSession: covExecutorNewLoginSession(t, server.URL),
		SessionStore: store,
	}
	result, exitCode, stdout, stderr := executeBundle(t, bundle)
	if exitCode != ExitSuccess {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	data, ok := result.Data.(loginData)
	if !ok {
		t.Fatalf("data = %T", result.Data)
	}
	if data.Account != "alice" || data.Profile != "work" || !data.Locked {
		t.Fatalf("login data = %+v", data)
	}
	if store.saves != 1 || store.lastProfile != "work" {
		t.Fatalf("store saves = %d profile = %q", store.saves, store.lastProfile)
	}
	if _, err := session.DecodeSessionSnapshot(store.lastSaved); err != nil {
		t.Fatalf("decode saved snapshot: %v", err)
	}
	if !bytes.Contains(store.lastSaved, []byte(`"account":"alice"`)) {
		t.Fatalf("saved snapshot does not contain the upstream account: %s", store.lastSaved)
	}
	if !strings.Contains(stderr, "logging in as bob") {
		t.Fatalf("stderr = %q", stderr)
	}
	if !strings.Contains(stdout, "Logged in as alice (profile work).") {
		t.Fatalf("stdout = %q", stdout)
	}
	if !strings.Contains(stdout, "The account is locked upstream.") {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestCoverageLoginKeepsInputAccountWhenUpstreamOmitsIt(t *testing.T) {
	server := covExecutorLoginServer(t, covExecutorLoginOptions{
		locked:         false,
		setCookies:     true,
		loginPageToken: true,
	})
	t.Setenv("LGC_PASSWORD", "secret")
	store := &covExecutorStore{}
	bundle := &resources.ExecutionResources{
		Invocation: arguments.Invocation{
			Command:    arguments.CommandLogin,
			OutputMode: arguments.OutputJSON,
			Account:    "bob",
			AccountSet: true,
		},
		Configuration: configuration.Configuration{Profile: "default"},
		LuoguSession:  covExecutorNewLoginSession(t, server.URL),
		SessionStore:  store,
	}
	result, exitCode, stdout, stderr := executeBundle(t, bundle)
	if exitCode != ExitSuccess {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	data, ok := result.Data.(loginData)
	if !ok {
		t.Fatalf("data = %T", result.Data)
	}
	if data.Account != "bob" || data.Locked {
		t.Fatalf("login data = %+v", data)
	}
	if !bytes.Contains([]byte(stdout), []byte(`"ok":true`)) {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestCoverageLoginRejectedIsUnauthenticated(t *testing.T) {
	server := covExecutorLoginServer(t, covExecutorLoginOptions{
		passwordStatus: 401,
		loginPageToken: true,
	})
	t.Setenv("LGC_PASSWORD", "wrong")
	store := &covExecutorStore{}
	bundle := &resources.ExecutionResources{
		Invocation: arguments.Invocation{
			Command:    arguments.CommandLogin,
			OutputMode: arguments.OutputText,
			Account:    "bob",
			AccountSet: true,
		},
		Configuration: configuration.Configuration{Profile: "default"},
		LuoguSession:  covExecutorNewLoginSession(t, server.URL),
		SessionStore:  store,
	}
	result, exitCode, _, stderr := executeBundle(t, bundle)
	if exitCode != ExitAuthentication {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	if result.Error == nil || result.Error.Category != "unauthenticated" {
		t.Fatalf("result error = %+v", result.Error)
	}
	if store.saves != 0 {
		t.Fatalf("rejected login saved %d snapshots", store.saves)
	}
}

func TestCoverageLoginMissingLoginPageToken(t *testing.T) {
	server := covExecutorLoginServer(t, covExecutorLoginOptions{
		setCookies:     true,
		loginPageToken: false,
	})
	t.Setenv("LGC_PASSWORD", "secret")
	bundle := &resources.ExecutionResources{
		Invocation: arguments.Invocation{
			Command:    arguments.CommandLogin,
			OutputMode: arguments.OutputText,
			Account:    "bob",
			AccountSet: true,
		},
		Configuration: configuration.Configuration{Profile: "default"},
		LuoguSession:  covExecutorNewLoginSession(t, server.URL),
		SessionStore:  &covExecutorStore{},
	}
	result, exitCode, _, stderr := executeBundle(t, bundle)
	if exitCode != ExitSubmission {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	if result.Error == nil || result.Error.Category != "malformed_upstream" {
		t.Fatalf("result error = %+v", result.Error)
	}
}

func TestCoverageLoginSaveFailureIsPluginError(t *testing.T) {
	server := covExecutorLoginServer(t, covExecutorLoginOptions{
		username:       "alice",
		setCookies:     true,
		loginPageToken: true,
	})
	t.Setenv("LGC_PASSWORD", "secret")
	store := &covExecutorStore{saveErr: errors.New("disk full")}
	bundle := &resources.ExecutionResources{
		Invocation: arguments.Invocation{
			Command:    arguments.CommandLogin,
			OutputMode: arguments.OutputText,
			Account:    "bob",
			AccountSet: true,
		},
		Configuration: configuration.Configuration{Profile: "default"},
		LuoguSession:  covExecutorNewLoginSession(t, server.URL),
		SessionStore:  store,
	}
	result, exitCode, _, stderr := executeBundle(t, bundle)
	if exitCode != ExitAuthentication {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	if result.Error == nil || result.Error.Category != "plugin" {
		t.Fatalf("result error = %+v", result.Error)
	}
	if !strings.Contains(result.Error.Message, "save session snapshot") {
		t.Fatalf("message = %q", result.Error.Message)
	}
}

func TestCoverageLoginResourcesIncomplete(t *testing.T) {
	cases := map[string]*resources.ExecutionResources{
		"missing-session": {
			Invocation: arguments.Invocation{
				Command:    arguments.CommandLogin,
				OutputMode: arguments.OutputText,
				Account:    "bob",
				AccountSet: true,
			},
			SessionStore: &covExecutorStore{},
		},
		"missing-store": {
			Invocation: arguments.Invocation{
				Command:    arguments.CommandLogin,
				OutputMode: arguments.OutputText,
				Account:    "bob",
				AccountSet: true,
			},
			LuoguSession: func() *session.LuoguSession {
				created, err := session.NewSession(session.SessionOptions{
					BaseURL: "http://127.0.0.1:1",
				})
				if err != nil {
					panic(err)
				}
				return created
			}(),
		},
	}
	for name, bundle := range cases {
		t.Run(name, func(t *testing.T) {
			result, exitCode, _, stderr := executeBundle(t, bundle)
			if exitCode != ExitInternal {
				t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
			}
			if result.Error == nil || result.Error.Category != "internal" {
				t.Fatalf("result error = %+v", result.Error)
			}
		})
	}
}

func TestCoverageLoginPasswordUnavailable(t *testing.T) {
	covExecutorUnsetEnv(t, defaultPasswordEnvironment)
	created, err := session.NewSession(session.SessionOptions{
		BaseURL: "http://127.0.0.1:1",
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	t.Cleanup(func() { _ = created.Close() })
	bundle := &resources.ExecutionResources{
		Invocation: arguments.Invocation{
			Command:    arguments.CommandLogin,
			OutputMode: arguments.OutputText,
			Account:    "bob",
			AccountSet: true,
		},
		Configuration: configuration.Configuration{Profile: "default"},
		LuoguSession:  created,
		SessionStore:  &covExecutorStore{},
	}
	result, exitCode, _, stderr := executeBundle(t, bundle)
	if exitCode != ExitUsage {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	if result.Error == nil || result.Error.Category != "usage" {
		t.Fatalf("result error = %+v", result.Error)
	}
	if !strings.Contains(stderr, "no password available") {
		t.Fatalf("stderr = %q", stderr)
	}
}

func TestCoverageLoginWhitespaceAccountIsUsage(t *testing.T) {
	bundle := &resources.ExecutionResources{
		Invocation: arguments.Invocation{
			Command:    arguments.CommandLogin,
			OutputMode: arguments.OutputText,
			Account:    "   ",
			AccountSet: true,
		},
	}
	result, exitCode, _, _ := executeBundle(t, bundle)
	if exitCode != ExitUsage {
		t.Fatalf("exit = %d", exitCode)
	}
	if result.Error == nil || result.Error.Category != "usage" {
		t.Fatalf("result error = %+v", result.Error)
	}
}

func TestCoverageLogoutSuccess(t *testing.T) {
	store := &covExecutorStore{}
	bundle := &resources.ExecutionResources{
		Invocation: arguments.Invocation{
			Command:    arguments.CommandLogout,
			OutputMode: arguments.OutputText,
		},
		Configuration: configuration.Configuration{Profile: "work"},
		SessionStore:  store,
	}
	result, exitCode, stdout, stderr := executeBundle(t, bundle)
	if exitCode != ExitSuccess {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	data, ok := result.Data.(logoutData)
	if !ok || data.Profile != "work" || !data.Deleted {
		t.Fatalf("logout data = %+v", result.Data)
	}
	if store.deletes != 1 || store.lastDeleted != "work" {
		t.Fatalf("deletes = %d profile = %q", store.deletes, store.lastDeleted)
	}
	if !strings.Contains(stdout, "Removed the saved session for profile work.") {
		t.Fatalf("stdout = %q", stdout)
	}
}

func TestCoverageLogoutDeleteFailure(t *testing.T) {
	store := &covExecutorStore{deleteErr: errors.New("permission denied")}
	bundle := &resources.ExecutionResources{
		Invocation: arguments.Invocation{
			Command:    arguments.CommandLogout,
			OutputMode: arguments.OutputJSON,
		},
		Configuration: configuration.Configuration{Profile: "work"},
		SessionStore:  store,
	}
	result, exitCode, _, stderr := executeBundle(t, bundle)
	if exitCode != ExitAuthentication {
		t.Fatalf("exit = %d, stderr = %s", exitCode, stderr)
	}
	if result.Error == nil || result.Error.Category != "plugin" {
		t.Fatalf("result error = %+v", result.Error)
	}
	if !strings.Contains(result.Error.Message, "delete session snapshot") {
		t.Fatalf("message = %q", result.Error.Message)
	}
}

func TestCoverageLogoutMissingStore(t *testing.T) {
	bundle := &resources.ExecutionResources{
		Invocation: arguments.Invocation{
			Command:    arguments.CommandLogout,
			OutputMode: arguments.OutputText,
		},
	}
	result, exitCode, _, _ := executeBundle(t, bundle)
	if exitCode != ExitInternal {
		t.Fatalf("exit = %d", exitCode)
	}
	if result.Error == nil || result.Error.Category != "internal" {
		t.Fatalf("result error = %+v", result.Error)
	}
}
