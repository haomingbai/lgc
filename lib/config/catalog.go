// Package config owns runtime configuration snapshots and lookups.
package config

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

// SnapshotSource identifies where a runtime snapshot came from.
type SnapshotSource string

const (
	SnapshotEmbedded SnapshotSource = "embedded"
	SnapshotRuntime  SnapshotSource = "runtime"
)

// runtimeConfigPath is the verified runtime configuration endpoint.
const runtimeConfigPath = "/_lfe/config/auth"

// RuntimeSnapshot is one coherent runtime route, language, and status view.
type RuntimeSnapshot struct {
	ObservedAt time.Time
	Source     SnapshotSource
	Routes     map[string]string
	Languages  map[domain.LanguageID]domain.Language
	Statuses   map[int]domain.RecordStatus
}

// Loader refreshes a validated runtime snapshot through an authorized requester.
type Loader interface {
	Refresh(
		ctx context.Context,
		requester port.AuthorizedRequester,
	) (RuntimeSnapshot, error)
}

// HTTPLoader reads GET /_lfe/config/auth through an authorized requester.
type HTTPLoader struct{}

// NewHTTPLoader creates the bundled runtime-configuration loader.
func NewHTTPLoader() *HTTPLoader {
	return &HTTPLoader{}
}

// Refresh fetches and validates one runtime snapshot.
func (*HTTPLoader) Refresh(
	ctx context.Context,
	requester port.AuthorizedRequester,
) (RuntimeSnapshot, error) {
	if isNilRequester(requester) {
		return RuntimeSnapshot{}, domain.Wrap(
			domain.ErrUsage,
			"refresh runtime config",
			fmt.Errorf("requester is nil"),
		)
	}
	headers := http.Header{}
	headers.Set("Accept", "application/json, text/plain, */*")
	headers.Set("X-Requested-With", "XMLHttpRequest")
	response, err := requester.Do(ctx, port.AuthorizedRequest{
		Method: http.MethodGet,
		Path:   runtimeConfigPath,
		Header: headers,
	})
	if err != nil {
		return RuntimeSnapshot{}, err
	}
	observedAt := time.Now()

	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return RuntimeSnapshot{}, domain.Wrap(
			domain.ErrUnauthenticated,
			"refresh runtime config",
			fmt.Errorf("configuration endpoint returned HTTP %d", response.StatusCode),
		)
	default:
		return RuntimeSnapshot{}, domain.Wrap(
			domain.ErrMalformedUpstream,
			"refresh runtime config",
			fmt.Errorf("configuration endpoint returned HTTP %d", response.StatusCode),
		)
	}

	snapshot, err := ParseRuntimeConfig(response.Body, observedAt)
	if err != nil {
		return RuntimeSnapshot{}, err
	}
	return snapshot, nil
}

func isNilRequester(requester port.AuthorizedRequester) bool {
	if requester == nil {
		return true
	}
	value := reflect.ValueOf(requester)
	return value.Kind() == reflect.Pointer && value.IsNil()
}

// DefaultSnapshot returns the embedded fallback snapshot used before a runtime
// refresh or when only route templates are required.
func DefaultSnapshot() RuntimeSnapshot {
	return RuntimeSnapshot{
		Source:    SnapshotEmbedded,
		Routes:    defaultRoutes(),
		Languages: make(map[domain.LanguageID]domain.Language),
		Statuses:  defaultStatuses(),
	}
}

// ParseRuntimeConfig parses the upstream configuration document.
func ParseRuntimeConfig(body []byte, observedAt time.Time) (RuntimeSnapshot, error) {
	return parseRuntimeConfig(body, observedAt)
}

// Route returns one route template from the snapshot.
func (s RuntimeSnapshot) Route(name string) (string, bool) {
	value, ok := s.Routes[name]
	return value, ok && value != ""
}

var _ Loader = (*HTTPLoader)(nil)

// Catalog publishes immutable runtime snapshots.
type Catalog struct {
	mu      sync.RWMutex
	current RuntimeSnapshot
}

// NewCatalog validates and publishes an initial snapshot.
func NewCatalog(initial RuntimeSnapshot) (*Catalog, error) {
	if err := validateSnapshot(initial); err != nil {
		return nil, domain.Wrap(domain.ErrMalformedUpstream, "runtime catalog", err)
	}
	return &Catalog{current: cloneSnapshot(initial)}, nil
}

// Current returns the current immutable snapshot.
func (c *Catalog) Current() RuntimeSnapshot {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return cloneSnapshot(c.current)
}

// Replace validates and atomically publishes a complete candidate snapshot.
func (c *Catalog) Replace(snapshot RuntimeSnapshot) error {
	if err := validateSnapshot(snapshot); err != nil {
		return domain.Wrap(domain.ErrMalformedUpstream, "runtime catalog", err)
	}
	candidate := cloneSnapshot(snapshot)
	c.mu.Lock()
	c.current = candidate
	c.mu.Unlock()
	return nil
}

