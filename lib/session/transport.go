package session

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

// Do performs an authorized same-origin request through the shared transport.
func (s *LuoguSession) Do(
	ctx context.Context,
	request port.AuthorizedRequest,
) (port.AuthorizedResponse, error) {
	status, header, body, err := s.do(
		ctx,
		request.Method,
		request.Path,
		request.Header,
		request.Body,
	)
	if err != nil {
		return port.AuthorizedResponse{}, err
	}
	return port.AuthorizedResponse{
		StatusCode: status,
		Header:     header,
		Body:       body,
	}, nil
}

// do performs one bounded same-origin exchange, transparently handling at most
// one short C3VK anti-bot challenge on GET requests.
func (s *LuoguSession) do(
	ctx context.Context,
	method string,
	path string,
	header http.Header,
	body []byte,
) (int, http.Header, []byte, error) {
	if ctx == nil {
		return 0, nil, nil, domain.Wrap(domain.ErrUsage, "session request", errNilContext)
	}
	method = strings.ToUpper(strings.TrimSpace(method))
	if method == "" {
		method = http.MethodGet
	}
	requestURL, err := s.resolve(path)
	if err != nil {
		return 0, nil, nil, err
	}
	s.mu.RLock()
	closed := s.closed
	timeout := s.options.RequestTimeout
	s.mu.RUnlock()
	if closed {
		return 0, nil, nil, s.closedError()
	}

	requestContext := ctx
	if timeout > 0 {
		var cancel context.CancelFunc
		requestContext, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	status, responseHeader, data, err := s.doOnce(
		requestContext,
		method,
		path,
		requestURL,
		header,
		body,
	)
	if err != nil {
		return 0, nil, nil, err
	}
	if method == http.MethodGet && status == http.StatusOK && isC3VKChallenge(responseHeader, data) {
		if err := requestContext.Err(); err != nil {
			return 0, nil, nil, err
		}
		s.jar.SetCookies(s.origin, []*http.Cookie{{
			Name:   "C3VK",
			Value:  parseChallengeCookie(data),
			Path:   "/",
			MaxAge: challengeCookieMaxAge,
		}})
		return s.doOnce(requestContext, method, path, requestURL, header, body)
	}
	return status, responseHeader, data, nil
}

func (s *LuoguSession) doOnce(
	ctx context.Context,
	method string,
	path string,
	requestURL *url.URL,
	header http.Header,
	body []byte,
) (int, http.Header, []byte, error) {
	request, err := buildHTTPRequest(ctx, method, requestURL, header, body)
	if err != nil {
		return 0, nil, nil, err
	}

	response, err := s.client.Do(request)
	if err != nil {
		if response != nil && response.Body != nil {
			_ = response.Body.Close()
		}
		return 0, nil, nil, classifyTransportError(method, path, err)
	}
	defer func() {
		_ = response.Body.Close()
	}()

	data, err := readBounded(response.Body, maxResponseBody)
	if err != nil {
		return 0, nil, nil, classifyResponseReadError(method, path, err)
	}
	return response.StatusCode, response.Header.Clone(), data, nil
}

func isC3VKChallenge(header http.Header, data []byte) bool {
	if len(data) == 0 || len(data) > maxChallengeBodyBytes {
		return false
	}
	if !isHTMLResponse(header, data) {
		return false
	}
	if parseCSRFToken(data) != "" {
		return false
	}
	return parseChallengeCookie(data) != ""
}

func isHTMLResponse(header http.Header, data []byte) bool {
	if strings.Contains(strings.ToLower(header.Get("Content-Type")), "text/html") {
		return true
	}
	trimmed := bytes.TrimLeft(data, " \t\r\n")
	return len(trimmed) > 0 && trimmed[0] == '<'
}

func buildHTTPRequest(
	ctx context.Context,
	method string,
	requestURL *url.URL,
	header http.Header,
	body []byte,
) (*http.Request, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequestWithContext(ctx, method, requestURL.String(), reader)
	if err != nil {
		return nil, fmt.Errorf("session request: %w", err)
	}
	headers := header.Clone()
	if headers == nil {
		headers = make(http.Header)
	}
	// The jar owns cookies; a caller-supplied Cookie header must not bypass it.
	headers.Del("Cookie")
	if headers.Get("User-Agent") == "" {
		headers.Set("User-Agent", browserUserAgent)
	}
	if headers.Get("Accept-Language") == "" {
		headers.Set("Accept-Language", browserAcceptLanguage)
	}
	request.Header = headers
	if body != nil {
		request.ContentLength = int64(len(body))
	}
	return request, nil
}

func classifyTransportError(method, path string, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if errors.Is(err, errCrossOriginRedirect) || errors.Is(err, errTooManyRedirects) {
		return domain.Wrap(domain.ErrMalformedUpstream, "session request", err)
	}
	return fmt.Errorf("session request %s %s: %w", method, path, err)
}

func classifyResponseReadError(method, path string, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if errors.Is(err, errBodyTooLarge) {
		return domain.Wrap(domain.ErrMalformedUpstream, "session response", err)
	}
	return fmt.Errorf("session response %s %s: %w", method, path, err)
}

// resolve builds a same-origin absolute URL from a root-relative path.
func (s *LuoguSession) resolve(path string) (*url.URL, error) {
	if path == "" || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return nil, domain.Wrap(
			domain.ErrUsage,
			"session request path",
			fmt.Errorf("path must begin with a single %q", "/"),
		)
	}
	reference, err := url.Parse(path)
	if err != nil {
		return nil, domain.Wrap(domain.ErrUsage, "session request path", err)
	}
	if reference.IsAbs() || reference.Host != "" || reference.User != nil {
		return nil, domain.Wrap(domain.ErrUsage, "session request path", errCrossOriginRequest)
	}
	resolved := s.origin.ResolveReference(reference)
	if !sameOrigin(resolved, s.origin) {
		return nil, domain.Wrap(domain.ErrMalformedUpstream, "session request path", errCrossOriginRequest)
	}
	return resolved, nil
}

