// Package session owns authenticated Luogu state and authorized transport
// access.
package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/haomingbai/lgc/lib/captcha"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

const (
	// defaultBaseURL is used when the caller does not select an origin.
	defaultBaseURL = "https://www.luogu.com.cn"
	// defaultRequestTimeout bounds one request when no policy is supplied.
	defaultRequestTimeout = 30 * time.Second
	// maxResponseBody bounds every response body owned by this package.
	maxResponseBody = int64(8 << 20)
	// maxRedirects bounds a single redirect chain.
	maxRedirects = 10
	// maxLoginAttempts is the total number of password POSTs, including the
	// first one, for one Login call.
	maxLoginAttempts = 3
	// browserUserAgent is the browser-like identity used for every request.
	browserUserAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 " +
		"(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	// browserAcceptLanguage matches the captured client behavior.
	browserAcceptLanguage = "zh-CN,zh;q=0.9,en;q=0.8"
	// loginPath is the login page that carries the login CSRF metadata.
	loginPath = "/auth/login"
	// passwordLoginPath is the verified password authentication endpoint.
	passwordLoginPath = "/do-auth/password"
	// loginCaptchaPath is the verified login challenge endpoint.
	loginCaptchaPath = "/lg4/captcha"
)

var (
	errSessionClosed         = errors.New("session closed")
	errNilContext            = errors.New("nil context")
	errMissingCredentials    = errors.New("account and password are required")
	errNoCaptchaSolver       = errors.New("CAPTCHA solver is not configured")
	errMissingCSRFToken      = errors.New("CSRF token metadata not found")
	errCaptchaRejected       = errors.New("CAPTCHA challenge rejected")
	errMissingSessionCookies = errors.New("required session cookies were not set")
	errEmptyCaptchaImage     = errors.New("CAPTCHA challenge image is empty")
	errCaptchaNotImage       = errors.New("CAPTCHA challenge is not an image")
	errCrossOriginRequest    = errors.New("request is not same-origin")
	errCrossOriginRedirect   = errors.New("cross-origin redirect rejected")
	errTooManyRedirects      = errors.New("too many redirects")
	errBodyTooLarge          = errors.New("response body exceeds limit")
)

// SessionOptions contains dependencies and transport policy for a session.
type SessionOptions struct {
	BaseURL        string
	RequestTimeout time.Duration
	CaptchaSolver  port.CaptchaSolver
}

// Credentials are transient inputs to a login operation.
type Credentials struct {
	Account  string
	Password string
}

// String redacts the transient password.
func (Credentials) String() string {
	return "session.Credentials{Password:<redacted>}"
}

// GoString prevents the transient password from appearing in diagnostic
// formatting.
func (Credentials) GoString() string {
	return "session.Credentials{Password:<redacted>}"
}

// UserInfo is the independently available user portion of session state.
type UserInfo struct {
	Account string
	Locked  bool
}

// SessionInfo is the independently available authenticated-state portion.
type SessionInfo struct {
	cookies   []byte
	csrfToken string
	syncToken string
}

// SessionSnapshot is an immutable, versioned restoration value. Its secret
// fields intentionally remain private.
type SessionSnapshot struct {
	version int
	user    *UserInfo
	session *SessionInfo
}

// LuoguSession owns authenticated state and one reusable HTTP client.
type LuoguSession struct {
	mu      sync.RWMutex
	loginMu sync.Mutex

	options   SessionOptions
	user      *UserInfo
	session   *SessionInfo
	csrfToken string
	jar       *cookieJar
	client    *http.Client
	transport *http.Transport
	origin    *url.URL
	closed    bool
}

// NewSession creates an empty session with explicitly supplied dependencies.
func NewSession(options SessionOptions) (*LuoguSession, error) {
	if options.RequestTimeout <= 0 {
		options.RequestTimeout = defaultRequestTimeout
	}
	origin, err := normalizeBaseURL(options.BaseURL)
	if err != nil {
		return nil, err
	}
	options.BaseURL = origin.String()

	jar := newCookieJar()
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          16,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	client := &http.Client{
		Transport: transport,
		Jar:       jar,
		CheckRedirect: func(request *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return errTooManyRedirects
			}
			if !sameOrigin(request.URL, origin) {
				return errCrossOriginRedirect
			}
			return nil
		},
	}
	return &LuoguSession{
		options:   options,
		jar:       jar,
		client:    client,
		transport: transport,
		origin:    origin,
	}, nil
}

