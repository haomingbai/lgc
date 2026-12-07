package config

import (
	"testing"
	"time"

	"github.com/haomingbai/lgc/lib/domain"
)

const runtimeFixture = `{
  "route": {
    "auth.login": "/auth/login",
    "do_auth.password": "/do-auth/password",
    "captcha": "/lg4/captcha",
    "problem.show": "/problem/{pid}",
    "api.problem.submit": "/fe/api/problem/submit/{pid}",
    "api.verify.captcha": "/api/verify/captcha",
    "record.show": "/record/{id}"
  },
  "CodeLanguage": {
    "27": {"id": 27, "type": "Cpp20", "name": "C++20", "family": "C++", "disabled": false, "canO2": true, "fileExt": ["cpp", "cc"]},
    "7": {"id": 7, "type": "Py3", "name": "Python 3", "family": "Python", "disabled": false, "canO2": false, "fileExt": "py"},
    "5": {"id": 5, "type": "Answer", "name": "Answer file", "disabled": true, "canO2": false}
  },
  "RecordStatus": {
    "0": {"id": 0, "type": "Waiting", "name": "Waiting", "shortName": "Waiting", "pollAgain": true},
    "1": {"id": 1, "type": "Judging", "name": "Judging", "shortName": "Judging", "pollAgain": true},
    "12": {"id": 12, "type": "Accepted", "name": "Accepted", "shortName": "AC"},
    "6": {"id": 6, "type": "Wrong Answer", "name": "Wrong Answer", "shortName": "WA"}
  },
  "unrelated": {"ignored": true}
}`

func TestParseRuntimeConfig(t *testing.T) {
	observed := time.Unix(1700000000, 0)
	snapshot, err := ParseRuntimeConfig([]byte(runtimeFixture), observed)
	if err != nil {
		t.Fatalf("ParseRuntimeConfig: %v", err)
	}
	if snapshot.Source != SnapshotRuntime {
		t.Fatalf("source = %q", snapshot.Source)
	}
	if !snapshot.ObservedAt.Equal(observed) {
		t.Fatalf("observedAt = %v", snapshot.ObservedAt)
	}
	if route, ok := snapshot.Route("problem.show"); !ok || route != "/problem/{pid}" {
		t.Fatalf("problem route = %q ok=%v", route, ok)
	}
	cpp, ok := snapshot.Languages[27]
	if !ok || cpp.ID != 27 || cpp.Type != "Cpp20" || !cpp.CanO2 || cpp.Disabled {
		t.Fatalf("unexpected C++ entry: %+v", cpp)
	}
	if len(cpp.FileExts) != 2 || cpp.FileExts[0] != "cpp" {
		t.Fatalf("unexpected extensions: %v", cpp.FileExts)
	}
	python, ok := snapshot.Languages[7]
	if !ok || len(python.FileExts) != 1 || python.FileExts[0] != "py" {
		t.Fatalf("unexpected Python entry: %+v", python)
	}
	if status, ok := snapshot.Statuses[0]; !ok || status.Terminal {
		t.Fatalf("status 0 = %+v ok=%v", status, ok)
	}
	if status, ok := snapshot.Statuses[1]; !ok || status.Terminal {
		t.Fatalf("status 1 = %+v ok=%v", status, ok)
	}
	if status, ok := snapshot.Statuses[12]; !ok || !status.Terminal || status.Short != "AC" {
		t.Fatalf("status 12 = %+v ok=%v", status, ok)
	}
	if status, ok := snapshot.Statuses[6]; !ok || !status.Terminal {
		t.Fatalf("status 6 = %+v ok=%v", status, ok)
	}
}

func TestParseRuntimeConfigRejectsMalformedDocuments(t *testing.T) {
	cases := []string{
		`{}`,
		`{"route": {}}`,
		`{"route": {"bad": "https://example.com/x"}}`,
		`{"route": {"bad": "//example.com/x"}}`,
		`{"route": {"ok": "/x"}, "CodeLanguage": {"27": {"name": "C++"}}}`,
		`{"route": {"ok": "/x"}, "CodeLanguage": {"27": {"id": 28, "name": "C++"}}}`,
		`{"route": {"ok": "/x"}, "CodeLanguage": {"27": {"id": 27, "name": ""}}}`,
		`{"route": {"ok": "/x"}, "CodeLanguage": {"27": {"id": 27, "name": "C++", "fileExt": ["bad/ext"]}}}`,
		`{"route": {"ok": "/x"}, "RecordStatus": {"0": {"name": "Waiting"}}}`,
	}
	for _, document := range cases {
		if _, err := ParseRuntimeConfig([]byte(document), time.Time{}); err == nil {
			t.Fatalf("ParseRuntimeConfig(%q) unexpectedly succeeded", document)
		}
	}
}

