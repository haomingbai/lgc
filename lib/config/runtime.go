package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/haomingbai/lgc/lib/domain"
)

var (
	errMissingRoute        = errors.New("runtime configuration has no route table")
	errMissingLanguageID   = errors.New("language entry is missing its id")
	errMissingLanguageName = errors.New("language entry is missing its name")
	errMissingStatusID     = errors.New("record-status entry is missing its id")
	errMissingStatusName   = errors.New("record-status entry is missing its name")
	errMalformedRoute      = errors.New("route is not a same-origin path")
	errMalformedFileExt    = errors.New("invalid file-extension metadata")
)

// rawRuntimeConfig is the tolerant view of GET /_lfe/config/auth. The upstream
// document carries many additional keys that this client does not use.
type rawRuntimeConfig struct {
	Route        map[string]string          `json:"route"`
	Languages    map[string]rawLanguage     `json:"CodeLanguage"`
	RecordStatus map[string]rawRecordStatus `json:"RecordStatus"`
}

type rawLanguage struct {
	ID       *int            `json:"id"`
	Type     string          `json:"type"`
	Name     string          `json:"name"`
	Family   string          `json:"family"`
	Disabled bool            `json:"disabled"`
	CanO2    bool            `json:"canO2"`
	FileExt  json.RawMessage `json:"fileExt"`
}

type rawRecordStatus struct {
	ID        *int   `json:"id"`
	Type      string `json:"type"`
	Name      string `json:"name"`
	ShortName string `json:"shortName"`
}

// parseRuntimeConfig converts the upstream document into one validated
// snapshot. It ignores unrelated top-level keys on purpose.
func parseRuntimeConfig(body []byte, observedAt time.Time) (RuntimeSnapshot, error) {
	var raw rawRuntimeConfig
	if err := json.Unmarshal(body, &raw); err != nil {
		return RuntimeSnapshot{}, domain.Wrap(domain.ErrMalformedUpstream, "parse runtime config", err)
	}
	if len(raw.Route) == 0 {
		return RuntimeSnapshot{}, domain.Wrap(domain.ErrMalformedUpstream, "parse runtime config", errMissingRoute)
	}

	routes := make(map[string]string, len(raw.Route))
	for name, value := range raw.Route {
		routes[name] = value
	}

	languages := make(map[domain.LanguageID]domain.Language, len(raw.Languages))
	for key, entry := range raw.Languages {
		id, err := strconv.Atoi(key)
		if err != nil {
			return RuntimeSnapshot{}, domain.Wrap(
				domain.ErrMalformedUpstream,
				"parse runtime config",
				fmt.Errorf("language key %q is not numeric", key),
			)
		}
		if entry.ID == nil {
			return RuntimeSnapshot{}, domain.Wrap(
				domain.ErrMalformedUpstream,
				"parse runtime config",
				fmt.Errorf("language %d: %w", id, errMissingLanguageID),
			)
		}
		if *entry.ID != id {
			return RuntimeSnapshot{}, domain.Wrap(
				domain.ErrMalformedUpstream,
				"parse runtime config",
				fmt.Errorf("language key %q does not match id %d", key, *entry.ID),
			)
		}
		if strings.TrimSpace(entry.Name) == "" {
			return RuntimeSnapshot{}, domain.Wrap(
				domain.ErrMalformedUpstream,
				"parse runtime config",
				fmt.Errorf("language %d: %w", id, errMissingLanguageName),
			)
		}
		if _, duplicate := languages[domain.LanguageID(id)]; duplicate {
			return RuntimeSnapshot{}, domain.Wrap(
				domain.ErrMalformedUpstream,
				"parse runtime config",
				fmt.Errorf("language id %d is duplicated", id),
			)
		}
		extensions, err := parseFileExtensions(entry.FileExt)
		if err != nil {
			return RuntimeSnapshot{}, domain.Wrap(
				domain.ErrMalformedUpstream,
				"parse runtime config",
				fmt.Errorf("language %d: %w", id, err),
			)
		}
		languages[domain.LanguageID(id)] = domain.Language{
			ID:       domain.LanguageID(id),
			Type:     entry.Type,
			Name:     entry.Name,
			Family:   entry.Family,
			Disabled: entry.Disabled,
			CanO2:    entry.CanO2,
			FileExts: extensions,
		}
	}

	statuses := make(map[int]domain.RecordStatus, len(raw.RecordStatus))
	for key, entry := range raw.RecordStatus {
		id, err := strconv.Atoi(key)
		if err != nil {
			return RuntimeSnapshot{}, domain.Wrap(
				domain.ErrMalformedUpstream,
				"parse runtime config",
				fmt.Errorf("record-status key %q is not numeric", key),
			)
		}
		if entry.ID == nil {
			return RuntimeSnapshot{}, domain.Wrap(
				domain.ErrMalformedUpstream,
				"parse runtime config",
				fmt.Errorf("record status %d: %w", id, errMissingStatusID),
			)
		}
		if *entry.ID != id {
			return RuntimeSnapshot{}, domain.Wrap(
				domain.ErrMalformedUpstream,
				"parse runtime config",
				fmt.Errorf("record-status key %q does not match id %d", key, *entry.ID),
			)
		}
		if strings.TrimSpace(entry.Name) == "" {
			return RuntimeSnapshot{}, domain.Wrap(
				domain.ErrMalformedUpstream,
				"parse runtime config",
				fmt.Errorf("record status %d: %w", id, errMissingStatusName),
			)
		}
		if _, duplicate := statuses[*entry.ID]; duplicate {
			return RuntimeSnapshot{}, domain.Wrap(
				domain.ErrMalformedUpstream,
				"parse runtime config",
				fmt.Errorf("record status id %d is duplicated", *entry.ID),
			)
		}
		terminal := *entry.ID != 0 && *entry.ID != 1
		statuses[*entry.ID] = domain.RecordStatus{
			ID:       *entry.ID,
			Type:     entry.Type,
			Name:     entry.Name,
			Short:    entry.ShortName,
			Terminal: terminal,
		}
	}

	snapshot := RuntimeSnapshot{
		ObservedAt: observedAt,
		Source:     SnapshotRuntime,
		Routes:     routes,
		Languages:  languages,
		Statuses:   statuses,
	}
	if err := validateSnapshot(snapshot); err != nil {
		return RuntimeSnapshot{}, domain.Wrap(domain.ErrMalformedUpstream, "parse runtime config", err)
	}
	return snapshot, nil
}