// RestoreSession restores explicit state without performing network I/O.
func RestoreSession(
	options SessionOptions,
	snapshot SessionSnapshot,
) (*LuoguSession, error) {
	s, err := NewSession(options)
	if err != nil {
		return nil, err
	}
	if snapshot.version != 0 && snapshot.version != snapshotVersion {
		_ = s.Close()
		return nil, domain.Wrap(
			domain.ErrUnauthenticated,
			"restore session",
			fmt.Errorf("unsupported snapshot version %d", snapshot.version),
		)
	}
	if snapshot.user != nil {
		user := *snapshot.user
		s.user = &user
	}
	if snapshot.session != nil {
		records, err := decodeCookieRecords(snapshot.session.cookies)
		if err != nil {
			_ = s.Close()
			return nil, domain.Wrap(domain.ErrUnauthenticated, "restore session", err)
		}
		s.jar.restore(records)
		s.session = &SessionInfo{
			csrfToken: snapshot.session.csrfToken,
			syncToken: snapshot.session.syncToken,
		}
		s.csrfToken = snapshot.session.csrfToken
	}
	return s, nil
}

// Login performs the password authentication workflow.
func (s *LuoguSession) Login(ctx context.Context, credentials Credentials) error {
	if strings.TrimSpace(credentials.Account) == "" || credentials.Password == "" {
		return domain.Wrap(domain.ErrUsage, "login", errMissingCredentials)
	}

	// Serialize the whole challenge workflow so two logins cannot interleave
	// one-time challenge state.
	s.loginMu.Lock()
	defer s.loginMu.Unlock()

	s.mu.RLock()
	closed := s.closed
	solver := s.options.CaptchaSolver
	s.mu.RUnlock()
	if closed {
		return s.closedError()
	}
	if solver == nil {
		return domain.Wrap(domain.ErrCaptchaRequired, "login", errNoCaptchaSolver)
	}

	// A failed login must not destroy an already usable session. Snapshot the
	// jar and restore it unless the login fully succeeds.
	original := s.jar.snapshot()
	authenticated := false
	defer func() {
		if authenticated {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.closed {
			return
		}
		s.jar.restore(original)
	}()

	csrfToken, err := s.fetchLoginCSRF(ctx)
	if err != nil {
		return err
	}

	for attempt := 1; attempt <= maxLoginAttempts; attempt++ {
		image, mediaType, err := s.fetchChallenge(ctx, loginCaptchaPath, s.origin.String()+loginPath)
		if err != nil {
			return err
		}
		rawAnswer, err := solver.Solve(ctx, domain.CaptchaChallenge{
			Kind:      domain.CaptchaLogin,
			MediaType: mediaType,
			Image:     image,
		})
		if err != nil {
			if ctx.Err() != nil {
				return domain.Wrap(domain.ErrCaptchaRequired, "login captcha solver", ctx.Err())
			}
			// Recognition can fail for one image without meaning the whole
			// login must fail. Obtain a fresh single-use challenge while
			// attempts remain.
			if attempt < maxLoginAttempts {
				continue
			}
			return domain.Wrap(domain.ErrCaptchaRequired, "login captcha solver", err)
		}
		answer, err := captcha.NormalizeAnswer(rawAnswer, captcha.DefaultMaxAnswerBytes)
		if err != nil {
			if attempt < maxLoginAttempts {
				continue
			}
			return err
		}

		requestBody, err := json.Marshal(passwordLoginRequest{
			Username: credentials.Account,
			Password: credentials.Password,
			Captcha:  answer,
		})
		if err != nil {
			return fmt.Errorf("login request encode: %w", err)
		}
		headers := http.Header{}
		headers.Set("Content-Type", "application/json")
		headers.Set("Accept", "application/json, text/plain, */*")
		headers.Set("X-Requested-With", "XMLHttpRequest")
		headers.Set("X-CSRF-Token", csrfToken)
		headers.Set("Origin", s.origin.String())
		headers.Set("Referer", s.origin.String()+loginPath)

		status, _, responseBody, err := s.do(ctx, http.MethodPost, passwordLoginPath, headers, requestBody)
		clearBytes(requestBody)
		if err != nil {
			return err
		}

		if status == http.StatusOK {
			response, err := decodePasswordLoginResponse(responseBody)
			if err != nil {
				return domain.Wrap(domain.ErrMalformedUpstream, "login", err)
			}
			cookieURL := s.cookieURL("/")
			if _, ok := s.jar.cookieValue(cookieURL, "_uid"); !ok {
				return domain.Wrap(domain.ErrMalformedUpstream, "login", errMissingSessionCookies)
			}
			if _, ok := s.jar.cookieValue(cookieURL, "__client_id"); !ok {
				return domain.Wrap(domain.ErrMalformedUpstream, "login", errMissingSessionCookies)
			}

			account := strings.TrimSpace(response.Username)
			if account == "" {
				account = credentials.Account
			}
			s.mu.Lock()
			if s.closed {
				s.mu.Unlock()
				return s.closedError()
			}
			s.user = &UserInfo{Account: account, Locked: response.Locked}
			s.session = &SessionInfo{syncToken: response.SyncToken}
			s.csrfToken = ""
			s.mu.Unlock()
			authenticated = true

			// Refresh the authenticated CSRF token. Failure is not fatal: the
			// cached value stays empty and the next EnsureCSRF retries.
			_, _ = s.EnsureCSRF(ctx)
			return nil
		}

		var failure loginFailure
		_ = json.Unmarshal(responseBody, &failure)
		if strings.Contains(failure.ErrorType, "CaptchaChallengeException") {
			if attempt < maxLoginAttempts {
				continue
			}
			return domain.Wrap(domain.ErrCaptchaRequired, "login captcha", errCaptchaRejected)
		}
		return domain.Wrap(
			domain.ErrUnauthenticated,
			"login",
			fmt.Errorf("login rejected (HTTP %d)", status),
		)
	}
	return domain.Wrap(domain.ErrUnauthenticated, "login", errCaptchaRejected)
}

// Logout clears local authenticated state and closes any session-owned state.
func (s *LuoguSession) Logout() error {
	s.mu.Lock()
	s.user = nil
	s.session = nil
	s.csrfToken = ""
	s.jar.clear()
	s.mu.Unlock()
	return nil
}

// Snapshot returns a copy of the current session state.
func (s *LuoguSession) Snapshot() SessionSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()

	snapshot := SessionSnapshot{version: snapshotVersion}
	if s.user != nil {
		user := *s.user
		snapshot.user = &user
	}
	if s.session != nil {
		info := &SessionInfo{
			csrfToken: s.csrfToken,
			syncToken: s.session.syncToken,
		}
		info.cookies = encodeCookieRecords(s.jar.snapshot())
		snapshot.session = info
	}
	return snapshot
}

