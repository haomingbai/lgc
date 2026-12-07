package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/haomingbai/lgc/lib/domain"
)

type covSessLoginServerConfig struct {
	setUID    bool
	setClient bool
	status    int
	body      string
	rootToken bool
}

func covSessLoginServer(t *testing.T, config covSessLoginServerConfig) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/auth/login":
			_, _ = fmt.Fprint(writer, `<meta name="csrf-token" content="login-csrf">`)
		case "/lg4/captcha":
			writer.Header().Set("Content-Type", "image/jpeg")
			_, _ = writer.Write([]byte{0xFF, 0xD8, 0xFF, 0xD9})
		case "/do-auth/password":
			if config.setUID {
				http.SetCookie(writer, &http.Cookie{Name: "_uid", Value: "1", Path: "/"})
			}
			if config.setClient {
				http.SetCookie(writer, &http.Cookie{Name: "__client_id", Value: "c", Path: "/"})
			}
			status := config.status
			if status == 0 {
				status = http.StatusOK
			}
			writer.WriteHeader(status)
			_, _ = fmt.Fprint(writer, config.body)
		case "/":
			if config.rootToken {
				_, _ = fmt.Fprint(writer, `<meta name="csrf-token" content="root-csrf">`)
				return
			}
			http.Error(writer, "root unavailable", http.StatusInternalServerError)
		default:
			http.NotFound(writer, request)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestCoverageLoginPreconditions(t *testing.T) {
	instance, err := NewSession(SessionOptions{})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer instance.Close()
	for _, credentials := range []Credentials{
		{},
		{Account: "  ", Password: "p"},
		{Account: "u"},
	} {
		if err := instance.Login(context.Background(), credentials); !errors.Is(err, domain.ErrUsage) {
			t.Fatalf("Login(%+v) error = %v, want usage", credentials, err)
		}
	}
	if err := instance.Login(context.Background(), Credentials{Account: "u", Password: "p"}); !errors.Is(err, domain.ErrCaptchaRequired) {
		t.Fatalf("nil solver error = %v", err)
	}

	closed, err := NewSession(SessionOptions{CaptchaSolver: &fakeSolver{answer: "abcd"}})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	_ = closed.Close()
	if err := closed.Login(context.Background(), Credentials{Account: "u", Password: "p"}); !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("closed session error = %v", err)
	}
}

