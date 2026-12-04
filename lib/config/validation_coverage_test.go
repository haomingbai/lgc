package config

import (
	"strings"
	"testing"

	"github.com/haomingbai/lgc/lib/domain"
)

func configCoverageRoutes() map[string]string {
	return map[string]string{"home": "/home"}
}

func TestCoverageValidateSnapshotRules(t *testing.T) {
	cases := []struct {
		name      string
		snapshot  RuntimeSnapshot
		wantError string
	}{
		{
			name:     "valid snapshot",
			snapshot: RuntimeSnapshot{Routes: configCoverageRoutes()},
		},
		{
			name:     "empty route value is allowed",
			snapshot: RuntimeSnapshot{Routes: map[string]string{"optional": ""}},
		},
		{
			name:      "missing route table",
			snapshot:  RuntimeSnapshot{},
			wantError: "no route table",
		},
		{
			name:      "blank route name",
			snapshot:  RuntimeSnapshot{Routes: map[string]string{" ": "/home"}},
			wantError: "route name is empty",
		},
		{
			name:      "origin route",
			snapshot:  RuntimeSnapshot{Routes: map[string]string{"home": "https://example.com/x"}},
			wantError: "same-origin",
		},
		{
			name:      "protocol-relative route",
			snapshot:  RuntimeSnapshot{Routes: map[string]string{"home": "//example.com/x"}},
			wantError: "same-origin",
		},
		{
			name:      "relative route",
			snapshot:  RuntimeSnapshot{Routes: map[string]string{"home": "relative"}},
			wantError: "same-origin",
		},
		{
			name:      "backslash route",
			snapshot:  RuntimeSnapshot{Routes: map[string]string{"home": `/a\b`}},
			wantError: "same-origin",
		},
		{
			name:      "control character route",
			snapshot:  RuntimeSnapshot{Routes: map[string]string{"home": "/a\x7fb"}},
			wantError: "same-origin",
		},
		{
			name:      "invalid URL escape route",
			snapshot:  RuntimeSnapshot{Routes: map[string]string{"home": "/%zz"}},
			wantError: "same-origin",
		},
		{
			name: "language id mismatch",
			snapshot: RuntimeSnapshot{
				Routes:    configCoverageRoutes(),
				Languages: map[domain.LanguageID]domain.Language{5: {ID: 6, Name: "C++"}},
			},
			wantError: "does not match map key",
		},
		{
			name: "blank language name",
			snapshot: RuntimeSnapshot{
				Routes:    configCoverageRoutes(),
				Languages: map[domain.LanguageID]domain.Language{5: {ID: 5, Name: "  "}},
			},
			wantError: "missing its name",
		},
		{
			name: "ambiguous language name",
			snapshot: RuntimeSnapshot{
				Routes: configCoverageRoutes(),
				Languages: map[domain.LanguageID]domain.Language{
					1: {ID: 1, Name: "Cpp"},
					2: {ID: 2, Name: "cpp"},
				},
			},
			wantError: "ambiguous",
		},
		{
			name: "invalid language extension",
			snapshot: RuntimeSnapshot{
				Routes: configCoverageRoutes(),
				Languages: map[domain.LanguageID]domain.Language{
					5: {ID: 5, Name: "C++", FileExts: []string{"bad/ext"}},
				},
			},
			wantError: "file-extension",
		},
		{
			name: "status id mismatch",
			snapshot: RuntimeSnapshot{
				Routes:   configCoverageRoutes(),
				Statuses: map[int]domain.RecordStatus{3: {ID: 4, Name: "Accepted"}},
			},
			wantError: "does not match map key",
		},
		{
			name: "blank status name",
			snapshot: RuntimeSnapshot{
				Routes:   configCoverageRoutes(),
				Statuses: map[int]domain.RecordStatus{3: {ID: 3, Name: " "}},
			},
			wantError: "missing its name",
		},
		{
			name: "valid full snapshot",
			snapshot: RuntimeSnapshot{
				Routes: configCoverageRoutes(),
				Languages: map[domain.LanguageID]domain.Language{
					1: {ID: 1, Name: "C++", FileExts: []string{"cpp"}},
				},
				Statuses: map[int]domain.RecordStatus{0: {ID: 0, Name: "Waiting"}},
			},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := validateSnapshot(testCase.snapshot)
			if testCase.wantError == "" {
				if err != nil {
					t.Fatalf("validateSnapshot: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("validateSnapshot unexpectedly succeeded")
			}
			if !strings.Contains(err.Error(), testCase.wantError) {
				t.Fatalf("error %q does not contain %q", err, testCase.wantError)
			}
		})
	}
}

func TestCoverageCloneSnapshotIsolation(t *testing.T) {
	empty := cloneSnapshot(RuntimeSnapshot{})
	if empty.Routes != nil || empty.Languages != nil || empty.Statuses != nil {
		t.Fatalf("zero snapshot clone = %+v, want nil maps", empty)
	}
	if empty.Source != "" || !empty.ObservedAt.IsZero() {
		t.Fatalf("zero snapshot clone metadata = %+v", empty)
	}

	original := RuntimeSnapshot{
		Source:    SnapshotRuntime,
		Routes:    map[string]string{"home": "/home"},
		Languages: map[domain.LanguageID]domain.Language{1: {ID: 1, Name: "C++", FileExts: []string{"cpp"}}},
		Statuses:  map[int]domain.RecordStatus{2: {ID: 2, Name: "Accepted"}},
	}
	clone := cloneSnapshot(original)
	clone.Routes["home"] = "/changed"
	clone.Languages[1] = domain.Language{ID: 1, Name: "changed"}
	clone.Statuses[2] = domain.RecordStatus{ID: 2, Name: "changed"}
	clone.Statuses[3] = domain.RecordStatus{ID: 3, Name: "added"}

	if original.Routes["home"] != "/home" {
		t.Fatalf("original route mutated: %q", original.Routes["home"])
	}
	if original.Languages[1].Name != "C++" {
		t.Fatalf("original language mutated: %+v", original.Languages[1])
	}
	if original.Statuses[2].Name != "Accepted" {
		t.Fatalf("original status mutated: %+v", original.Statuses[2])
	}
	if _, ok := original.Statuses[3]; ok {
		t.Fatal("original status map gained an entry")
	}

	second := cloneSnapshot(original)
	entry := second.Languages[1]
	entry.FileExts[0] = "mutated"
	if original.Languages[1].FileExts[0] != "cpp" {
		t.Fatalf("original extension slice mutated: %v", original.Languages[1].FileExts)
	}
}

func TestCoverageParseFileExtensions(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		want    []string
		wantErr bool
	}{
		{name: "absent", raw: "", want: nil},
		{name: "null", raw: "null", want: nil},
		{name: "array", raw: `["cpp","cc"]`, want: []string{"cpp", "cc"}},
		{name: "single string", raw: `"py"`, want: []string{"py"}},
		{name: "empty array", raw: `[]`, want: []string{}},
		{name: "empty string", raw: `""`, wantErr: true},
		{name: "number", raw: `27`, wantErr: true},
		{name: "object", raw: `{"cpp":true}`, wantErr: true},
		{name: "mixed array", raw: `["cpp",27]`, wantErr: true},
		{name: "invalid array entry", raw: `["ok","bad/ext"]`, wantErr: true},
		{name: "control character entry", raw: `["a\u0001b"]`, wantErr: true},
		{name: "long entry", raw: `["` + strings.Repeat("a", 33) + `"]`, wantErr: true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := parseFileExtensions([]byte(testCase.raw))
			if testCase.wantErr {
				if err == nil {
					t.Fatalf("parseFileExtensions(%q) = %v, want error", testCase.raw, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseFileExtensions(%q): %v", testCase.raw, err)
			}
			if len(got) != len(testCase.want) {
				t.Fatalf("extensions = %v, want %v", got, testCase.want)
			}
			for index := range testCase.want {
				if got[index] != testCase.want[index] {
					t.Fatalf("extensions[%d] = %q, want %q", index, got[index], testCase.want[index])
				}
			}
		})
	}
}

func TestCoverageValidFileExtension(t *testing.T) {
	valid := []string{
		"cpp",
		"c++",
		"rs",
		"a_b",
		"a-b",
		"a.b",
		"cxx17",
		strings.Repeat("a", 32),
	}
	for _, extension := range valid {
		if !validFileExtension(extension) {
			t.Fatalf("validFileExtension(%q) = false, want true", extension)
		}
	}

	invalid := []string{
		"",
		strings.Repeat("a", 33),
		"a b",
		"a\tb",
		"a/b",
		`a\b`,
		"a;b",
		"a,b",
		`a"b`,
		"a'b",
		"a:b",
		"a*b",
		"a?b",
		"a<b",
		"a>b",
		"a|b",
		"a\x7fb",
		"café",
	}
	for _, extension := range invalid {
		if validFileExtension(extension) {
			t.Fatalf("validFileExtension(%q) = true, want false", extension)
		}
	}
}