// Close clears secret state and releases owned resources exactly once.
func (s *LuoguSession) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.user = nil
	s.session = nil
	s.csrfToken = ""
	s.jar.clear()
	s.mu.Unlock()

	s.transport.CloseIdleConnections()
	return nil
}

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

// Authenticated reports whether a user and a session cookie are present.
func (s *LuoguSession) Authenticated() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed || s.user == nil || s.session == nil {
		return false
	}
	value, ok := s.jar.cookieValue(s.cookieURL("/"), "__client_id")
	return ok && value != ""
}

// User returns a copy of the current user information.
func (s *LuoguSession) User() (UserInfo, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.user == nil {
		return UserInfo{}, false
	}
	return *s.user, true
}

// BaseURL returns the configured origin.
func (s *LuoguSession) BaseURL() string {
	if s.origin == nil {
		return ""
	}
	return s.origin.String()
}

// EnsureCSRF returns the current CSRF token, fetching it from the site root
// when the cached value is absent.
//
// The root page may answer with a small anti-bot script instead of HTML. The
// script sets a C3VK cookie and reloads the page. The helper below follows that
// one-shot challenge deterministically. If the root page still has no token,
// the login page is an equivalent CSRF source for authenticated JSON requests.
func (s *LuoguSession) EnsureCSRF(ctx context.Context) (string, error) {
	s.mu.RLock()
	token := s.csrfToken
	s.mu.RUnlock()
	if token != "" {
		return token, nil
	}

	token, err := s.fetchCSRFPage(ctx, "/", "root page")
	if err != nil {
		return "", err
	}
	if token == "" {
		token, err = s.fetchCSRFPage(ctx, loginPath, "login page")
		if err != nil {
			return "", err
		}
	}
	if token == "" {
		return "", domain.Wrap(domain.ErrMalformedUpstream, "refresh CSRF token", errMissingCSRFToken)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return "", s.closedError()
	}
	if s.csrfToken == "" {
		s.csrfToken = token
	}
	return s.csrfToken, nil
}

