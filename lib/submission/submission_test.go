package submission

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/haomingbai/lgc/lib/config"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/session"
)

func testCatalog(t *testing.T) *config.Catalog {
	t.Helper()
	catalog, err := config.NewCatalog(config.RuntimeSnapshot{
		Routes: map[string]string{
			"api.problem.submit": "/fe/api/problem/submit/{pid}",
		},
		Languages: map[domain.LanguageID]domain.Language{
			12: {ID: 12, Type: "Cpp14", Name: "C++14", Family: "C++", CanO2: true, FileExts: []string{"cpp"}},
			27: {ID: 27, Type: "Cpp20", Name: "C++20", Family: "C++", CanO2: true, FileExts: []string{"cpp", "cc"}},
			28: {ID: 28, Type: "Python3", Name: "Python 3", Disabled: true, FileExts: []string{"py"}},
			29: {ID: 29, Type: "Go", Name: "Go", FileExts: []string{"go"}},
		},
	})
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}
	return catalog
}

func TestSubmissionBuilderResolvesAndNormalizes(t *testing.T) {
	builder := NewSubmissionBuilder(testCatalog(t))
	got, err := builder.Build(SubmissionInput{
		Problem:           domain.Problem{ID: "P1001"},
		RequestedLanguage: "C++20",
		Code:              "  int main() { return 0; }  \n",
		RequestO2:         true,
	})
	if err != nil {
		t.Fatalf("Build returned error: %v", err)
	}
	if got.LanguageID != domain.LanguageID(27) {
		t.Fatalf("LanguageID = %d", got.LanguageID)
	}
	if got.Code != "int main() { return 0; }" {
		t.Fatalf("Code = %q", got.Code)
	}
	if got.EnableO2 != 1 {
		t.Fatalf("EnableO2 = %d", got.EnableO2)
	}
	if got.Problem.ID != "P1001" {
		t.Fatalf("Problem.ID = %q", got.Problem.ID)
	}
}

func TestSubmissionBuilderRejectsUnknownLanguage(t *testing.T) {
	builder := NewSubmissionBuilder(testCatalog(t))
	_, err := builder.Build(SubmissionInput{RequestedLanguage: "brainfuck"})
	if !errors.Is(err, domain.ErrInvalidLanguage) {
		t.Fatalf("error = %v", err)
	}
}

func TestSubmissionBuilderRejectsDisabledLanguage(t *testing.T) {
	builder := NewSubmissionBuilder(testCatalog(t))
	_, err := builder.Build(SubmissionInput{RequestedLanguage: "28"})
	if !errors.Is(err, domain.ErrInvalidLanguage) {
		t.Fatalf("error = %v", err)
	}
}

func TestSubmissionBuilderRejectsUnsupportedO2(t *testing.T) {
	builder := NewSubmissionBuilder(testCatalog(t))
	_, err := builder.Build(SubmissionInput{
		RequestedLanguage: "Go",
		RequestO2:         true,
	})
	if !errors.Is(err, domain.ErrO2Unsupported) {
		t.Fatalf("error = %v", err)
	}
	got, err := builder.Build(SubmissionInput{
		RequestedLanguage: "Go",
		Code:              "package main",
	})
	if err != nil {
		t.Fatalf("Build returned error: %v", err)
	}
	if got.EnableO2 != 0 {
		t.Fatalf("EnableO2 = %d", got.EnableO2)
	}
}

func TestSubmissionBuilderAcceptsWhitespaceSource(t *testing.T) {
	builder := NewSubmissionBuilder(testCatalog(t))
	got, err := builder.Build(SubmissionInput{
		RequestedLanguage: "Cpp20",
		Code:              " \n\t ",
	})
	if err != nil {
		t.Fatalf("whitespace-only source must not be rejected: %v", err)
	}
	if got.Code != "" {
		t.Fatalf("Code = %q", got.Code)
	}
}

func TestSubmissionBuilderNilCatalog(t *testing.T) {
	builder := NewSubmissionBuilder(nil)
	_, err := builder.Build(SubmissionInput{RequestedLanguage: "Cpp20"})
	if !errors.Is(err, domain.ErrInvalidLanguage) {
		t.Fatalf("error = %v", err)
	}
}

