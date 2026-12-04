package session

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"regexp"
	"strings"

	"github.com/haomingbai/lgc/lib/domain"
)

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
