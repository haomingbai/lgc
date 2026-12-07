// Package session owns authenticated Luogu state and authorized transport
// access.
package session

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"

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
	// maxChallengeBodyBytes bounds a short C3VK anti-bot HTML interstitial.
	maxChallengeBodyBytes = 4096
	// challengeCookieMaxAge matches the observed C3VK Max-Age attribute.
	challengeCookieMaxAge = 300
	// maxRedirects bounds a single redirect chain.
	maxRedirects = 10
	// defaultLoginCaptchaRetries is the number of fresh-challenge retries
	// allowed after the initial login attempt when CaptchaRetries is unset.
	defaultLoginCaptchaRetries = 2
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
	// CaptchaRetries bounds fresh-challenge retries during Login after the
	// first attempt. A nil pointer defaults to two retries (three total
	// attempts); zero or negative values allow only the initial attempt.
	CaptchaRetries *int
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
	if options.CaptchaRetries != nil {
		retries := *options.CaptchaRetries
		if retries < 0 {
			retries = 0
		}
		options.CaptchaRetries = &retries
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

var _ port.AuthorizedRequester = (*LuoguSession)(nil)