// parseFileExtensions accepts the observed array form and a single string.
func parseFileExtensions(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err == nil {
		for _, extension := range list {
			if !validFileExtension(extension) {
				return nil, errMalformedFileExt
			}
		}
		return list, nil
	}
	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		if !validFileExtension(single) {
			return nil, errMalformedFileExt
		}
		return []string{single}, nil
	}
	return nil, errMalformedFileExt
}

func validFileExtension(extension string) bool {
	if extension == "" || len(extension) > 32 {
		return false
	}
	for i := 0; i < len(extension); i++ {
		character := extension[i]
		if character <= 0x20 || character >= 0x7f {
			return false
		}
		switch character {
		case '/', '\\', ';', ',', '"', '\'', ':', '*', '?', '<', '>', '|':
			return false
		}
	}
	return true
}

// validateSnapshot applies the shared validation rules to embedded and runtime
// snapshots alike.
func validateSnapshot(snapshot RuntimeSnapshot) error {
	if len(snapshot.Routes) == 0 {
		return errMissingRoute
	}
	for name, route := range snapshot.Routes {
		if strings.TrimSpace(name) == "" {
			return errors.New("route name is empty")
		}
		if route == "" {
			continue
		}
		if !validRoute(route) {
			return fmt.Errorf("route %q: %w", name, errMalformedRoute)
		}
	}

	names := make(map[string]domain.LanguageID, len(snapshot.Languages))
	for id, language := range snapshot.Languages {
		if language.ID != id {
			return fmt.Errorf("language %d: id %d does not match map key", id, language.ID)
		}
		if strings.TrimSpace(language.Name) == "" {
			return fmt.Errorf("language %d: %w", id, errMissingLanguageName)
		}
		folded := strings.ToLower(language.Name)
		if other, exists := names[folded]; exists && other != id {
			return fmt.Errorf("language name %q is ambiguous", language.Name)
		}
		names[folded] = id
		for _, extension := range language.FileExts {
			if !validFileExtension(extension) {
				return fmt.Errorf("language %d: %w", id, errMalformedFileExt)
			}
		}
	}

	for id, status := range snapshot.Statuses {
		if status.ID != id {
			return fmt.Errorf("record status %d: id %d does not match map key", id, status.ID)
		}
		if strings.TrimSpace(status.Name) == "" {
			return fmt.Errorf("record status %d: %w", id, errMissingStatusName)
		}
	}
	return nil
}