// fetchCSRFPage obtains a CSRF token from one HTML page, following the
// root-page C3VK challenge at most once.
func (s *LuoguSession) fetchCSRFPage(
	ctx context.Context,
	path string,
	label string,
) (string, error) {
	headers := http.Header{}
	headers.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	for attempt := 0; attempt < 2; attempt++ {
		status, _, body, err := s.do(ctx, http.MethodGet, path, headers, nil)
		if err != nil {
			return "", err
		}
		switch status {
		case http.StatusOK:
		case http.StatusUnauthorized, http.StatusForbidden:
			return "", domain.Wrap(
				domain.ErrUnauthenticated,
				"refresh CSRF token",
				fmt.Errorf("%s rejected (HTTP %d)", label, status),
			)
		default:
			return "", domain.Wrap(
				domain.ErrMalformedUpstream,
				"refresh CSRF token",
				fmt.Errorf("%s returned HTTP %d", label, status),
			)
		}
		if token := parseCSRFToken(body); token != "" {
			return token, nil
		}
		value := parseChallengeCookie(body)
		if value == "" {
			return "", nil
		}
		s.jar.SetCookies(s.origin, []*http.Cookie{{
			Name:   "C3VK",
			Value:  value,
			Path:   "/",
			MaxAge: 300,
		}})
	}
	return "", nil
}

// ClearCSRF discards the cached token so the next EnsureCSRF refreshes it.
func (s *LuoguSession) ClearCSRF() {
	s.mu.Lock()
	s.csrfToken = ""
	s.mu.Unlock()
}

// do performs one bounded same-origin exchange.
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
	method = strings.TrimSpace(method)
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

	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequestWithContext(requestContext, method, requestURL.String(), reader)
	if err != nil {
		return 0, nil, nil, fmt.Errorf("session request: %w", err)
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

	response, err := s.client.Do(request)
	if err != nil {
		if response != nil && response.Body != nil {
			_ = response.Body.Close()
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return 0, nil, nil, err
		}
		if errors.Is(err, errCrossOriginRedirect) || errors.Is(err, errTooManyRedirects) {
			return 0, nil, nil, domain.Wrap(domain.ErrMalformedUpstream, "session request", err)
		}
		return 0, nil, nil, fmt.Errorf("session request %s %s: %w", method, path, err)
	}
	defer func() {
		_ = response.Body.Close()
	}()

	data, err := readBounded(response.Body, maxResponseBody)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return 0, nil, nil, err
		}
		if errors.Is(err, errBodyTooLarge) {
			return 0, nil, nil, domain.Wrap(domain.ErrMalformedUpstream, "session response", err)
		}
		return 0, nil, nil, fmt.Errorf("session response %s %s: %w", method, path, err)
	}
	return response.StatusCode, response.Header.Clone(), data, nil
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

// fetchLoginCSRF reads the login page CSRF metadata, refetching once when the
// first page does not contain it.
func (s *LuoguSession) fetchLoginCSRF(ctx context.Context) (string, error) {
	headers := http.Header{}
	headers.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	for attempt := 0; attempt < 2; attempt++ {
		status, _, body, err := s.do(ctx, http.MethodGet, loginPath, headers, nil)
		if err != nil {
			return "", err
		}
		if status != http.StatusOK {
			return "", domain.Wrap(
				domain.ErrUnauthenticated,
				"login",
				fmt.Errorf("login page returned HTTP %d", status),
			)
		}
		if token := parseCSRFToken(body); token != "" {
			return token, nil
		}
	}
	return "", domain.Wrap(domain.ErrMalformedUpstream, "login", errMissingCSRFToken)
}

