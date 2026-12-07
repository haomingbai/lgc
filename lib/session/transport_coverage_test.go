package session

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

func TestCoverageNormalizeBaseURL(t *testing.T) {
	tests := []struct {
		raw   string
		want  string
		error bool
	}{
		{raw: "", want: defaultBaseURL},
		{raw: " https://Example.COM/ ", want: "https://example.com"},
		{raw: "HTTPS://example.com:8443", want: "https://example.com:8443"},
		{raw: "http://[::1]:8080", want: "http://[::1]:8080"},
		{raw: "http://[::1]", want: "http://[::1]"},
		{raw: "ftp://example.com", error: true},
		{raw: "https://", error: true},
		{raw: "https://user:pass@example.com", error: true},
		{raw: "https://example.com/?q=1", error: true},
		{raw: "https://example.com/#fragment", error: true},
		{raw: "://bad", error: true},
	}
	for _, test := range tests {
		got, err := normalizeBaseURL(test.raw)
		if test.error {
			if err == nil {
				t.Fatalf("normalizeBaseURL(%q) unexpectedly succeeded", test.raw)
			}
			continue
		}
		if err != nil || got.String() != test.want {
			t.Fatalf("normalizeBaseURL(%q) = %v, %v; want %q", test.raw, got, err, test.want)
		}
	}
}

func TestCoverageSameOriginAndHostKey(t *testing.T) {
	httpURL := covSessParseURL(t, "http://example.com")
	httpPort := covSessParseURL(t, "http://example.com:80")
	httpsURL := covSessParseURL(t, "https://example.com")
	if sameOrigin(nil, httpURL) || sameOrigin(httpURL, nil) {
		t.Fatal("nil origin matched")
	}
	if !sameOrigin(httpURL, httpPort) {
		t.Fatal("default http port did not match")
	}
	if sameOrigin(httpURL, httpsURL) {
		t.Fatal("different schemes matched")
	}
	if hostKey(httpsURL) != "example.com:443" || hostKey(httpURL) != "example.com:80" {
		t.Fatalf("hostKey = %q, %q", hostKey(httpsURL), hostKey(httpURL))
	}
	ipv6 := covSessParseURL(t, "https://[::1]:8443")
	if hostKey(ipv6) != "[::1]:8443" {
		t.Fatalf("ipv6 hostKey = %q", hostKey(ipv6))
	}
}

type covSessErrorReader struct{}

func (covSessErrorReader) Read([]byte) (int, error) {
	return 0, errors.New("boom")
}

func TestCoverageReadBounded(t *testing.T) {
	data, err := readBounded(strings.NewReader("abc"), 3)
	if err != nil || string(data) != "abc" {
		t.Fatalf("exact limit = %q, %v", data, err)
	}
	if _, err := readBounded(strings.NewReader("abcd"), 3); !errors.Is(err, errBodyTooLarge) {
		t.Fatalf("over limit error = %v", err)
	}
	if _, err := readBounded(covSessErrorReader{}, 3); err == nil || errors.Is(err, errBodyTooLarge) {
		t.Fatalf("reader error = %v", err)
	}
}

