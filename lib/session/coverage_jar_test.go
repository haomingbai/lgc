package session

import (
	"net/http"
	"net/url"
	"testing"
	"time"
)

// covSessionCookieNames returns the ordered names from a cookie list.
func covSessionCookieNames(cookies []*http.Cookie) []string {
	names := make([]string, 0, len(cookies))
	for _, cookie := range cookies {
		names = append(names, cookie.Name)
	}
	return names
}

func covSessionEqualNames(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for index := range got {
		if got[index] != want[index] {
			return false
		}
	}
	return true
}

func TestCoverageJarSetCookiesRejectsBadInputs(t *testing.T) {
	jar := newCookieJar()

	jar.SetCookies(nil, []*http.Cookie{{Name: "nil-url", Value: "x"}})
	if len(jar.entries) != 0 {
		t.Fatalf("nil URL stored %d cookies", len(jar.entries))
	}

	jar.SetCookies(&url.URL{Scheme: "http"}, []*http.Cookie{{Name: "no-host", Value: "x"}})
	if len(jar.entries) != 0 {
		t.Fatalf("empty host stored %d cookies", len(jar.entries))
	}

	site := &url.URL{Scheme: "https", Host: "www.example.com", Path: "/"}
	jar.SetCookies(site, []*http.Cookie{
		nil,
		{Name: "bad name", Value: "x"},
		{Name: "good", Value: "one"},
	})
	if len(jar.entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(jar.entries))
	}
	if value, ok := jar.cookieValue(site, "good"); !ok || value != "one" {
		t.Fatalf("good cookie = %q ok=%v", value, ok)
	}

	jar.SetCookies(site, []*http.Cookie{{Name: "foreign", Value: "x", Domain: "other.example"}})
	if _, ok := jar.cookieValue(site, "foreign"); ok {
		t.Fatal("cross-domain cookie was stored")
	}

	jar.SetCookies(site, []*http.Cookie{{Name: "parent", Value: "p", Domain: ".example.com"}})
	if value, ok := jar.cookieValue(site, "parent"); !ok || value != "p" {
		t.Fatalf("parent cookie = %q ok=%v", value, ok)
	}
	sub := &url.URL{Scheme: "https", Host: "sub.example.com", Path: "/"}
	if value, ok := jar.cookieValue(sub, "parent"); !ok || value != "p" {
		t.Fatalf("parent cookie on subdomain = %q ok=%v", value, ok)
	}

	delivered := jar.Cookies(site)
	if len(delivered) == 0 {
		t.Fatal("no cookies delivered for the setting origin")
	}
	for _, cookie := range delivered {
		switch cookie.Name {
		case "good":
			if cookie.Domain != "" {
				t.Fatalf("host-only cookie domain = %q, want empty", cookie.Domain)
			}
		case "parent":
			if cookie.Domain != "example.com" {
				t.Fatalf("domain cookie domain = %q, want example.com", cookie.Domain)
			}
		}
	}
}

