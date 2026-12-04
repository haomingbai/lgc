package config

import (
	"errors"
	"testing"

	"github.com/haomingbai/lgc/lib/domain"
)

func configCoverageCatalog(
	t *testing.T,
	languages map[domain.LanguageID]domain.Language,
	statuses map[int]domain.RecordStatus,
) *Catalog {
	t.Helper()
	catalog, err := NewCatalog(RuntimeSnapshot{
		Source:    SnapshotRuntime,
		Routes:    map[string]string{"home": "/home"},
		Languages: languages,
		Statuses:  statuses,
	})
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}
	return catalog
}

func TestCoverageCatalogLanguageLookupTiers(t *testing.T) {
	catalog := configCoverageCatalog(t, map[domain.LanguageID]domain.Language{
		10: {ID: 10, Type: "Py3", Name: "Python 3", FileExts: []string{"py"}},
		20: {ID: 20, Type: "Cpp20", Name: "C++20", FileExts: []string{"cpp", "cc"}},
		30: {ID: 30, Type: "Answer", Name: "Answer file"},
		40: {ID: 40, Type: "Dup", Name: "Alpha"},
		41: {ID: 41, Type: "Dup", Name: "Beta"},
		50: {ID: 50, Type: "Shared", Name: "Type wins"},
		51: {ID: 51, Type: "Other", Name: "Shared"},
	}, nil)

	cases := []struct {
		value  string
		wantID domain.LanguageID
		wantOK bool
	}{
		{value: "10", wantID: 10, wantOK: true},
		{value: "010", wantID: 10, wantOK: true},
		{value: "Py3", wantID: 10, wantOK: true},
		{value: "Python 3", wantID: 10, wantOK: true},
		{value: "py3", wantID: 10, wantOK: true},
		{value: "python 3", wantID: 10, wantOK: true},
		{value: "  Cpp20  ", wantID: 20, wantOK: true},
		{value: "cpp20", wantID: 20, wantOK: true},
		{value: "Answer", wantID: 30, wantOK: true},
		{value: "answer file", wantID: 30, wantOK: true},
		{value: "Dup", wantID: 0, wantOK: false},
		{value: "Alpha", wantID: 40, wantOK: true},
		{value: "alpha", wantID: 40, wantOK: true},
		{value: "Shared", wantID: 50, wantOK: true},
		{value: "missing", wantID: 0, wantOK: false},
		{value: "999", wantID: 0, wantOK: false},
		{value: "", wantID: 0, wantOK: false},
		{value: "   ", wantID: 0, wantOK: false},
	}
	for _, testCase := range cases {
		t.Run(testCase.value, func(t *testing.T) {
			language, ok := catalog.LookupLanguage(testCase.value)
			if ok != testCase.wantOK {
				t.Fatalf("LookupLanguage(%q) ok = %v, want %v (language %+v)",
					testCase.value, ok, testCase.wantOK, language)
			}
			if ok && language.ID != testCase.wantID {
				t.Fatalf("LookupLanguage(%q) id = %d, want %d", testCase.value, language.ID, testCase.wantID)
			}
		})
	}
}

func TestCoverageCatalogLookupReturnsCopies(t *testing.T) {
	catalog := configCoverageCatalog(t, map[domain.LanguageID]domain.Language{
		20: {ID: 20, Type: "Cpp20", Name: "C++20", FileExts: []string{"cpp", "cc"}},
	}, nil)

	first, ok := catalog.LookupLanguage("Cpp20")
	if !ok {
		t.Fatal("LookupLanguage(Cpp20) failed")
	}
	first.Name = "mutated"
	first.FileExts[0] = "mutated"
	second, ok := catalog.LookupLanguage("Cpp20")
	if !ok {
		t.Fatal("second LookupLanguage(Cpp20) failed")
	}
	if second.Name != "C++20" || second.FileExts[0] != "cpp" {
		t.Fatalf("lookup result was mutated: %+v", second)
	}

	byID, ok := catalog.LanguageByID(20)
	if !ok {
		t.Fatal("LanguageByID(20) failed")
	}
	byID.FileExts[0] = "mutated"
	again, ok := catalog.LanguageByID(20)
	if !ok || again.FileExts[0] != "cpp" {
		t.Fatalf("LanguageByID result was mutated: %+v", again)
	}
}