func TestCoverageDoValidationAndHeaders(t *testing.T) {
	session, err := NewSession(SessionOptions{BaseURL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer session.Close()
	if _, err := session.Do(nil, portRequest(http.MethodGet, "/", nil)); !errors.Is(err, domain.ErrUsage) {
		t.Fatalf("nil context error = %v", err)
	}
	for _, path := range []string{"", "relative", "//host/path", "https://example.com/path"} {
		if _, err := session.Do(context.Background(), portRequest(http.MethodGet, path, nil)); err == nil {
			t.Fatalf("path %q unexpectedly succeeded", path)
		}
	}

	var (
		mu       sync.Mutex
		requests []*http.Request
	)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		mu.Lock()
		requests = append(requests, request.Clone(context.Background()))
		mu.Unlock()
		_, _ = fmt.Fprint(writer, "ok")
	}))
	defer server.Close()
	instance, err := NewSession(SessionOptions{BaseURL: server.URL})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer instance.Close()

	header := http.Header{}
	header.Set("Cookie", "stolen=1")
	header.Set("User-Agent", "custom-agent")
	if _, err := instance.Do(context.Background(), port.AuthorizedRequest{
		Method: "  ", Path: "/", Header: header,
	}); err != nil {
		t.Fatalf("Do: %v", err)
	}
	if _, err := instance.Do(context.Background(), port.AuthorizedRequest{
		Method: http.MethodGet, Path: "/",
	}); err != nil {
		t.Fatalf("Do: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(requests) != 2 {
		t.Fatalf("requests = %d", len(requests))
	}
	if requests[0].Method != http.MethodGet {
		t.Fatalf("blank method = %q", requests[0].Method)
	}
	if requests[0].Header.Get("Cookie") != "" {
		t.Fatal("caller-supplied Cookie header was not stripped")
	}
	if requests[0].Header.Get("User-Agent") != "custom-agent" {
		t.Fatalf("custom user agent = %q", requests[0].Header.Get("User-Agent"))
	}
	if requests[1].Header.Get("User-Agent") != browserUserAgent {
		t.Fatalf("default user agent = %q", requests[1].Header.Get("User-Agent"))
	}
	if requests[1].Header.Get("Accept-Language") != browserAcceptLanguage {
		t.Fatalf("accept language = %q", requests[1].Header.Get("Accept-Language"))
	}
}

func TestCoverageDoTooManyRedirects(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		http.Redirect(writer, request, "/loop", http.StatusFound)
	}))
	defer server.Close()
	instance, err := NewSession(SessionOptions{BaseURL: server.URL})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer instance.Close()
	_, err = instance.Do(context.Background(), portRequest(http.MethodGet, "/loop", nil))
	if !errors.Is(err, domain.ErrMalformedUpstream) {
		t.Fatalf("redirect error = %v", err)
	}
}

func TestCoverageParseCSRFTokenVariants(t *testing.T) {
	tests := []struct {
		body string
		want string
	}{
		{body: `<meta name="csrf-token" content="double">`, want: "double"},
		{body: `<meta name='csrf-token' content='single'>`, want: "single"},
		{body: `<meta name=csrf-token content=unquoted>`, want: "unquoted"},
		{body: `<meta name="csrf-token" content="one" content="two">`, want: "one"},
		{body: `<META NAME="CSRF-TOKEN" CONTENT="upper">`, want: "upper"},
		{body: `<meta name="csrf-token" content="a&amp;b">`, want: "a&b"},
		{body: `<meta name="other" content="x">`, want: ""},
		{body: `<meta name="csrf-token">`, want: ""},
		{body: `no tags`, want: ""},
	}
	for _, test := range tests {
		if got := parseCSRFToken([]byte(test.body)); got != test.want {
			t.Fatalf("parseCSRFToken(%q) = %q, want %q", test.body, got, test.want)
		}
	}
}

func TestCoverageParseChallengeCookieVariants(t *testing.T) {
	tests := []struct {
		body string
		want string
	}{
		{body: `document.cookie="C3VK=abc; path=/"`, want: "abc"},
		{body: `C3VK=a&amp;b`, want: "a&"},
		{body: `no challenge`, want: ""},
		{body: "C3VK=" + strings.Repeat("a", 257), want: ""},
		{body: "C3VK=a\x01b", want: ""},
	}
	for _, test := range tests {
		if got := parseChallengeCookie([]byte(test.body)); got != test.want {
			t.Fatalf("parseChallengeCookie(%q) = %q, want %q", test.body, got, test.want)
		}
	}
}