// validRoute accepts only root-relative paths that cannot change origin.
func validRoute(route string) bool {
	if route == "" || !strings.HasPrefix(route, "/") || strings.HasPrefix(route, "//") {
		return false
	}
	if strings.Contains(route, "\\") {
		return false
	}
	for i := 0; i < len(route); i++ {
		if route[i] < 0x20 || route[i] == 0x7f {
			return false
		}
	}
	parsed, err := url.Parse(route)
	if err != nil {
		return false
	}
	return !parsed.IsAbs() && parsed.Host == "" && parsed.User == nil
}

// defaultRoutes is the embedded fallback route table.
func defaultRoutes() map[string]string {
	return map[string]string{
		"auth.login":         "/auth/login",
		"do_auth.password":   "/do-auth/password",
		"captcha":            "/lg4/captcha",
		"problem.show":       "/problem/{pid}",
		"api.problem.submit": "/fe/api/problem/submit/{pid}",
		"api.verify.captcha": "/api/verify/captcha",
		"record.show":        "/record/{id}",
	}
}

// defaultStatuses is the embedded fallback status table captured from the
// runtime configuration. Terminality follows the observed "poll again"
// metadata; statuses 0 and 1 are non-terminal.
func defaultStatuses() map[int]domain.RecordStatus {
	statuses := []domain.RecordStatus{
		{ID: -1, Type: "Unshown", Name: "Unshown", Terminal: true},
		{ID: 0, Type: "Waiting", Name: "Waiting", Short: "Waiting", Terminal: false},
		{ID: 1, Type: "Judging", Name: "Judging", Short: "Judging", Terminal: false},
		{ID: 2, Type: "Compile Error", Name: "Compile Error", Short: "CE", Terminal: true},
		{ID: 3, Type: "Output Limit Exceeded", Name: "Output Limit Exceeded", Short: "OLE", Terminal: true},
		{ID: 4, Type: "Memory Limit Exceeded", Name: "Memory Limit Exceeded", Short: "MLE", Terminal: true},
		{ID: 5, Type: "Time Limit Exceeded", Name: "Time Limit Exceeded", Short: "TLE", Terminal: true},
		{ID: 6, Type: "Wrong Answer", Name: "Wrong Answer", Short: "WA", Terminal: true},
		{ID: 7, Type: "Runtime Error", Name: "Runtime Error", Short: "RE", Terminal: true},
		{ID: 11, Type: "Invalid / Unknown Error", Name: "Invalid / Unknown Error", Short: "UKE", Terminal: true},
		{ID: 12, Type: "Accepted", Name: "Accepted", Short: "AC", Terminal: true},
		{ID: 14, Type: "Unaccepted", Name: "Unaccepted", Short: "NAC", Terminal: true},
		{ID: 19, Type: "Skipped", Name: "Skipped", Short: "SK", Terminal: true},
		{ID: 21, Type: "Hack Success", Name: "Hack Success", Short: "Hack Success", Terminal: true},
		{ID: 22, Type: "Hack Failure", Name: "Hack Failure", Short: "Hack Failure", Terminal: true},
		{ID: 23, Type: "Hack Skipped", Name: "Hack Skipped", Short: "Hack Skipped", Terminal: true},
	}
	result := make(map[int]domain.RecordStatus, len(statuses))
	for _, status := range statuses {
		result[status.ID] = status
	}
	return result
}