// LookupLanguage performs one exact ID, type, or name lookup.
//
// Precedence is: numeric ID, exact type, exact name, then case-insensitive
// type and name.
func (c *Catalog) LookupLanguage(value string) (domain.Language, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return domain.Language{}, false
	}
	snapshot := c.Current()
	languages := snapshot.Languages
	if languages == nil {
		return domain.Language{}, false
	}

	if id, err := strconv.Atoi(value); err == nil {
		if language, ok := languages[domain.LanguageID(id)]; ok {
			return cloneLanguage(language), true
		}
	}
	if language, ok := matchLanguage(languages, func(candidate domain.Language) bool {
		return candidate.Type == value
	}); ok {
		return language, true
	}
	if language, ok := matchLanguage(languages, func(candidate domain.Language) bool {
		return candidate.Name == value
	}); ok {
		return language, true
	}
	if language, ok := matchLanguage(languages, func(candidate domain.Language) bool {
		return candidate.Type != "" && strings.EqualFold(candidate.Type, value)
	}); ok {
		return language, true
	}
	if language, ok := matchLanguage(languages, func(candidate domain.Language) bool {
		return strings.EqualFold(candidate.Name, value)
	}); ok {
		return language, true
	}
	return domain.Language{}, false
}

// LanguageByID looks up one language by its runtime numeric ID.
func (c *Catalog) LanguageByID(id domain.LanguageID) (domain.Language, bool) {
	snapshot := c.Current()
	language, ok := snapshot.Languages[id]
	if !ok {
		return domain.Language{}, false
	}
	return cloneLanguage(language), true
}

// LookupLanguageByExtension finds an enabled language matching a file extension.
//
// Extensions are compared case-insensitively after trimming whitespace and any
// leading dot. When multiple enabled languages share an extension, the match
// with the highest ID is returned.
func (c *Catalog) LookupLanguageByExtension(extension string) (domain.Language, bool) {
	target := normalizeExtension(extension)
	if target == "" {
		return domain.Language{}, false
	}
	languages := c.Current().Languages
	if len(languages) == 0 {
		return domain.Language{}, false
	}

	var best domain.Language
	found := false
	for _, language := range languages {
		if language.Disabled || !languageHasExtension(language, target) {
			continue
		}
		if !found || language.ID > best.ID {
			best = language
			found = true
		}
	}
	if !found {
		return domain.Language{}, false
	}
	return cloneLanguage(best), true
}

func normalizeExtension(extension string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(extension), "."))
}

func languageHasExtension(language domain.Language, target string) bool {
	for _, candidate := range language.FileExts {
		if normalizeExtension(candidate) == target {
			return true
		}
	}
	return false
}

// RecordStatus looks up one status by its runtime numeric ID.
func (c *Catalog) RecordStatus(id int) (domain.RecordStatus, bool) {
	snapshot := c.Current()
	status, ok := snapshot.Statuses[id]
	if !ok {
		return domain.RecordStatus{}, false
	}
	return status, true
}

// matchLanguage returns a unique match for one lookup tier. An ambiguous tier
// yields found=false so that a later, narrower tier can still resolve it.
func matchLanguage(
	languages map[domain.LanguageID]domain.Language,
	match func(domain.Language) bool,
) (domain.Language, bool) {
	var found domain.Language
	matches := 0
	for _, language := range languages {
		if !match(language) {
			continue
		}
		matches++
		if matches > 1 {
			return domain.Language{}, false
		}
		found = language
	}
	if matches == 0 {
		return domain.Language{}, false
	}
	return cloneLanguage(found), true
}

func cloneLanguage(language domain.Language) domain.Language {
	if language.FileExts != nil {
		language.FileExts = append([]string(nil), language.FileExts...)
	}
	return language
}

// cloneSnapshot returns a deep copy of one snapshot.
func cloneSnapshot(snapshot RuntimeSnapshot) RuntimeSnapshot {
	clone := RuntimeSnapshot{
		ObservedAt: snapshot.ObservedAt,
		Source:     snapshot.Source,
	}
	if snapshot.Routes != nil {
		clone.Routes = make(map[string]string, len(snapshot.Routes))
		for name, route := range snapshot.Routes {
			clone.Routes[name] = route
		}
	}
	if snapshot.Languages != nil {
		clone.Languages = make(map[domain.LanguageID]domain.Language, len(snapshot.Languages))
		for id, language := range snapshot.Languages {
			clone.Languages[id] = cloneLanguage(language)
		}
	}
	if snapshot.Statuses != nil {
		clone.Statuses = make(map[int]domain.RecordStatus, len(snapshot.Statuses))
		for id, status := range snapshot.Statuses {
			clone.Statuses[id] = status
		}
	}
	return clone
}