func TestCoverageEnsureCSRFErrorPaths(t *testing.T) {
	tests := []struct {
		name    string
		root    int
		login   int
		rootOK  string
		loginOK string
		errorIs error
	}{
		{name: "root forbidden", root: http.StatusForbidden, login: 200, errorIs: domain.ErrUnauthenticated},
		{name: "root server error", root: http.StatusInternalServerError, login: 200, errorIs: domain.ErrMalformedUpstream},
		{name: "no token anywhere", root: 200, login: 200, errorIs: domain.ErrMalformedUpstream},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				switch request.URL.Path {
				case "/":
					writer.WriteHeader(test.root)
					_, _ = fmt.Fprint(writer, test.rootOK)
				case "/auth/login":
					writer.WriteHeader(test.login)
					_, _ = fmt.Fprint(writer, test.loginOK)
				default:
					http.NotFound(writer, request)
				}
			}))
			defer server.Close()
			instance, err := NewSession(SessionOptions{BaseURL: server.URL, RequestTimeout: time.Second})
			if err != nil {
				t.Fatalf("NewSession: %v", err)
			}
			defer instance.Close()
			if _, err := instance.EnsureCSRF(context.Background()); !errors.Is(err, test.errorIs) {
				t.Fatalf("error = %v, want %v", err, test.errorIs)
			}
		})
	}
}

func TestCoverageEnsureCSRFCachedAndCleared(t *testing.T) {
	var requests int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		atomic.AddInt32(&requests, 1)
		_, _ = fmt.Fprint(writer, `<meta name="csrf-token" content="token">`)
	}))
	defer server.Close()
	instance, err := NewSession(SessionOptions{BaseURL: server.URL})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer instance.Close()
	token, err := instance.EnsureCSRF(context.Background())
	if err != nil || token != "token" {
		t.Fatalf("first token = %q, %v", token, err)
	}
	first := atomic.LoadInt32(&requests)
	if _, err := instance.EnsureCSRF(context.Background()); err != nil {
		t.Fatalf("cached EnsureCSRF: %v", err)
	}
	if current := atomic.LoadInt32(&requests); current != first {
		t.Fatalf("cached token made %d extra requests", current-first)
	}
	instance.ClearCSRF()
	token, err = instance.EnsureCSRF(context.Background())
	if err != nil || token != "token" {
		t.Fatalf("refreshed token = %q, %v", token, err)
	}
	if atomic.LoadInt32(&requests) <= first {
		t.Fatal("ClearCSRF did not force a refresh")
	}
}