func TestDefaultSnapshotAndCatalogLookup(t *testing.T) {
	snapshot := DefaultSnapshot()
	if snapshot.Source != SnapshotEmbedded {
		t.Fatalf("source = %q", snapshot.Source)
	}
	for _, name := range []string{
		"auth.login",
		"do_auth.password",
		"captcha",
		"problem.show",
		"api.problem.submit",
		"api.verify.captcha",
		"record.show",
	} {
		if _, ok := snapshot.Route(name); !ok {
			t.Fatalf("default route %q missing", name)
		}
	}
	if status, ok := snapshot.Statuses[0]; !ok || status.Terminal {
		t.Fatalf("default status 0 = %+v", status)
	}
	if status, ok := snapshot.Statuses[12]; !ok || !status.Terminal {
		t.Fatalf("default status 12 = %+v", status)
	}

	catalog, err := NewCatalog(snapshot)
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}

	languageSnapshot := snapshot
	languageSnapshot.Languages = map[domain.LanguageID]domain.Language{
		27: {ID: 27, Type: "Cpp20", Name: "C++20", CanO2: true},
		7:  {ID: 7, Type: "Py3", Name: "Python 3"},
		5:  {ID: 5, Type: "Answer", Name: "Answer file", Disabled: true},
	}
	if err := catalog.Replace(languageSnapshot); err != nil {
		t.Fatalf("Replace: %v", err)
	}

	for _, value := range []string{"27", "Cpp20", "C++20", "cpp20", "c++20"} {
		language, ok := catalog.LookupLanguage(value)
		if !ok || language.ID != 27 {
			t.Fatalf("LookupLanguage(%q) = %+v ok=%v", value, language, ok)
		}
	}
	if _, ok := catalog.LookupLanguage("Python"); ok {
		t.Fatal("fuzzy lookup unexpectedly succeeded")
	}
	if language, ok := catalog.LookupLanguage("5"); !ok || !language.Disabled {
		t.Fatalf("disabled lookup = %+v ok=%v", language, ok)
	}
	if _, ok := catalog.LookupLanguage("999"); ok {
		t.Fatal("unknown id lookup succeeded")
	}
	if language, ok := catalog.LanguageByID(7); !ok || language.Name != "Python 3" {
		t.Fatalf("LanguageByID = %+v ok=%v", language, ok)
	}
	if status, ok := catalog.RecordStatus(12); !ok || !status.Terminal {
		t.Fatalf("RecordStatus = %+v ok=%v", status, ok)
	}
	if _, ok := catalog.RecordStatus(999); ok {
		t.Fatal("unknown status lookup succeeded")
	}
}

func TestCatalogIsImmutableAndRejectsInvalidReplace(t *testing.T) {
	initial := DefaultSnapshot()
	catalog, err := NewCatalog(initial)
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}
	current := catalog.Current()
	current.Routes["injected"] = "/injected"
	delete(current.Routes, "auth.login")
	if _, ok := catalog.Current().Route("injected"); ok {
		t.Fatal("catalog state was mutated through Current")
	}
	if _, ok := catalog.Current().Route("auth.login"); !ok {
		t.Fatal("catalog route was deleted through Current")
	}

	invalid := DefaultSnapshot()
	invalid.Routes = map[string]string{"auth.login": "https://example.com/auth/login"}
	if err := catalog.Replace(invalid); err == nil {
		t.Fatal("Replace accepted an absolute route")
	}
	if _, ok := catalog.Current().Route("auth.login"); !ok {
		t.Fatal("failed Replace damaged the previous snapshot")
	}
}

func TestLookupLanguageByExtension(t *testing.T) {
	snapshot := DefaultSnapshot()
	snapshot.Languages = map[domain.LanguageID]domain.Language{
		12: {ID: 12, Type: "Cpp14", Name: "C++14", CanO2: true, FileExts: []string{"cpp", "cc"}},
		27: {ID: 27, Type: "Cpp20", Name: "C++20", CanO2: true, FileExts: []string{".CPP", ".Cc"}},
		99: {ID: 99, Type: "CppFuture", Name: "C++Future", Disabled: true, FileExts: []string{"cpp"}},
		7:  {ID: 7, Type: "Py3", Name: "Python 3", FileExts: []string{"py"}},
		5:  {ID: 5, Type: "Answer", Name: "Answer file", Disabled: true, FileExts: []string{"txt"}},
	}
	catalog, err := NewCatalog(snapshot)
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}

	if lang, ok := catalog.LookupLanguageByExtension("py"); !ok || lang.ID != 7 {
		t.Fatalf("LookupLanguageByExtension(py) = %+v ok=%v, want ID 7", lang, ok)
	}
	for _, ext := range []string{"cpp", ".cpp", "CPP", " .Cc "} {
		lang, ok := catalog.LookupLanguageByExtension(ext)
		if !ok || lang.ID != 27 {
			t.Fatalf("LookupLanguageByExtension(%q) = %+v ok=%v, want ID 27", ext, lang, ok)
		}
	}
	for _, ext := range []string{"", "   ", ".", "txt", "rs", "unknown"} {
		if lang, ok := catalog.LookupLanguageByExtension(ext); ok {
			t.Fatalf("LookupLanguageByExtension(%q) = %+v, want not found", ext, lang)
		}
	}

	got, ok := catalog.LookupLanguageByExtension("cpp")
	if !ok {
		t.Fatal("LookupLanguageByExtension(cpp) failed")
	}
	got.FileExts[0] = "mutated"
	again, ok := catalog.LookupLanguageByExtension("cpp")
	if !ok || again.FileExts[0] != ".CPP" {
		t.Fatalf("catalog extensions were mutated: %+v", again)
	}
}