func TestSubmissionBuilderInfersLanguageFromSourceExtension(t *testing.T) {
	builder := NewSubmissionBuilder(testCatalog(t))

	got, err := builder.Build(SubmissionInput{
		Problem:    domain.Problem{ID: "P1001"},
		SourcePath: " /tmp/main.cpp ",
		Code:       "  int main() { return 0; }  ",
		RequestO2:  true,
	})
	if err != nil {
		t.Fatalf("Build returned error: %v", err)
	}
	if got.LanguageID != domain.LanguageID(27) {
		t.Fatalf("LanguageID = %d, want 27", got.LanguageID)
	}
	if got.EnableO2 != 1 {
		t.Fatalf("EnableO2 = %d, want 1", got.EnableO2)
	}
	if got.Code != "int main() { return 0; }" {
		t.Fatalf("Code = %q", got.Code)
	}

	explicitOverrides, err := builder.Build(SubmissionInput{
		Problem:           domain.Problem{ID: "P1001"},
		RequestedLanguage: "Go",
		SourcePath:        "main.cpp",
		Code:              "package main",
	})
	if err != nil {
		t.Fatalf("Build with explicit language returned error: %v", err)
	}
	if explicitOverrides.LanguageID != domain.LanguageID(29) {
		t.Fatalf("LanguageID = %d, want 29", explicitOverrides.LanguageID)
	}

	_, err = builder.Build(SubmissionInput{
		SourcePath: "main.go",
		RequestO2:  true,
	})
	if !errors.Is(err, domain.ErrO2Unsupported) {
		t.Fatalf("error = %v, want ErrO2Unsupported", err)
	}

	for _, sourcePath := range []string{"main.py", "main.rs", "Makefile", ""} {
		_, err = builder.Build(SubmissionInput{SourcePath: sourcePath})
		if !errors.Is(err, domain.ErrInvalidLanguage) {
			t.Fatalf("Build(SourcePath=%q) error = %v, want ErrInvalidLanguage", sourcePath, err)
		}
	}
}

func TestJSONSubmissionEncoderVerifiedShape(t *testing.T) {
	encoder := NewSubmissionEncoder()
	body, err := encoder.Encode(Submission{
		LanguageID: 27,
		Code:       "int main() { return 0; }",
		EnableO2:   1,
	}, nil)
	if err != nil {
		t.Fatalf("Encode returned error: %v", err)
	}
	want := `{"lang":27,"code":"int main() { return 0; }","enableO2":1}`
	if string(body) != want {
		t.Fatalf("body = %s, want %s", body, want)
	}
}