func TestCoverageCatalogMissingTables(t *testing.T) {
	catalog, err := NewCatalog(RuntimeSnapshot{
		Routes: map[string]string{"home": "/home"},
	})
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}
	if _, ok := catalog.LookupLanguage("anything"); ok {
		t.Fatal("LookupLanguage succeeded without a language table")
	}
	if _, ok := catalog.LanguageByID(1); ok {
		t.Fatal("LanguageByID succeeded without a language table")
	}
	if _, ok := catalog.RecordStatus(0); ok {
		t.Fatal("RecordStatus succeeded without a status table")
	}
	if route, ok := catalog.Current().Route("home"); !ok || route != "/home" {
		t.Fatalf("home route = %q ok=%v", route, ok)
	}
}

func TestCoverageSnapshotRouteLookup(t *testing.T) {
	catalog, err := NewCatalog(RuntimeSnapshot{
		Routes: map[string]string{"present": "/present", "empty": ""},
	})
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}
	snapshot := catalog.Current()
	if route, ok := snapshot.Route("present"); !ok || route != "/present" {
		t.Fatalf("present route = %q ok=%v", route, ok)
	}
	if route, ok := snapshot.Route("empty"); ok {
		t.Fatalf("empty route reported as available: %q", route)
	}
	if _, ok := snapshot.Route("missing"); ok {
		t.Fatal("missing route reported as available")
	}
}

func TestCoverageCatalogSnapshotIsolation(t *testing.T) {
	source := RuntimeSnapshot{
		Source:    SnapshotRuntime,
		Routes:    map[string]string{"home": "/home"},
		Languages: map[domain.LanguageID]domain.Language{1: {ID: 1, Name: "C++", FileExts: []string{"cpp"}}},
		Statuses:  map[int]domain.RecordStatus{2: {ID: 2, Name: "Accepted"}},
	}
	catalog, err := NewCatalog(source)
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}

	source.Routes["home"] = "/mutated"
	source.Languages[1] = domain.Language{ID: 1, Name: "mutated"}
	source.Statuses[2] = domain.RecordStatus{ID: 2, Name: "mutated"}

	current := catalog.Current()
	if current.Routes["home"] != "/home" {
		t.Fatalf("catalog route = %q, want /home", current.Routes["home"])
	}
	if current.Languages[1].Name != "C++" {
		t.Fatalf("catalog language = %+v", current.Languages[1])
	}
	if current.Statuses[2].Name != "Accepted" {
		t.Fatalf("catalog status = %+v", current.Statuses[2])
	}

	current.Routes["injected"] = "/injected"
	delete(current.Statuses, 2)
	entry := current.Languages[1]
	entry.FileExts[0] = "mutated"

	fresh := catalog.Current()
	if _, ok := fresh.Routes["injected"]; ok {
		t.Fatal("catalog route map was mutated through Current")
	}
	if _, ok := fresh.Statuses[2]; !ok {
		t.Fatal("catalog status map was mutated through Current")
	}
	if fresh.Languages[1].FileExts[0] != "cpp" {
		t.Fatalf("catalog extensions were mutated through Current: %v", fresh.Languages[1].FileExts)
	}

	replacement := RuntimeSnapshot{
		Source:   SnapshotRuntime,
		Routes:   map[string]string{"home": "/replaced"},
		Statuses: map[int]domain.RecordStatus{2: {ID: 2, Name: "Accepted"}},
	}
	if err := catalog.Replace(replacement); err != nil {
		t.Fatalf("Replace: %v", err)
	}
	replacement.Routes["home"] = "/mutated-after-replace"
	if route, ok := catalog.Current().Route("home"); !ok || route != "/replaced" {
		t.Fatalf("replaced route = %q ok=%v", route, ok)
	}
}

