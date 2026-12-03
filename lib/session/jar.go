package session

import (
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// cookieRecord is the serializable form of one stored cookie. It is the only
// cookie representation that crosses the snapshot boundary.
type cookieRecord struct {
	Name     string    `json:"name"`
	Value    string    `json:"value"`
	Domain   string    `json:"domain"`
	Path     string    `json:"path"`
	Expiry   time.Time `json:"expiry"`
	Secure   bool      `json:"secure"`
	HTTPOnly bool      `json:"httpOnly"`
}

type cookieKey struct {
	domain string
	path   string
	name   string
}

type jarEntry struct {
	record   cookieRecord
	hostOnly bool
	created  int64
}

// cookieJar is a minimal RFC 6265 cookie store that can snapshot and restore
// its full contents. The standard net/http/cookiejar cannot enumerate cookies,
// which a session snapshot requires.
type cookieJar struct {
	mu       sync.Mutex
	entries  map[cookieKey]jarEntry
	sequence int64
}

func newCookieJar() *cookieJar {
	return &cookieJar{entries: make(map[cookieKey]jarEntry)}
}

// SetCookies implements http.CookieJar.
func (j *cookieJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	if u == nil {
		return
	}
	host := canonicalHost(u.Hostname())
	if host == "" {
		return
	}
	now := time.Now().Round(0)
	j.mu.Lock()
	defer j.mu.Unlock()
	for _, cookie := range cookies {
		if cookie == nil || !validCookieName(cookie.Name) {
			continue
		}
		record, hostOnly, ok := normalizeCookie(u, host, cookie, now)
		if !ok {
			continue
		}
		key := cookieKey{record.Domain, record.Path, record.Name}
		if cookie.MaxAge < 0 {
			delete(j.entries, key)
			continue
		}
		if !record.Expiry.IsZero() && !record.Expiry.After(now) {
			delete(j.entries, key)
			continue
		}
		entry, exists := j.entries[key]
		if !exists {
			j.sequence++
			entry.created = j.sequence
		}
		entry.record = record
		entry.hostOnly = hostOnly
		j.entries[key] = entry
	}
}

// Cookies implements http.CookieJar. Cookies are ordered longest path first,
// then by creation time, matching RFC 6265 ordering.
func (j *cookieJar) Cookies(u *url.URL) []*http.Cookie {
	if u == nil {
		return nil
	}
	host := canonicalHost(u.Hostname())
	path := u.Path
	if path == "" {
		path = "/"
	}
	secure := strings.EqualFold(u.Scheme, "https")
	now := time.Now()

	j.mu.Lock()
	defer j.mu.Unlock()
	matched := make([]jarEntry, 0, len(j.entries))
	for key, entry := range j.entries {
		if !entry.record.Expiry.IsZero() && !entry.record.Expiry.After(now) {
			delete(j.entries, key)
			continue
		}
		if entry.record.Secure && !secure {
			continue
		}
		if entry.hostOnly {
			if host != entry.record.Domain {
				continue
			}
		} else if !domainMatch(host, entry.record.Domain) {
			continue
		}
		if !pathMatch(path, entry.record.Path) {
			continue
		}
		matched = append(matched, entry)
	}
	sort.Slice(matched, func(first, second int) bool {
		left := matched[first]
		right := matched[second]
		if len(left.record.Path) != len(right.record.Path) {
			return len(left.record.Path) > len(right.record.Path)
		}
		return left.created < right.created
	})
	cookies := make([]*http.Cookie, 0, len(matched))
	for _, entry := range matched {
		cookie := &http.Cookie{
			Name:     entry.record.Name,
			Value:    entry.record.Value,
			Path:     entry.record.Path,
			Expires:  entry.record.Expiry,
			Secure:   entry.record.Secure,
			HttpOnly: entry.record.HTTPOnly,
		}
		if !entry.hostOnly {
			cookie.Domain = entry.record.Domain
		}
		cookies = append(cookies, cookie)
	}
	return cookies
}

// cookieValue returns the first applicable value for a cookie name.
func (j *cookieJar) cookieValue(u *url.URL, name string) (string, bool) {
	for _, cookie := range j.Cookies(u) {
		if cookie.Name == name {
			return cookie.Value, true
		}
	}
	return "", false
}

// snapshot returns a deterministic, deep copy of the unexpired cookie state.
func (j *cookieJar) snapshot() []cookieRecord {
	now := time.Now()
	j.mu.Lock()
	defer j.mu.Unlock()
	records := make([]cookieRecord, 0, len(j.entries))
	for key, entry := range j.entries {
		if !entry.record.Expiry.IsZero() && !entry.record.Expiry.After(now) {
			delete(j.entries, key)
			continue
		}
		records = append(records, entry.record)
	}
	sort.Slice(records, func(first, second int) bool {
		left := records[first]
		right := records[second]
		if left.Domain != right.Domain {
			return left.Domain < right.Domain
		}
		if left.Path != right.Path {
			return left.Path < right.Path
		}
		return left.Name < right.Name
	})
	return records
}

// restore replaces the jar contents with a previously captured snapshot.
// Restored cookies are treated as domain cookies; because every session
// request is constrained to one origin, this preserves delivery behavior.
func (j *cookieJar) restore(records []cookieRecord) {
	now := time.Now()
	j.mu.Lock()
	defer j.mu.Unlock()
	j.entries = make(map[cookieKey]jarEntry, len(records))
	j.sequence = 0
	for _, record := range records {
		if !validCookieName(record.Name) || record.Domain == "" {
			continue
		}
		if record.Path == "" || !strings.HasPrefix(record.Path, "/") {
			record.Path = "/"
		}
		record.Domain = canonicalHost(strings.TrimPrefix(record.Domain, "."))
		if record.Domain == "" {
			continue
		}
		if !record.Expiry.IsZero() && !record.Expiry.After(now) {
			continue
		}
		j.sequence++
		key := cookieKey{record.Domain, record.Path, record.Name}
		j.entries[key] = jarEntry{
			record:  record,
			created: j.sequence,
		}
	}
}

func (j *cookieJar) clear() {
	j.mu.Lock()
	j.entries = make(map[cookieKey]jarEntry)
	j.sequence = 0
	j.mu.Unlock()
}

// normalizeCookie converts an http.Cookie into a stored record.
func normalizeCookie(
	u *url.URL,
	host string,
	cookie *http.Cookie,
	now time.Time,
) (cookieRecord, bool, bool) {
	record := cookieRecord{
		Name:     cookie.Name,
		Value:    cookie.Value,
		Secure:   cookie.Secure,
		HTTPOnly: cookie.HttpOnly,
	}

	hostOnly := false
	domain := strings.ToLower(strings.TrimSpace(cookie.Domain))
	domain = strings.TrimPrefix(domain, ".")
	domain = strings.TrimSuffix(domain, ".")
	if domain == "" {
		domain = host
		hostOnly = true
	} else if !domainMatch(host, domain) {
		return cookieRecord{}, false, false
	}
	record.Domain = domain

	path := cookie.Path
	if path == "" || !strings.HasPrefix(path, "/") {
		path = defaultCookiePath(u.Path)
	}
	record.Path = path

	switch {
	case cookie.MaxAge < 0:
		// Deletion is handled by the caller.
	case cookie.MaxAge > 0:
		record.Expiry = now.Add(time.Duration(cookie.MaxAge) * time.Second)
	case !cookie.Expires.IsZero():
		record.Expiry = cookie.Expires
	}
	return record, hostOnly, true
}

func canonicalHost(host string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
}

// domainMatch implements RFC 6265 section 5.1.3 domain matching.
func domainMatch(host, domain string) bool {
	if host == "" || domain == "" {
		return false
	}
	if host == domain {
		return true
	}
	return strings.HasSuffix(host, "."+domain)
}

// pathMatch implements RFC 6265 section 5.1.4 path matching.
func pathMatch(requestPath, cookiePath string) bool {
	if requestPath == cookiePath {
		return true
	}
	if !strings.HasPrefix(requestPath, cookiePath) {
		return false
	}
	if strings.HasSuffix(cookiePath, "/") {
		return true
	}
	return len(requestPath) > len(cookiePath) && requestPath[len(cookiePath)] == '/'
}

// defaultCookiePath implements RFC 6265 section 5.1.4 default-path.
func defaultCookiePath(requestPath string) string {
	if requestPath == "" || !strings.HasPrefix(requestPath, "/") {
		return "/"
	}
	last := strings.LastIndex(requestPath, "/")
	if last <= 0 {
		return "/"
	}
	return requestPath[:last]
}

// validCookieName reports whether a name is an RFC 6265 token.
func validCookieName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		character := name[i]
		if character <= 0x20 || character >= 0x7f {
			return false
		}
		switch character {
		case '(', ')', '<', '>', '@', ',', ';', ':', '\\', '"', '/', '[', ']', '?', '=', '{', '}':
			return false
		}
	}
	return true
}