func TestCoverageJarExpiryAndMaxAge(t *testing.T) {
	jar := newCookieJar()
	site := &url.URL{Scheme: "https", Host: "www.example.com", Path: "/"}
	key := func(name string) cookieKey { return cookieKey{"www.example.com", "/", name} }

	jar.SetCookies(site, []*http.Cookie{{Name: "maxage", Value: "v", Path: "/", MaxAge: 3600}})
	entry, exists := jar.entries[key("maxage")]
	if !exists {
		t.Fatal("MaxAge cookie was not stored")
	}
	if entry.record.Expiry.IsZero() || !entry.record.Expiry.After(time.Now()) {
		t.Fatalf("MaxAge expiry = %v", entry.record.Expiry)
	}
	created := entry.created

	jar.SetCookies(site, []*http.Cookie{{Name: "maxage", Value: "updated", Path: "/", MaxAge: 120}})
	entry = jar.entries[key("maxage")]
	if entry.record.Value != "updated" || entry.created != created {
		t.Fatalf("update changed entry: %+v", entry)
	}

	jar.SetCookies(site, []*http.Cookie{{Name: "maxage", Value: "gone", Path: "/", MaxAge: -1}})
	if _, exists := jar.entries[key("maxage")]; exists {
		t.Fatal("MaxAge < 0 did not delete the cookie")
	}

	past := time.Now().Add(-time.Hour)
	jar.SetCookies(site, []*http.Cookie{{Name: "expired", Value: "v", Path: "/", Expires: past}})
	if _, exists := jar.entries[key("expired")]; exists {
		t.Fatal("expired cookie was stored")
	}

	future := time.Now().Add(time.Hour)
	jar.SetCookies(site, []*http.Cookie{{Name: "future", Value: "v", Path: "/", Expires: future}})
	entry, exists = jar.entries[key("future")]
	if !exists || !entry.record.Expiry.Equal(future) {
		t.Fatalf("future cookie = %+v exists=%v", entry, exists)
	}

	jar.SetCookies(site, []*http.Cookie{{Name: "session", Value: "v", Path: "/"}})
	if entry := jar.entries[key("session")]; !entry.record.Expiry.IsZero() {
		t.Fatalf("session cookie expiry = %v, want zero", entry.record.Expiry)
	}
}

func TestCoverageJarCookiesMatchingAndOrdering(t *testing.T) {
	jar := newCookieJar()
	site := &url.URL{Scheme: "https", Host: "www.example.com", Path: "/"}
	jar.SetCookies(site, []*http.Cookie{{Name: "short", Value: "1", Path: "/"}})
	jar.SetCookies(site, []*http.Cookie{
		{Name: "long", Value: "2", Path: "/deep/path"},
		{Name: "sibling", Value: "3", Path: "/deep/path"},
	})
	jar.SetCookies(site, []*http.Cookie{{Name: "secure", Value: "s", Path: "/", Secure: true}})
	jar.SetCookies(site, []*http.Cookie{{Name: "domain", Value: "d", Path: "/", Domain: "example.com"}})

	query := &url.URL{Scheme: "https", Host: "www.example.com", Path: "/deep/path/x"}
	want := []string{"long", "sibling", "short", "secure", "domain"}
	if got := covSessionCookieNames(jar.Cookies(query)); !covSessionEqualNames(got, want) {
		t.Fatalf("https order = %v, want %v", got, want)
	}

	httpQuery := &url.URL{Scheme: "http", Host: "www.example.com", Path: "/deep/path/x"}
	wantHTTP := []string{"long", "sibling", "short", "domain"}
	if got := covSessionCookieNames(jar.Cookies(httpQuery)); !covSessionEqualNames(got, wantHTTP) {
		t.Fatalf("http order = %v, want %v", got, wantHTTP)
	}

	subQuery := &url.URL{Scheme: "https", Host: "sub.example.com", Path: "/deep/path/x"}
	if got := covSessionCookieNames(jar.Cookies(subQuery)); !covSessionEqualNames(got, []string{"domain"}) {
		t.Fatalf("subdomain cookies = %v, want [domain]", got)
	}

	otherQuery := &url.URL{Scheme: "https", Host: "other.test", Path: "/deep/path/x"}
	if got := jar.Cookies(otherQuery); len(got) != 0 {
		t.Fatalf("unrelated host received %v", covSessionCookieNames(got))
	}

	otherPath := &url.URL{Scheme: "https", Host: "www.example.com", Path: "/elsewhere"}
	wantOtherPath := []string{"short", "secure", "domain"}
	if got := covSessionCookieNames(jar.Cookies(otherPath)); !covSessionEqualNames(got, wantOtherPath) {
		t.Fatalf("other path cookies = %v, want %v", got, wantOtherPath)
	}

	emptyPath := &url.URL{Scheme: "https", Host: "www.example.com"}
	if got := covSessionCookieNames(jar.Cookies(emptyPath)); !covSessionEqualNames(got, wantOtherPath) {
		t.Fatalf("empty path cookies = %v, want %v", got, wantOtherPath)
	}

	if cookies := jar.Cookies(nil); cookies != nil {
		t.Fatalf("Cookies(nil) = %v, want nil", cookies)
	}
	if _, ok := jar.cookieValue(query, "missing"); ok {
		t.Fatal("cookieValue found an absent cookie")
	}

	jar.entries[cookieKey{"www.example.com", "/", "stale"}] = jarEntry{
		record: cookieRecord{
			Name:   "stale",
			Domain: "www.example.com",
			Path:   "/",
			Expiry: time.Now().Add(-time.Minute),
		},
		hostOnly: true,
	}
	_ = jar.Cookies(site)
	if _, exists := jar.entries[cookieKey{"www.example.com", "/", "stale"}]; exists {
		t.Fatal("Cookies did not purge the expired entry")
	}
}

