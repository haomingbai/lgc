package session

import (
	"net/http"
	"net/url"
	"testing"
	"time"
)

func covSessParseURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}
	return parsed
}

func TestCoverageCookieMatchers(t *testing.T) {
	domainTests := []struct {
		host, domain string
		want         bool
	}{
		{host: "example.com", domain: "example.com", want: true},
		{host: "sub.example.com", domain: "example.com", want: true},
		{host: "badexample.com", domain: "example.com", want: false},
		{host: "", domain: "example.com", want: false},
		{host: "example.com", domain: "", want: false},
	}
	for _, test := range domainTests {
		if got := domainMatch(test.host, test.domain); got != test.want {
			t.Fatalf("domainMatch(%q, %q) = %v", test.host, test.domain, got)
		}
	}

	pathTests := []struct {
		request, cookie string
		want            bool
	}{
		{request: "/a/b", cookie: "/a", want: true},
		{request: "/a", cookie: "/a", want: true},
		{request: "/ab", cookie: "/a", want: false},
		{request: "/a/b", cookie: "/a/", want: true},
		{request: "/a", cookie: "/a/", want: false},
		{request: "/", cookie: "/", want: true},
	}
	for _, test := range pathTests {
		if got := pathMatch(test.request, test.cookie); got != test.want {
			t.Fatalf("pathMatch(%q, %q) = %v", test.request, test.cookie, got)
		}
	}

	pathDefaults := map[string]string{
		"":       "/",
		"abc":    "/",
		"/":      "/",
		"/a":     "/",
		"/a/b":   "/a",
		"/a/b/c": "/a/b",
	}
	for request, want := range pathDefaults {
		if got := defaultCookiePath(request); got != want {
			t.Fatalf("defaultCookiePath(%q) = %q, want %q", request, got, want)
		}
	}

	for name, want := range map[string]bool{
		"":       false,
		"abc":    true,
		"a b":    false,
		"a;b":    false,
		"a\tb":   false,
		"\x7f":   false,
		"é":      false,
		"a.b-c_": true,
	} {
		if got := validCookieName(name); got != want {
			t.Fatalf("validCookieName(%q) = %v", name, got)
		}
	}

	if got := canonicalHost(" Example.COM. "); got != "example.com" {
		t.Fatalf("canonicalHost = %q", got)
	}
}

func TestCoverageJarSetCookiesValidation(t *testing.T) {
	jar := newCookieJar()
	jar.SetCookies(nil, []*http.Cookie{{Name: "a", Value: "1"}})
	jar.SetCookies(&url.URL{Path: "/"}, []*http.Cookie{{Name: "a", Value: "1"}})
	base := covSessParseURL(t, "https://example.com/")
	jar.SetCookies(base, []*http.Cookie{
		nil,
		{Name: "bad name", Value: "x"},
		{Name: "foreign", Value: "x", Domain: "other.example.com"},
		{Name: "good", Value: "1"},
	})
	cookies := jar.Cookies(base)
	if len(cookies) != 1 || cookies[0].Name != "good" {
		t.Fatalf("cookies = %+v", cookies)
	}
	if value, ok := jar.cookieValue(base, "good"); !ok || value != "1" {
		t.Fatalf("cookieValue = %q, %v", value, ok)
	}
	if _, ok := jar.cookieValue(base, "missing"); ok {
		t.Fatal("missing cookie reported as present")
	}
}