func TestJSONSubmissionEncoderCaptchaField(t *testing.T) {
	encoder := NewSubmissionEncoder()
	answer := "ab12"
	body, err := encoder.Encode(Submission{
		LanguageID: 34,
		Code:       "x",
		EnableO2:   0,
	}, &answer)
	if err != nil {
		t.Fatalf("Encode returned error: %v", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	if len(fields) != 4 {
		t.Fatalf("field count = %d, want 4: %s", len(fields), body)
	}
	if string(fields["captcha"]) != `"ab12"` {
		t.Fatalf("captcha = %s", fields["captcha"])
	}
	if string(fields["enableO2"]) != "0" {
		t.Fatalf("enableO2 = %s", fields["enableO2"])
	}
}

func TestJSONSubmissionEncoderDeterministic(t *testing.T) {
	encoder := NewSubmissionEncoder()
	submission := Submission{LanguageID: 12, Code: "a < b && c > d", EnableO2: 1}
	first, err := encoder.Encode(submission, nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := encoder.Encode(submission, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("encoding is not deterministic: %s != %s", first, second)
	}
}

func TestDecodeSubmissionRID(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		want    string
		wantErr bool
	}{
		{name: "numeric", body: `{"rid":123456789}`, want: "123456789"},
		{name: "string", body: `{"rid":"987654321"}`, want: "987654321"},
		{name: "zero numeric", body: `{"rid":0}`, wantErr: true},
		{name: "zero string", body: `{"rid":"0"}`, wantErr: true},
		{name: "missing", body: `{}`, wantErr: true},
		{name: "null", body: `{"rid":null}`, wantErr: true},
		{name: "html", body: `<html></html>`, wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			rid, err := decodeSubmissionRID([]byte(test.body))
			if test.wantErr {
				if err == nil {
					t.Fatalf("expected error, got rid %q", rid)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if rid != test.want {
				t.Fatalf("rid = %q, want %q", rid, test.want)
			}
		})
	}
}

func TestHasInvalidCaptchaSignal(t *testing.T) {
	body := []byte(`{"errorType":"Luogu\\Exception\\Request\\InvalidCaptchaException"}`)
	if !hasInvalidCaptchaSignal(body) {
		t.Fatal("expected verified signal")
	}
	if hasInvalidCaptchaSignal([]byte(`{"errorType":"OtherException"}`)) {
		t.Fatal("unexpected signal")
	}
	if hasInvalidCaptchaSignal([]byte(`<html></html>`)) {
		t.Fatal("unexpected signal from HTML")
	}
}

func TestExpandSubmitRoute(t *testing.T) {
	route, err := expandSubmitRoute("/fe/api/problem/submit/{pid}", "P1001")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if route != "/fe/api/problem/submit/P1001" {
		t.Fatalf("route = %q", route)
	}
	route, err = expandSubmitRoute("/fe/api/problem/submit/{pid}", "a/b?c")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if route != "/fe/api/problem/submit/a%2Fb%3Fc" {
		t.Fatalf("escaped route = %q", route)
	}
	if _, err := expandSubmitRoute("", "P1001"); err == nil {
		t.Fatal("expected error for empty route")
	}
	if _, err := expandSubmitRoute("https://example.com/submit/{pid}", "P1"); err == nil {
		t.Fatal("expected error for absolute route")
	}
	if _, err := expandSubmitRoute("//example.com/submit", "P1"); err == nil {
		t.Fatal("expected error for scheme-relative route")
	}
}

func TestExpandChallengeRoute(t *testing.T) {
	route, err := expandChallengeRoute("/api/verify/captcha")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !bytes.Contains([]byte(route), []byte("/api/verify/captcha?_t=")) {
		t.Fatalf("route = %q", route)
	}
	route, err = expandChallengeRoute("/api/verify/captcha?x=1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !bytes.Contains([]byte(route), []byte("?x=1&_t=")) {
		t.Fatalf("route = %q", route)
	}
}

func TestValidRequestPath(t *testing.T) {
	valid := []string{"/", "/a/b?c=d", "/problem/P1001?_contentOnly=1"}
	for _, path := range valid {
		if !validRequestPath(path) {
			t.Fatalf("%q should be valid", path)
		}
	}
	invalid := []string{"", "a/b", "//evil.example/x", "https://evil.example/x", "/a\\b", "/a\nb"}
	for _, path := range invalid {
		if validRequestPath(path) {
			t.Fatalf("%q should be invalid", path)
		}
	}
}

type fakeSolver struct {
	challenges []domain.CaptchaChallenge
}

func (s *fakeSolver) Solve(
	_ context.Context,
	challenge domain.CaptchaChallenge,
) (string, error) {
	s.challenges = append(s.challenges, challenge)
	return " abcd ", nil
}

func newAuthenticatedTestSession(
	t *testing.T,
	baseURL string,
) *session.LuoguSession {
	t.Helper()
	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("parse test URL: %v", err)
	}
	envelope := fmt.Sprintf(
		`{"version":1,"user":{"account":"tester","locked":false},`+
			`"session":{"cookies":[{"name":"__client_id","value":"test",`+
			`"domain":%q,"path":"/"}],"csrf":"test-token"}}`,
		parsed.Hostname(),
	)
	snapshot, err := session.DecodeSessionSnapshot([]byte(envelope))
	if err != nil {
		t.Fatalf("DecodeSessionSnapshot: %v", err)
	}
	instance, err := session.RestoreSession(session.SessionOptions{
		BaseURL:        baseURL,
		RequestTimeout: 2 * time.Second,
	}, snapshot)
	if err != nil {
		t.Fatalf("RestoreSession: %v", err)
	}
	t.Cleanup(func() { _ = instance.Close() })
	return instance
}

func TestSubmissionExecutorVerifiedCaptchaBranch(t *testing.T) {
	var posts int32
	var captchaFetches int32
	var origin string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/fe/api/problem/submit/P1001" &&
			r.Method == http.MethodPost:
			post := atomic.AddInt32(&posts, 1)
			if token := r.Header.Get("X-CSRF-Token"); token != "test-token" {
				t.Errorf("X-CSRF-Token = %q", token)
			}
			if got := r.Header.Get("Origin"); got != origin {
				t.Errorf("Origin = %q, want %q", got, origin)
			}
			if got := r.Header.Get("Referer"); got != origin+"/" {
				t.Errorf("Referer = %q", got)
			}
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read body: %v", err)
			}
			var payload map[string]json.RawMessage
			if err := json.Unmarshal(body, &payload); err != nil {
				t.Errorf("body is not JSON: %v", err)
			}
			if string(payload["lang"]) != "27" {
				t.Errorf("lang = %s", payload["lang"])
			}
			if string(payload["code"]) != `"int main() {}"` {
				t.Errorf("code = %s", payload["code"])
			}
			if string(payload["enableO2"]) != "1" {
				t.Errorf("enableO2 = %s", payload["enableO2"])
			}
			w.Header().Set("Content-Type", "application/json")
			if post == 1 {
				if _, present := payload["captcha"]; present {
					t.Error("first POST carried a CAPTCHA answer")
				}
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(
					w,
					`{"errorType":"Luogu\\Exception\\Request\\InvalidCaptchaException"}`,
				)
				return
			}
			if got := string(payload["captcha"]); got != `"abcd"` {
				t.Errorf("captcha = %s", got)
			}
			_, _ = io.WriteString(w, `{"rid":123456}`)
		case r.URL.Path == "/api/verify/captcha" &&
			r.Method == http.MethodGet:
			atomic.AddInt32(&captchaFetches, 1)
			if token := r.Header.Get("X-CSRF-Token"); token != "test-token" {
				t.Errorf("challenge X-CSRF-Token = %q", token)
			}
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte{0xFF, 0xD8, 0xFF, 0xD9})
		default:
			http.NotFound(w, r)
		}
	}))
	origin = server.URL
	defer server.Close()

	solver := &fakeSolver{}
	executor := NewSubmissionExecutor(
		NewSubmissionEncoder(),
		solver,
		SubmissionRoutes{
			Submit:            "/fe/api/problem/submit/{pid}",
			SubmissionCaptcha: "/api/verify/captcha",
		},
	)
	receipt, err := executor.Execute(
		context.Background(),
		newAuthenticatedTestSession(t, server.URL),
		Submission{
			Problem:    domain.Problem{ID: "P1001"},
			LanguageID: 27,
			Code:       "int main() {}",
			EnableO2:   1,
		},
	)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if receipt.RID != "123456" {
		t.Fatalf("RID = %q", receipt.RID)
	}
	if got := atomic.LoadInt32(&posts); got != 2 {
		t.Fatalf("POST count = %d", got)
	}
	if got := atomic.LoadInt32(&captchaFetches); got != 1 {
		t.Fatalf("CAPTCHA fetch count = %d", got)
	}
	if len(solver.challenges) != 1 {
		t.Fatalf("solver calls = %d", len(solver.challenges))
	}
	challenge := solver.challenges[0]
	if challenge.Kind != domain.CaptchaSubmission {
		t.Fatalf("challenge kind = %q", challenge.Kind)
	}
	if challenge.MediaType != "image/jpeg" {
		t.Fatalf("media type = %q", challenge.MediaType)
	}
	if len(challenge.Image) == 0 {
		t.Fatal("challenge image is empty")
	}
}
