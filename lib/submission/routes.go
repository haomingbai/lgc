package submission

import (
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/haomingbai/lgc/lib/domain"
)

// expandSubmitRoute substitutes the escaped problem identifier into the
// validated submission route template.
func expandSubmitRoute(template, problemID string) (string, error) {
	path := strings.TrimSpace(template)
	if path == "" {
		return "", domain.Wrap(
			domain.ErrMalformedUpstream, "resolve submission route", errEmptyRoute,
		)
	}
	trimmedID := strings.TrimSpace(problemID)
	if trimmedID == "." || trimmedID == ".." {
		return "", domain.Wrap(
			domain.ErrUsage,
			"resolve submission route",
			domain.ValidateProblemID(trimmedID),
		)
	}
	path = strings.ReplaceAll(path, "{pid}", url.PathEscape(problemID))
	if !validRequestPath(path) {
		return "", domain.Wrap(
			domain.ErrMalformedUpstream, "resolve submission route", errInvalidRoute,
		)
	}
	return path, nil
}

// expandChallengeRoute validates the challenge route and adds a cache-busting
// timestamp query value.
func expandChallengeRoute(template string) (string, error) {
	path := strings.TrimSpace(template)
	if path == "" {
		return "", domain.Wrap(
			domain.ErrMalformedUpstream,
			"resolve submission CAPTCHA route",
			errEmptyRoute,
		)
	}
	if !validRequestPath(path) {
		return "", domain.Wrap(
			domain.ErrMalformedUpstream,
			"resolve submission CAPTCHA route",
			errInvalidRoute,
		)
	}
	separator := "?"
	if strings.Contains(path, "?") {
		separator = "&"
	}
	return path + separator + "_t=" + strconv.FormatInt(time.Now().UnixMilli(), 10), nil
}

// validRequestPath accepts only a rooted same-origin path. It rejects an
// absolute URL, a scheme-relative path, and control or backslash characters
// that a browser or proxy could reinterpret.
func validRequestPath(path string) bool {
	if path == "" || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return false
	}
	if strings.ContainsAny(path, "\\\r\n") {
		return false
	}
	parsed, err := url.Parse(path)
	if err != nil {
		return false
	}
	return parsed.Scheme == "" && parsed.Host == "" && parsed.User == nil
}

func submissionRequestHeaders(baseURL, csrf string) http.Header {
	header := make(http.Header)
	header.Set("Content-Type", "application/json")
	header.Set("Accept", "application/json, text/plain, */*")
	header.Set("X-Requested-With", "XMLHttpRequest")
	if origin := siteOrigin(baseURL); origin != "" {
		header.Set("Origin", origin)
		header.Set("Referer", origin+"/")
	}
	if csrf != "" {
		header.Set("X-CSRF-Token", csrf)
	}
	return header
}

func siteOrigin(baseURL string) string {
	return strings.TrimRight(strings.TrimSpace(baseURL), "/")
}

func siteReferer(baseURL string) string {
	origin := siteOrigin(baseURL)
	if origin == "" {
		return ""
	}
	return origin + "/"
}

func responseMediaType(header http.Header, body []byte) string {
	value := strings.TrimSpace(header.Get("Content-Type"))
	if value == "" {
		if len(body) > 0 {
			return strings.ToLower(http.DetectContentType(body))
		}
		return ""
	}
	mediaType, _, err := mime.ParseMediaType(value)
	if err != nil {
		return strings.ToLower(value)
	}
	return strings.ToLower(mediaType)
}