func TestCoverageDoC3VKChallengeReplay(t *testing.T) {
	var requests int32
	var seenCookies []string
	var seenHeaders []string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/_lfe/config/auth":
			count := atomic.AddInt32(&requests, 1)
			seenHeaders = append(seenHeaders, request.Header.Get("X-Custom"))
			if cookie, err := request.Cookie("C3VK"); err == nil {
				seenCookies = append(seenCookies, cookie.Value)
			} else {
				seenCookies = append(seenCookies, "")
			}
			if count == 1 {
				writer.Header().Set("Content-Type", "text/html")
				_, _ = fmt.Fprint(writer, `<script>window.open("/_lfe/config/auth","_self");`+
					`document.cookie="C3VK=challenge-1; path=/; max-age=300;"</script>`)
				return
			}
			writer.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(writer, `{"ok":true}`)
		case "/sniff":
			count := atomic.AddInt32(&requests, 1)
			if count == 1 {
				writer.Header().Set("Content-Type", "text/plain")
				_, _ = fmt.Fprint(writer, " \n<script>document.cookie=\"C3VK=sniff-2; path=/\"</script>")
				return
			}
			writer.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(writer, `{"sniffed":true}`)
		case "/next":
			cookie, err := request.Cookie("C3VK")
			if err != nil {
				http.Error(writer, "missing C3VK", http.StatusBadRequest)
				return
			}
			_, _ = fmt.Fprint(writer, cookie.Value)
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()

	instance, err := NewSession(SessionOptions{
		BaseURL:        server.URL,
		RequestTimeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer instance.Close()

	header := http.Header{}
	header.Set("X-Custom", "keep-me")
	resp, err := instance.Do(context.Background(), port.AuthorizedRequest{
		Method: http.MethodGet,
		Path:   "/_lfe/config/auth",
		Header: header,
	})
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	if resp.StatusCode != http.StatusOK || string(resp.Body) != `{"ok":true}` {
		t.Fatalf("resp = %d %q", resp.StatusCode, resp.Body)
	}
	if got := atomic.LoadInt32(&requests); got != 2 {
		t.Fatalf("requests = %d, want 2", got)
	}
	if len(seenCookies) != 2 || seenCookies[0] != "" || seenCookies[1] != "challenge-1" {
		t.Fatalf("seenCookies = %v, want [\"\" \"challenge-1\"]", seenCookies)
	}
	if len(seenHeaders) != 2 || seenHeaders[0] != "keep-me" || seenHeaders[1] != "keep-me" {
		t.Fatalf("seenHeaders = %v, want keep-me on both attempts", seenHeaders)
	}
	if got, ok := instance.jar.cookieValue(instance.cookieURL("/"), "C3VK"); !ok || got != "challenge-1" {
		t.Fatalf("jar C3VK = %q, %v; want challenge-1", got, ok)
	}

	nextResp, err := instance.Do(context.Background(), portRequest(http.MethodGet, "/next", nil))
	if err != nil {
		t.Fatalf("Do /next: %v", err)
	}
	if nextResp.StatusCode != http.StatusOK || string(nextResp.Body) != "challenge-1" {
		t.Fatalf("nextResp = %d %q, want 200 challenge-1", nextResp.StatusCode, nextResp.Body)
	}

	atomic.StoreInt32(&requests, 0)
	sniffResp, err := instance.Do(context.Background(), portRequest("get", "/sniff", nil))
	if err != nil {
		t.Fatalf("Do /sniff: %v", err)
	}
	if sniffResp.StatusCode != http.StatusOK || string(sniffResp.Body) != `{"sniffed":true}` {
		t.Fatalf("sniffResp = %d %q", sniffResp.StatusCode, sniffResp.Body)
	}
	if got := atomic.LoadInt32(&requests); got != 2 {
		t.Fatalf("sniff requests = %d, want 2", got)
	}
	if got, ok := instance.jar.cookieValue(instance.cookieURL("/"), "C3VK"); !ok || got != "sniff-2" {
		t.Fatalf("jar C3VK after sniff = %q, %v; want sniff-2", got, ok)
	}
}

func TestCoverageDoC3VKChallengeStopsAfterOneReplay(t *testing.T) {
	var requests int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		count := atomic.AddInt32(&requests, 1)
		writer.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprintf(writer, `<script>document.cookie="C3VK=loop-%d; path=/"</script>`, count)
	}))
	defer server.Close()

	instance, err := NewSession(SessionOptions{
		BaseURL:        server.URL,
		RequestTimeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer instance.Close()

	resp, err := instance.Do(context.Background(), portRequest(http.MethodGet, "/loop-c3vk", nil))
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	if got := atomic.LoadInt32(&requests); got != 2 {
		t.Fatalf("requests = %d, want 2 (at most one replay)", got)
	}
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(resp.Body), "C3VK=loop-2") {
		t.Fatalf("resp = %d %q, want second challenge response", resp.StatusCode, resp.Body)
	}
}