func TestCoverageJarDefaultPath(t *testing.T) {
	jar := newCookieJar()
	page := &url.URL{Scheme: "https", Host: "www.example.com", Path: "/dir/page"}
	jar.SetCookies(page, []*http.Cookie{{Name: "defaulted", Value: "v"}})
	entry, exists := jar.entries[cookieKey{"www.example.com", "/dir", "defaulted"}]
	if !exists || entry.record.Path != "/dir" {
		t.Fatalf("default path entry = %+v exists=%v", entry, exists)
	}

	jar.SetCookies(page, []*http.Cookie{{Name: "relative", Value: "v", Path: "relative"}})
	if _, exists := jar.entries[cookieKey{"www.example.com", "/dir", "relative"}]; !exists {
		t.Fatal("relative cookie path was not rewritten to the default path")
	}
}

func TestCoverageJarSnapshotRestoreAndClear(t *testing.T) {
	jar := newCookieJar()
	site := &url.URL{Scheme: "https", Host: "www.example.com", Path: "/"}
	jar.SetCookies(site, []*http.Cookie{
		{Name: "zeta", Value: "1", Path: "/a"},
		{Name: "alpha", Value: "2", Path: "/a"},
		{Name: "beta", Value: "3", Path: "/b"},
	})
	jar.SetCookies(site, []*http.Cookie{{Name: "parent", Value: "p", Path: "/", Domain: "example.com"}})
	jar.entries[cookieKey{"www.example.com", "/", "expired"}] = jarEntry{
		record: cookieRecord{
			Name:   "expired",
			Domain: "www.example.com",
			Path:   "/",
			Expiry: time.Now().Add(-time.Minute),
		},
		hostOnly: true,
	}

	records := jar.snapshot()
	if len(records) != 4 {
		t.Fatalf("snapshot records = %d, want 4", len(records))
	}
	if _, exists := jar.entries[cookieKey{"www.example.com", "/", "expired"}]; exists {
		t.Fatal("snapshot kept an expired entry")
	}
	wantOrder := []struct{ domain, path, name string }{
		{"example.com", "/", "parent"},
		{"www.example.com", "/a", "alpha"},
		{"www.example.com", "/a", "zeta"},
		{"www.example.com", "/b", "beta"},
	}
	for index, want := range wantOrder {
		got := records[index]
		if got.Domain != want.domain || got.Path != want.path || got.Name != want.name {
			t.Fatalf("record %d = %+v, want %+v", index, got, want)
		}
	}

	restored := newCookieJar()
	extra := []cookieRecord{
		{Name: "", Domain: "example.com", Path: "/"},
		{Name: "nodomain", Value: "v"},
		{Name: "dotdomain", Value: "v", Domain: ".", Path: "/"},
		{Name: "expired", Value: "v", Domain: "example.com", Path: "/", Expiry: time.Now().Add(-time.Minute)},
		{Name: "defaultpath", Value: "v", Domain: "example.com", Path: ""},
		{Name: "relativepath", Value: "v", Domain: "example.com", Path: "relative"},
		{Name: "dotprefix", Value: "v", Domain: ".example.com", Path: "/"},
	}
	restored.restore(append(append([]cookieRecord{}, records...), extra...))
	if len(restored.entries) != 7 {
		t.Fatalf("restored entries = %d, want 7", len(restored.entries))
	}
	if restored.sequence != 7 {
		t.Fatalf("restored sequence = %d, want 7", restored.sequence)
	}
	for _, name := range []string{"defaultpath", "relativepath", "dotprefix"} {
		if entry, exists := restored.entries[cookieKey{"example.com", "/", name}]; !exists || entry.record.Path != "/" {
			t.Fatalf("restored %s entry = %+v exists=%v", name, entry, exists)
		}
	}
	if _, exists := restored.entries[cookieKey{"example.com", "/", "dotdomain"}]; exists {
		t.Fatal("restore kept a record with an empty canonical domain")
	}
	if _, exists := restored.entries[cookieKey{"example.com", "/", "nodomain"}]; exists {
		t.Fatal("restore kept a record without a domain")
	}
	query := &url.URL{Scheme: "https", Host: "www.example.com", Path: "/a"}
	if value, ok := restored.cookieValue(query, "alpha"); !ok || value != "2" {
		t.Fatalf("restored alpha = %q ok=%v", value, ok)
	}

	restored.clear()
	if len(restored.entries) != 0 || restored.sequence != 0 {
		t.Fatalf("clear left entries=%d sequence=%d", len(restored.entries), restored.sequence)
	}
	if records := restored.snapshot(); len(records) != 0 {
		t.Fatalf("snapshot after clear = %v", records)
	}
}