func TestCoverageCatalogRejectsInvalidSnapshots(t *testing.T) {
	cases := []struct {
		name     string
		snapshot RuntimeSnapshot
	}{
		{name: "zero snapshot", snapshot: RuntimeSnapshot{}},
		{
			name:     "blank route name",
			snapshot: RuntimeSnapshot{Routes: map[string]string{"": "/home"}},
		},
		{
			name:     "origin route",
			snapshot: RuntimeSnapshot{Routes: map[string]string{"home": "https://example.com/x"}},
		},
		{
			name:     "backslash route",
			snapshot: RuntimeSnapshot{Routes: map[string]string{"home": `/a\b`}},
		},
		{
			name:     "control character route",
			snapshot: RuntimeSnapshot{Routes: map[string]string{"home": "/a\x7fb"}},
		},
		{
			name:     "invalid URL escape route",
			snapshot: RuntimeSnapshot{Routes: map[string]string{"home": "/%zz"}},
		},
		{
			name: "language id mismatch",
			snapshot: RuntimeSnapshot{
				Routes:    map[string]string{"home": "/home"},
				Languages: map[domain.LanguageID]domain.Language{5: {ID: 6, Name: "C++"}},
			},
		},
		{
			name: "blank language name",
			snapshot: RuntimeSnapshot{
				Routes:    map[string]string{"home": "/home"},
				Languages: map[domain.LanguageID]domain.Language{5: {ID: 5, Name: " "}},
			},
		},
		{
			name: "ambiguous language name",
			snapshot: RuntimeSnapshot{
				Routes: map[string]string{"home": "/home"},
				Languages: map[domain.LanguageID]domain.Language{
					1: {ID: 1, Name: "Cpp"},
					2: {ID: 2, Name: "cpp"},
				},
			},
		},
		{
			name: "invalid language extension",
			snapshot: RuntimeSnapshot{
				Routes: map[string]string{"home": "/home"},
				Languages: map[domain.LanguageID]domain.Language{
					5: {ID: 5, Name: "C++", FileExts: []string{"bad/ext"}},
				},
			},
		},
		{
			name: "status id mismatch",
			snapshot: RuntimeSnapshot{
				Routes:   map[string]string{"home": "/home"},
				Statuses: map[int]domain.RecordStatus{3: {ID: 4, Name: "Accepted"}},
			},
		},
		{
			name: "blank status name",
			snapshot: RuntimeSnapshot{
				Routes:   map[string]string{"home": "/home"},
				Statuses: map[int]domain.RecordStatus{3: {ID: 3, Name: " "}},
			},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := NewCatalog(testCase.snapshot)
			if err == nil {
				t.Fatal("NewCatalog accepted an invalid snapshot")
			}
			if !errors.Is(err, domain.ErrMalformedUpstream) {
				t.Fatalf("error category = %v, want ErrMalformedUpstream", err)
			}
			var domainError *domain.Error
			if !errors.As(err, &domainError) {
				t.Fatalf("error %T is not a *domain.Error", err)
			}
			if domainError.Operation != "runtime catalog" {
				t.Fatalf("operation = %q, want %q", domainError.Operation, "runtime catalog")
			}

			catalog, err := NewCatalog(DefaultSnapshot())
			if err != nil {
				t.Fatalf("NewCatalog(DefaultSnapshot): %v", err)
			}
			before := catalog.Current()
			if replaceErr := catalog.Replace(testCase.snapshot); replaceErr == nil {
				t.Fatal("Replace accepted an invalid snapshot")
			}
			after := catalog.Current()
			if after.Source != before.Source || len(after.Routes) != len(before.Routes) {
				t.Fatalf("failed Replace changed the snapshot: %+v", after)
			}
		})
	}
}