func TestCoverageLoginSuccessUsesAccountFallback(t *testing.T) {
	server := covSessLoginServer(t, covSessLoginServerConfig{
		setUID: true, setClient: true,
		body: `{"username":"","locked":true,"syncToken":"sync"}`,
	})
	instance, err := NewSession(SessionOptions{
		BaseURL:       server.URL,
		CaptchaSolver: &fakeSolver{answer: "abcd"},
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer instance.Close()
	if err := instance.Login(context.Background(), Credentials{
		Account: "fallback-account", Password: "secret",
	}); err != nil {
		t.Fatalf("Login: %v", err)
	}
	user, ok := instance.User()
	if !ok || user.Account != "fallback-account" || !user.Locked {
		t.Fatalf("user = %+v, %v", user, ok)
	}
	if !instance.Authenticated() {
		t.Fatal("successful login is not authenticated")
	}
}

func TestCoverageLoginResponseValidation(t *testing.T) {
	tests := []struct {
		name   string
		config covSessLoginServerConfig
		want   error
	}{
		{
			name:   "missing uid",
			config: covSessLoginServerConfig{setClient: true, body: `{"username":"u"}`},
			want:   domain.ErrMalformedUpstream,
		},
		{
			name:   "missing client id",
			config: covSessLoginServerConfig{setUID: true, body: `{"username":"u"}`},
			want:   domain.ErrMalformedUpstream,
		},
		{
			name:   "malformed JSON",
			config: covSessLoginServerConfig{setUID: true, setClient: true, body: `{`},
			want:   domain.ErrMalformedUpstream,
		},
		{
			name: "generic rejection",
			config: covSessLoginServerConfig{
				status: http.StatusForbidden,
				body:   `{"errorType":"PasswordErrorException"}`,
			},
			want: domain.ErrUnauthenticated,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := covSessLoginServer(t, test.config)
			instance, err := NewSession(SessionOptions{
				BaseURL:       server.URL,
				CaptchaSolver: &fakeSolver{answer: "abcd"},
			})
			if err != nil {
				t.Fatalf("NewSession: %v", err)
			}
			defer instance.Close()
			err = instance.Login(context.Background(), Credentials{Account: "u", Password: "p"})
			if !errors.Is(err, test.want) {
				t.Fatalf("error = %v, want %v", err, test.want)
			}
		})
	}
}

func TestCoverageLoginSolverAndAnswerFailures(t *testing.T) {
	for name, solver := range map[string]*fakeSolver{
		"solver error": {err: errors.New("recognition failed")},
		"bad answer":   {answer: "a\tb"},
	} {
		t.Run(name, func(t *testing.T) {
			var posts int32
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				switch request.URL.Path {
				case "/auth/login":
					_, _ = fmt.Fprint(writer, `<meta name="csrf-token" content="csrf">`)
				case "/lg4/captcha":
					writer.Header().Set("Content-Type", "image/jpeg")
					_, _ = writer.Write([]byte{0xFF, 0xD8, 0xFF, 0xD9})
				case "/do-auth/password":
					atomic.AddInt32(&posts, 1)
					writer.WriteHeader(http.StatusBadRequest)
					_, _ = fmt.Fprint(writer, `{"errorType":"CaptchaChallengeException"}`)
				default:
					_, _ = fmt.Fprint(writer, `<meta name="csrf-token" content="root">`)
				}
			}))
			defer server.Close()
			instance, err := NewSession(SessionOptions{
				BaseURL:       server.URL,
				CaptchaSolver: solver,
			})
			if err != nil {
				t.Fatalf("NewSession: %v", err)
			}
			defer instance.Close()
			err = instance.Login(context.Background(), Credentials{Account: "u", Password: "p"})
			if !errors.Is(err, domain.ErrCaptchaRequired) {
				t.Fatalf("error = %v, want CAPTCHA required", err)
			}
			if atomic.LoadInt32(&posts) != 0 {
				t.Fatalf("password posts = %d, want 0", posts)
			}
			if solver.calls != 3 {
				t.Fatalf("solver calls = %d, want 3", solver.calls)
			}
		})
	}
}

func TestCoverageDecodePasswordLoginResponse(t *testing.T) {
	for _, body := range []string{"", "[]", "{", "null"} {
		if _, err := decodePasswordLoginResponse([]byte(body)); err == nil {
			t.Fatalf("decodePasswordLoginResponse(%q) unexpectedly succeeded", body)
		}
	}
	response, err := decodePasswordLoginResponse([]byte(`{"username":"u","locked":true,"syncToken":"t"}`))
	if err != nil || response.Username != "u" || !response.Locked || response.SyncToken != "t" {
		t.Fatalf("response = %+v, %v", response, err)
	}
}

func TestCoverageSnapshotEncodeValidation(t *testing.T) {
	if _, err := EncodeSessionSnapshot(SessionSnapshot{version: 2}); !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("version 2 error = %v", err)
	}
	envelope, err := EncodeSessionSnapshot(SessionSnapshot{})
	if err != nil {
		t.Fatalf("version 0 encode: %v", err)
	}
	if !strings.Contains(string(envelope), `"version":1`) {
		t.Fatalf("default version envelope = %s", envelope)
	}

	badCookies := SessionSnapshot{
		version: snapshotVersion,
		session: &SessionInfo{cookies: []byte("{")},
	}
	if _, err := EncodeSessionSnapshot(badCookies); !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("corrupt cookie error = %v", err)
	}

	for name, record := range map[string]cookieRecord{
		"bad name":   {Name: "a b", Domain: "example.com", Path: "/"},
		"bad domain": {Name: "ok", Domain: "", Path: "/"},
		"bad path":   {Name: "ok", Domain: "example.com", Path: "relative"},
	} {
		snapshot := SessionSnapshot{
			version: snapshotVersion,
			session: &SessionInfo{cookies: encodeCookieRecords([]cookieRecord{record})},
		}
		if _, err := EncodeSessionSnapshot(snapshot); !errors.Is(err, domain.ErrUnauthenticated) {
			t.Fatalf("%s error = %v", name, err)
		}
	}
}