func TestCoverageJarCookieDeliveryAndOrdering(t *testing.T) {
	jar := newCookieJar()
	base := covSessParseURL(t, "https://example.com/a/b")
	jar.SetCookies(base, []*http.Cookie{
		{Name: "host", Value: "h"},
		{Name: "domain", Value: "d", Domain: "example.com"},
		{Name: "secure", Value: "s", Secure: true},
		{Name: "path", Value: "p", Path: "/a"},
		{Name: "first", Value: "1", Path: "/a"},
		{Name: "second", Value: "2", Path: "/a"},
	})

	plain := jar.Cookies(covSessParseURL(t, "http://example.com/a/other"))
	names := make([]string, len(plain))
	for index, cookie := range plain {
		names[index] = cookie.Name
	}
	if len(names) != 5 {
		t.Fatalf("plain cookies = %v", names)
	}
	// Longest path first, then creation order. All paths are /a, so the
	// insertion order is preserved and the secure cookie is omitted.
	wantOrder := []string{"host", "domain", "path", "first", "second"}
	for index, want := range wantOrder {
		if names[index] != want {
			t.Fatalf("cookie order = %v, want %v", names, wantOrder)
		}
	}

	secure := jar.Cookies(covSessParseURL(t, "https://example.com/a/x"))
	found := false
	for _, cookie := range secure {
		if cookie.Name == "secure" {
			found = true
		}
	}
	if !found {
		t.Fatalf("secure cookie was not delivered over HTTPS: %+v", secure)
	}
	subdomain := jar.Cookies(covSessParseURL(t, "https://sub.example.com/a/x"))
	for _, cookie := range subdomain {
		if cookie.Name == "host" || cookie.Name == "secure" {
			t.Fatalf("host-only cookie was delivered to a subdomain: %+v", cookie)
		}
	}

	other := jar.Cookies(covSessParseURL(t, "https://example.com/b"))
	if len(other) != 0 {
		t.Fatalf("cookies from another path = %+v", other)
	}
}

func TestCoverageJarExpiryAndDeletion(t *testing.T) {
	jar := newCookieJar()
	base := covSessParseURL(t, "https://example.com/")
	jar.SetCookies(base, []*http.Cookie{
		{Name: "keep", Value: "1", MaxAge: 60},
		{Name: "delete", Value: "1"},
		{Name: "past", Value: "1", Expires: time.Now().Add(-time.Hour)},
		{Name: "expired", Value: "1", MaxAge: 1},
	})
	if len(jar.Cookies(base)) != 3 {
		t.Fatalf("cookies after set = %+v", jar.Cookies(base))
	}
	jar.SetCookies(base, []*http.Cookie{{Name: "delete", Value: "", MaxAge: -1}})
	if cookie, err := findCookie(jar.Cookies(base), "delete"); err == nil {
		t.Fatalf("deleted cookie still present: %+v", cookie)
	}
	jar.SetCookies(base, []*http.Cookie{
		{Name: "expired", Value: "", Expires: time.Now().Add(-time.Second)},
	})
	if _, err := findCookie(jar.Cookies(base), "expired"); err == nil {
		t.Fatal("past-expiry cookie still present")
	}
	// The past-expiry cookie is never stored, and the expired one was removed.
	if len(jar.Cookies(base)) != 1 {
		t.Fatalf("remaining cookies = %+v", jar.Cookies(base))
	}
}

func findCookie(cookies []*http.Cookie, name string) (*http.Cookie, error) {
	for _, cookie := range cookies {
		if cookie.Name == name {
			return cookie, nil
		}
	}
	return nil, http.ErrNoCookie
}

func TestCoverageJarSnapshotRestore(t *testing.T) {
	jar := newCookieJar()
	base := covSessParseURL(t, "https://example.com/deep/path")
	jar.SetCookies(base, []*http.Cookie{
		{Name: "b", Value: "2", Path: "/b"},
		{Name: "a", Value: "1", Path: "/a"},
	})
	records := jar.snapshot()
	if len(records) != 2 || records[0].Name != "a" || records[1].Name != "b" {
		t.Fatalf("snapshot order = %+v", records)
	}

	restored := newCookieJar()
	restored.restore([]cookieRecord{
		{Name: "bad name", Domain: "example.com", Path: "/"},
		{Name: "empty-domain", Domain: "", Path: "/"},
		{Name: "expired", Domain: "example.com", Path: "/", Expiry: time.Now().Add(-time.Hour)},
		{Name: "default-path", Domain: ".Example.COM.", Path: "relative"},
		{Name: "ok", Domain: "example.com", Path: "/"},
	})
	cookies := restored.Cookies(covSessParseURL(t, "https://example.com/"))
	if len(cookies) != 2 {
		t.Fatalf("restored cookies = %+v", cookies)
	}
	for _, cookie := range cookies {
		if cookie.Name == "default-path" && cookie.Path != "/" {
			t.Fatalf("default path = %q", cookie.Path)
		}
		if cookie.Name == "ok" && cookie.Value != "" {
			t.Fatalf("unexpected value = %q", cookie.Value)
		}
	}
	restored.clear()
	if len(restored.Cookies(base)) != 0 {
		t.Fatal("clear left cookies behind")
	}
}