func (s *LuoguSession) cookieURL(path string) *url.URL {
	return &url.URL{Scheme: s.origin.Scheme, Host: s.origin.Host, Path: path}
}

func (s *LuoguSession) closedError() error {
	return domain.Wrap(domain.ErrUnauthenticated, "session", errSessionClosed)
}

// normalizeBaseURL validates and canonicalizes the configured origin.
func normalizeBaseURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = defaultBaseURL
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return nil, domain.Wrap(domain.ErrUsage, "session base URL", err)
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, domain.Wrap(
			domain.ErrUsage,
			"session base URL",
			fmt.Errorf("unsupported scheme %q", parsed.Scheme),
		)
	}
	if parsed.Host == "" {
		return nil, domain.Wrap(domain.ErrUsage, "session base URL", errors.New("missing host"))
	}
	if parsed.User != nil {
		return nil, domain.Wrap(domain.ErrUsage, "session base URL", errors.New("user info is not allowed"))
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, domain.Wrap(domain.ErrUsage, "session base URL", errors.New("query and fragment are not allowed"))
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return nil, domain.Wrap(domain.ErrUsage, "session base URL", errors.New("missing host"))
	}
	origin := &url.URL{Scheme: scheme}
	switch port := parsed.Port(); {
	case port != "":
		origin.Host = net.JoinHostPort(host, port)
	case strings.Contains(host, ":"):
		origin.Host = "[" + host + "]"
	default:
		origin.Host = host
	}
	return origin, nil
}

// sameOrigin reports whether two URLs share a scheme, host, and effective port.
func sameOrigin(a, b *url.URL) bool {
	if a == nil || b == nil {
		return false
	}
	return strings.EqualFold(a.Scheme, b.Scheme) && hostKey(a) == hostKey(b)
}

func hostKey(u *url.URL) string {
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port == "" {
		switch strings.ToLower(u.Scheme) {
		case "https":
			port = "443"
		case "http":
			port = "80"
		}
	}
	if strings.Contains(host, ":") {
		return "[" + host + "]:" + port
	}
	return host + ":" + port
}

// readBounded reads at most limit bytes and reports an over-limit body.
func readBounded(reader io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errBodyTooLarge
	}
	return data, nil
}

// clearBytes overwrites a transient secret buffer.
func clearBytes(data []byte) {
	for i := range data {
		data[i] = 0
	}
}