func TestCoverageSnapshotDecodeValidation(t *testing.T) {
	for name, envelope := range map[string]string{
		"version zero": `{"version":0}`,
		"missing":      `{}`,
		"bad domain":   `{"version":1,"session":{"cookies":[{"name":"ok","domain":"","path":"/"}]}}`,
		"bad path":     `{"version":1,"session":{"cookies":[{"name":"ok","domain":"example.com","path":"relative"}]}}`,
	} {
		if _, err := DecodeSessionSnapshot([]byte(envelope)); !errors.Is(err, domain.ErrUnauthenticated) {
			t.Fatalf("%s error = %v", name, err)
		}
	}
	snapshot, err := DecodeSessionSnapshot([]byte(`{"version":1}`))
	if err != nil || snapshot.version != snapshotVersion || snapshot.user != nil || snapshot.session != nil {
		t.Fatalf("empty snapshot = %+v, %v", snapshot, err)
	}
	if _, err := decodeCookieRecords([]byte("{")); err == nil {
		t.Fatal("decodeCookieRecords accepted corrupt data")
	}
	records, err := decodeCookieRecords(nil)
	if err != nil || records != nil {
		t.Fatalf("nil records = %+v, %v", records, err)
	}
	if data, err := encodeCookieRecordsStrict(nil); err != nil || data != nil {
		t.Fatalf("strict nil records = %q, %v", data, err)
	}
}

func TestCoverageRestoreSessionValidation(t *testing.T) {
	if _, err := RestoreSession(SessionOptions{BaseURL: "http://127.0.0.1:1"}, SessionSnapshot{version: 2}); !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("version error = %v", err)
	}
	if _, err := RestoreSession(SessionOptions{BaseURL: "http://127.0.0.1:1"}, SessionSnapshot{
		version: snapshotVersion,
		session: &SessionInfo{cookies: []byte("{")},
	}); !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("cookie error = %v", err)
	}
	if _, err := NewSession(SessionOptions{BaseURL: "ftp://example.com"}); err == nil {
		t.Fatal("NewSession accepted an unsupported scheme")
	}
	var zero LuoguSession
	if zero.BaseURL() != "" {
		t.Fatalf("zero BaseURL = %q", zero.BaseURL())
	}
	if _, ok := zero.User(); ok {
		t.Fatal("zero session reported a user")
	}
	if zero.Authenticated() {
		t.Fatal("zero session reported authenticated")
	}
}

func TestCoverageCredentialsRedaction(t *testing.T) {
	credentials := Credentials{Account: "user", Password: "super-secret"}
	formatted := fmt.Sprintf("%v %#v %s", credentials, credentials, credentials.GoString())
	if strings.Contains(formatted, "super-secret") {
		t.Fatalf("credentials leaked the password: %s", formatted)
	}
	if !strings.Contains(formatted, "redacted") {
		t.Fatalf("credentials formatting = %s", formatted)
	}
}

func TestCoverageSnapshotJSONIncludesUser(t *testing.T) {
	snapshot := SessionSnapshot{
		version: snapshotVersion,
		user:    &UserInfo{Account: "account", Locked: true},
	}
	envelope, err := EncodeSessionSnapshot(snapshot)
	if err != nil {
		t.Fatalf("EncodeSessionSnapshot: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(envelope, &decoded); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	user, ok := decoded["user"].(map[string]any)
	if !ok || user["account"] != "account" || user["locked"] != true {
		t.Fatalf("user = %+v", decoded["user"])
	}
}