func TestCoverageJarMatchingHelpers(t *testing.T) {
	domainCases := []struct {
		host   string
		domain string
		want   bool
	}{
		{"", "example.com", false},
		{"example.com", "", false},
		{"example.com", "example.com", true},
		{"www.example.com", "example.com", true},
		{"notexample.com", "example.com", false},
		{"www.example.com", "ample.com", false},
	}
	for _, testCase := range domainCases {
		if got := domainMatch(testCase.host, testCase.domain); got != testCase.want {
			t.Fatalf("domainMatch(%q, %q) = %v, want %v", testCase.host, testCase.domain, got, testCase.want)
		}
	}

	pathCases := []struct {
		request string
		cookie  string
		want    bool
	}{
		{"/a/b", "/a/b", true},
		{"/a/b/c", "/a/b", true},
		{"/ab", "/a", false},
		{"/a/b", "/a/", true},
		{"/a/b", "/a", true},
		{"/a", "/", true},
		{"/", "/", true},
	}
	for _, testCase := range pathCases {
		if got := pathMatch(testCase.request, testCase.cookie); got != testCase.want {
			t.Fatalf("pathMatch(%q, %q) = %v, want %v", testCase.request, testCase.cookie, got, testCase.want)
		}
	}

	defaultPathCases := []struct {
		request string
		want    string
	}{
		{"", "/"},
		{"relative", "/"},
		{"/", "/"},
		{"/foo", "/"},
		{"/a/b", "/a"},
		{"/a/b/c", "/a/b"},
	}
	for _, testCase := range defaultPathCases {
		if got := defaultCookiePath(testCase.request); got != testCase.want {
			t.Fatalf("defaultCookiePath(%q) = %q, want %q", testCase.request, got, testCase.want)
		}
	}

	nameCases := []struct {
		name string
		want bool
	}{
		{"", false},
		{"valid-Name_1.~", true},
		{"bad name", false},
		{"semi;colon", false},
		{"control\x01name", false},
		{"high\x7fname", false},
		{"caf\xc3\xa9", false},
	}
	for _, testCase := range nameCases {
		if got := validCookieName(testCase.name); got != testCase.want {
			t.Fatalf("validCookieName(%q) = %v, want %v", testCase.name, got, testCase.want)
		}
	}

	hostCases := []struct {
		host string
		want string
	}{
		{" Example.COM. ", "example.com"},
		{".", ""},
		{"", ""},
		{"www.example.com", "www.example.com"},
	}
	for _, testCase := range hostCases {
		if got := canonicalHost(testCase.host); got != testCase.want {
			t.Fatalf("canonicalHost(%q) = %q, want %q", testCase.host, got, testCase.want)
		}
	}
}