// fetchChallenge downloads one CAPTCHA image through the shared jar.
func (s *LuoguSession) fetchChallenge(
	ctx context.Context,
	path string,
	referer string,
) ([]byte, string, error) {
	now := time.Now()
	timestamp := fmt.Sprintf("%d.%06d", now.UnixMilli(), now.Nanosecond()/1000)
	separator := "?"
	if strings.Contains(path, "?") {
		separator = "&"
	}
	challengePath := path + separator + "_t=" + url.QueryEscape(timestamp)

	headers := http.Header{}
	headers.Set("Accept", "image/avif,image/jxl,image/webp,image/png,image/svg+xml,image/*;q=0.8,*/*;q=0.5")
	headers.Set("Referer", referer)

	status, responseHeader, body, err := s.do(ctx, http.MethodGet, challengePath, headers, nil)
	if err != nil {
		return nil, "", err
	}
	if status != http.StatusOK {
		return nil, "", domain.Wrap(
			domain.ErrCaptchaRequired,
			"captcha challenge",
			fmt.Errorf("challenge returned HTTP %d", status),
		)
	}
	mediaType := strings.TrimSpace(responseHeader.Get("Content-Type"))
	if parsed, _, err := mime.ParseMediaType(mediaType); err == nil {
		mediaType = parsed
	}
	if mediaType == "" || !strings.HasPrefix(strings.ToLower(mediaType), "image/") {
		return nil, "", domain.Wrap(domain.ErrCaptchaRequired, "captcha challenge", errCaptchaNotImage)
	}
	if len(body) == 0 {
		return nil, "", domain.Wrap(domain.ErrCaptchaRequired, "captcha challenge", errEmptyCaptchaImage)
	}
	return body, mediaType, nil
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

// Password login payloads.

type passwordLoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Captcha  string `json:"captcha"`
}

type passwordLoginResponse struct {
	Username  string `json:"username"`
	Locked    bool   `json:"locked"`
	SyncToken string `json:"syncToken"`
}

type loginFailure struct {
	ErrorType    string `json:"errorType"`
	ErrorMessage string `json:"errorMessage"`
}

func decodePasswordLoginResponse(body []byte) (passwordLoginResponse, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return passwordLoginResponse{}, errors.New("login response is not a JSON object")
	}
	var response passwordLoginResponse
	if err := json.Unmarshal(trimmed, &response); err != nil {
		return passwordLoginResponse{}, err
	}
	return response, nil
}

// CSRF metadata extraction without an external HTML parser.

var (
	metaTagPattern  = regexp.MustCompile(`(?is)<meta\b[^>]*>`)
	metaAttrPattern = regexp.MustCompile(
		"(?is)([a-z_:][-a-z0-9_:.]*)\\s*=\\s*(?:\"([^\"]*)\"|'([^']*)'|([^\\s\"'=<>`]+))",
	)
	challengeCookiePattern = regexp.MustCompile(`C3VK=([^;"'\\\s]+)`)
)

// parseChallengeCookie extracts the C3VK value from the tiny anti-bot script
// that Luogu may return instead of the root HTML.
func parseChallengeCookie(body []byte) string {
	match := challengeCookiePattern.FindSubmatch(body)
	if match == nil {
		return ""
	}
	value := html.UnescapeString(string(match[1]))
	if len(value) == 0 || len(value) > 256 {
		return ""
	}
	for _, character := range value {
		if character < 0x21 || character == 0x7f {
			return ""
		}
	}
	return value
}

// parseCSRFToken returns the content of the first csrf-token meta element.
func parseCSRFToken(body []byte) string {
	for _, tag := range metaTagPattern.FindAll(body, -1) {
		attributes := make(map[string]string)
		for _, match := range metaAttrPattern.FindAllSubmatch(tag, -1) {
			name := strings.ToLower(string(match[1]))
			var value string
			switch {
			case match[2] != nil:
				value = string(match[2])
			case match[3] != nil:
				value = string(match[3])
			default:
				value = string(match[4])
			}
			if _, exists := attributes[name]; !exists {
				attributes[name] = html.UnescapeString(value)
			}
		}
		if strings.EqualFold(attributes["name"], "csrf-token") && attributes["content"] != "" {
			return attributes["content"]
		}
	}
	return ""
}

var _ port.AuthorizedRequester = (*LuoguSession)(nil)
