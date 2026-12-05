package submission

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/haomingbai/lgc/lib/domain"
)

var submissionCovJPEGMagic = []byte{
	0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00,
}

func TestCoverageExpandChallengeRouteErrors(t *testing.T) {
	cases := map[string]struct {
		template string
		sentinel error
	}{
		"empty":           {template: "", sentinel: errEmptyRoute},
		"blank":           {template: "   \n\t ", sentinel: errEmptyRoute},
		"absolute":        {template: "https://evil.example/captcha", sentinel: errInvalidRoute},
		"scheme relative": {template: "//evil.example/captcha", sentinel: errInvalidRoute},
		"not rooted":      {template: "captcha.png", sentinel: errInvalidRoute},
		"backslash":       {template: "/captcha\\file", sentinel: errInvalidRoute},
		"newline":         {template: "/captcha\nnext", sentinel: errInvalidRoute},
		"bad escape":      {template: "/captcha%zz", sentinel: errInvalidRoute},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			route, err := expandChallengeRoute(testCase.template)
			if err == nil {
				t.Fatalf("template %q produced route %q, want an error", testCase.template, route)
			}
			if !errors.Is(err, domain.ErrMalformedUpstream) {
				t.Fatalf("error = %v, want ErrMalformedUpstream", err)
			}
			if !errors.Is(err, testCase.sentinel) {
				t.Fatalf("error = %v, want sentinel %v", err, testCase.sentinel)
			}
		})
	}
}

func TestCoverageExpandChallengeRouteTimestamp(t *testing.T) {
	route, err := expandChallengeRoute("  /api/verify/captcha?x=1  ")
	if err != nil {
		t.Fatalf("expandChallengeRoute: %v", err)
	}
	if !strings.HasPrefix(route, "/api/verify/captcha?x=1&_t=") {
		t.Fatalf("route = %q, want cache-busting query", route)
	}
	stamp := strings.TrimPrefix(route, "/api/verify/captcha?x=1&_t=")
	if _, err := strconv.ParseInt(stamp, 10, 64); err != nil {
		t.Fatalf("timestamp %q is not an integer: %v", stamp, err)
	}
}

func TestCoverageValidRequestPathMalformedEscape(t *testing.T) {
	cases := map[string]bool{
		"/bad%zz":      false,
		"/bad%2":       false,
		"/good%20path": true,
		"/":            true,
		" /leading":    false,
		"\t/a":         false,
		"relative":     false,
		"":             false,
		"//host/path":  false,
		"https://x/y":  false,
		"/a#fragment":  true,
		"/a?query=b":   true,
		"/a\\b":        false,
		"/a\rb":        false,
		"/a\nb":        false,
	}
	for path, want := range cases {
		if got := validRequestPath(path); got != want {
			t.Fatalf("validRequestPath(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestCoverageSubmissionRequestHeadersWithoutOrigin(t *testing.T) {
	header := submissionRequestHeaders("", "")
	if got := header.Get("Content-Type"); got != "application/json" {
		t.Fatalf("Content-Type = %q", got)
	}
	if got := header.Get("Accept"); got != "application/json, text/plain, */*" {
		t.Fatalf("Accept = %q", got)
	}
	if got := header.Get("X-Requested-With"); got != "XMLHttpRequest" {
		t.Fatalf("X-Requested-With = %q", got)
	}
	if got := header.Get("Origin"); got != "" {
		t.Fatalf("Origin = %q, want empty", got)
	}
	if got := header.Get("Referer"); got != "" {
		t.Fatalf("Referer = %q, want empty", got)
	}
	if got := header.Get("X-CSRF-Token"); got != "" {
		t.Fatalf("X-CSRF-Token = %q, want empty", got)
	}
}

func TestCoverageSubmissionRequestHeadersWithOrigin(t *testing.T) {
	header := submissionRequestHeaders("  https://example.com///  ", "token-1")
	if got := header.Get("Origin"); got != "https://example.com" {
		t.Fatalf("Origin = %q", got)
	}
	if got := header.Get("Referer"); got != "https://example.com/" {
		t.Fatalf("Referer = %q", got)
	}
	if got := header.Get("X-CSRF-Token"); got != "token-1" {
		t.Fatalf("X-CSRF-Token = %q", got)
	}
}

func TestCoverageSiteOriginAndReferer(t *testing.T) {
	cases := map[string]struct {
		origin  string
		referer string
	}{
		"":                  {origin: "", referer: ""},
		"   ":               {origin: "", referer: ""},
		"///":               {origin: "", referer: ""},
		"https://x.test":    {origin: "https://x.test", referer: "https://x.test/"},
		" https://x.test/ ": {origin: "https://x.test", referer: "https://x.test/"},
		"http://x.test/a//": {origin: "http://x.test/a", referer: "http://x.test/a/"},
	}
	for baseURL, want := range cases {
		if got := siteOrigin(baseURL); got != want.origin {
			t.Fatalf("siteOrigin(%q) = %q, want %q", baseURL, got, want.origin)
		}
		if got := siteReferer(baseURL); got != want.referer {
			t.Fatalf("siteReferer(%q) = %q, want %q", baseURL, got, want.referer)
		}
	}
}

func TestCoverageResponseMediaTypeVariants(t *testing.T) {
	cases := map[string]struct {
		header http.Header
		body   []byte
		want   string
	}{
		"missing header with jpeg body": {
			header: nil,
			body:   submissionCovJPEGMagic,
			want:   "image/jpeg",
		},
		"missing header with empty body": {
			header: nil,
			body:   nil,
			want:   "",
		},
		"blank header with body": {
			header: http.Header{"Content-Type": []string{"   "}},
			body:   []byte("plain text"),
			want:   "text/plain; charset=utf-8",
		},
		"uppercase header with parameters": {
			header: http.Header{"Content-Type": []string{"IMAGE/PNG; charset=utf-8"}},
			body:   []byte{0x89, 'P', 'N', 'G'},
			want:   "image/png",
		},
		"malformed header": {
			header: http.Header{"Content-Type": []string{"image/jpeg; charset="}},
			body:   submissionCovJPEGMagic,
			want:   "image/jpeg; charset=",
		},
		"plain header": {
			header: http.Header{"Content-Type": []string{" image/webp "}},
			body:   nil,
			want:   "image/webp",
		},
		"header without parameters": {
			header: http.Header{"Content-Type": []string{"image/svg+xml"}},
			body:   []byte("<svg/>"),
			want:   "image/svg+xml",
		},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			if got := responseMediaType(testCase.header, testCase.body); got != testCase.want {
				t.Fatalf("responseMediaType = %q, want %q", got, testCase.want)
			}
		})
	}
}

func TestCoverageExpandSubmitRouteTrimsAndEscapes(t *testing.T) {
	route, err := expandSubmitRoute("  /fe/api/problem/submit/{pid}  ", "P 1001")
	if err != nil {
		t.Fatalf("expandSubmitRoute: %v", err)
	}
	if route != "/fe/api/problem/submit/P%201001" {
		t.Fatalf("route = %q", route)
	}
}

func TestCoverageExpandSubmitRouteRejectsDotSegments(t *testing.T) {
	for _, problemID := range []string{".", "..", " . ", " .. "} {
		if route, err := expandSubmitRoute("/fe/api/problem/submit/{pid}", problemID); err == nil {
			t.Fatalf("expandSubmitRoute(%q) = %q, want error", problemID, route)
		} else if !errors.Is(err, domain.ErrUsage) {
			t.Fatalf("expandSubmitRoute(%q) error = %v, want ErrUsage", problemID, err)
		}
	}
}