func TestCoverageDoC3VKChallengeSkipsNonChallengesAndNonGet(t *testing.T) {
	largeHTML := "<html>" + strings.Repeat("a", maxChallengeBodyBytes) + `<script>C3VK=too-large</script></html>`
	cases := []struct {
		name        string
		method      string
		status      int
		contentType string
		body        string
	}{
		{
			name:        "post is never replayed",
			method:      http.MethodPost,
			status:      http.StatusOK,
			contentType: "text/html",
			body:        `<script>document.cookie="C3VK=post-val; path=/"</script>`,
		},
		{
			name:        "large html over 4096 bytes",
			method:      http.MethodGet,
			status:      http.StatusOK,
			contentType: "text/html",
			body:        largeHTML,
		},
		{
			name:        "json containing C3VK",
			method:      http.MethodGet,
			status:      http.StatusOK,
			contentType: "application/json",
			body:        `{"note":"<script>document.cookie=\"C3VK=json-val\"</script>"}`,
		},
		{
			name:        "html with csrf meta tag",
			method:      http.MethodGet,
			status:      http.StatusOK,
			contentType: "text/html",
			body:        `<meta name="csrf-token" content="real-csrf"><script>C3VK=ignored</script>`,
		},
		{
			name:        "non-200 status",
			method:      http.MethodGet,
			status:      http.StatusForbidden,
			contentType: "text/html",
			body:        `<script>document.cookie="C3VK=forbidden"</script>`,
		},
		{
			name:        "empty body",
			method:      http.MethodGet,
			status:      http.StatusOK,
			contentType: "text/html",
			body:        "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var requests int32
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				atomic.AddInt32(&requests, 1)
				if tc.contentType != "" {
					writer.Header().Set("Content-Type", tc.contentType)
				}
				writer.WriteHeader(tc.status)
				_, _ = fmt.Fprint(writer, tc.body)
			}))
			defer server.Close()

			instance, err := NewSession(SessionOptions{
				BaseURL:        server.URL,
				RequestTimeout: 2 * time.Second,
			})
			if err != nil {
				t.Fatalf("NewSession: %v", err)
			}
			defer instance.Close()

			resp, err := instance.Do(context.Background(), portRequest(tc.method, "/test", []byte("{}")))
			if err != nil {
				t.Fatalf("Do: %v", err)
			}
			if got := atomic.LoadInt32(&requests); got != 1 {
				t.Fatalf("requests = %d, want 1", got)
			}
			if resp.StatusCode != tc.status || string(resp.Body) != tc.body {
				t.Fatalf("resp = %d len=%d, want %d len=%d", resp.StatusCode, len(resp.Body), tc.status, len(tc.body))
			}
			if _, ok := instance.jar.cookieValue(instance.cookieURL("/"), "C3VK"); ok {
				t.Fatal("unexpected C3VK cookie persisted in jar")
			}
		})
	}
}

func TestCoverageDoC3VKChallengeHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var requests int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		atomic.AddInt32(&requests, 1)
		writer.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprint(writer, `<script>document.cookie="C3VK=cancel-me; path=/"</script>`)
		cancel()
	}))
	defer server.Close()

	instance, err := NewSession(SessionOptions{
		BaseURL:        server.URL,
		RequestTimeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer instance.Close()

	_, err = instance.Do(ctx, portRequest(http.MethodGet, "/cancel", nil))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if got := atomic.LoadInt32(&requests); got != 1 {
		t.Fatalf("requests = %d, want 1", got)
	}
	if _, ok := instance.jar.cookieValue(instance.cookieURL("/"), "C3VK"); ok {
		t.Fatal("canceled request persisted C3VK cookie in jar")
	}
}

func TestCoverageLoginPageC3VKChallengeHandledByTransport(t *testing.T) {
	var loginRequests int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/auth/login":
			count := atomic.AddInt32(&loginRequests, 1)
			if count == 1 {
				writer.Header().Set("Content-Type", "text/html")
				_, _ = fmt.Fprint(writer, `<script>document.cookie="C3VK=login-c3vk; path=/"</script>`)
				return
			}
			cookie, err := request.Cookie("C3VK")
			if err != nil || cookie.Value != "login-c3vk" {
				http.Error(writer, "missing C3VK", http.StatusBadRequest)
				return
			}
			_, _ = fmt.Fprint(writer, `<meta name="csrf-token" content="login-csrf">`)
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()

	instance, err := NewSession(SessionOptions{
		BaseURL:        server.URL,
		RequestTimeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer instance.Close()

	token, err := instance.fetchLoginCSRF(context.Background())
	if err != nil {
		t.Fatalf("fetchLoginCSRF: %v", err)
	}
	if token != "login-csrf" {
		t.Fatalf("token = %q, want login-csrf", token)
	}
	if got := atomic.LoadInt32(&loginRequests); got != 2 {
		t.Fatalf("loginRequests = %d, want 2", got)
	}
}
