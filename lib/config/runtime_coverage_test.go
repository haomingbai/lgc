package config

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/haomingbai/lgc/lib/domain"
)

func configCoverageDocument(sections ...string) string {
	parts := append([]string{`"route":{"home":"/home"}`}, sections...)
	return "{" + strings.Join(parts, ",") + "}"
}

func TestCoverageParseRuntimeConfigMinimalDocument(t *testing.T) {
	observed := time.Unix(1700000000, 0)
	snapshot, err := ParseRuntimeConfig(
		[]byte(`{"route":{"home":"/home"},"unrelated":{"ignored":true}}`),
		observed,
	)
	if err != nil {
		t.Fatalf("ParseRuntimeConfig: %v", err)
	}
	if snapshot.Source != SnapshotRuntime {
		t.Fatalf("source = %q, want %q", snapshot.Source, SnapshotRuntime)
	}
	if !snapshot.ObservedAt.Equal(observed) {
		t.Fatalf("observedAt = %v, want %v", snapshot.ObservedAt, observed)
	}
	if snapshot.Languages == nil || len(snapshot.Languages) != 0 {
		t.Fatalf("languages = %v, want an empty non-nil map", snapshot.Languages)
	}
	if snapshot.Statuses == nil || len(snapshot.Statuses) != 0 {
		t.Fatalf("statuses = %v, want an empty non-nil map", snapshot.Statuses)
	}
	if route, ok := snapshot.Route("home"); !ok || route != "/home" {
		t.Fatalf("home route = %q ok=%v", route, ok)
	}
}

func TestCoverageParseRuntimeConfigOptionalMetadata(t *testing.T) {
	body := `{
	  "route": {"home": "/home", "optional": ""},
	  "CodeLanguage": {
	    "1": {"id": 1, "type": "Cpp", "name": "C++", "disabled": true, "canO2": false, "fileExt": null},
	    "2": {"id": 2, "type": "Py", "name": "Python", "fileExt": []},
	    "3": {"id": 3, "type": "Text", "name": "Plain text", "fileExt": "txt"}
	  },
	  "RecordStatus": {
	    "-1": {"id": -1, "type": "Unshown", "name": "Unshown", "shortName": "U"},
	    "0": {"id": 0, "type": "Waiting", "name": "Waiting"},
	    "1": {"id": 1, "type": "Judging", "name": "Judging"},
	    "12": {"id": 12, "type": "Accepted", "name": "Accepted", "shortName": "AC"}
	  }
	}`
	snapshot, err := ParseRuntimeConfig([]byte(body), time.Unix(1700000000, 0))
	if err != nil {
		t.Fatalf("ParseRuntimeConfig: %v", err)
	}
	if _, ok := snapshot.Route("optional"); ok {
		t.Fatal("empty route value reported as available")
	}
	disabled, ok := snapshot.Languages[1]
	if !ok || !disabled.Disabled || disabled.CanO2 {
		t.Fatalf("disabled language = %+v ok=%v", disabled, ok)
	}
	if disabled.FileExts != nil {
		t.Fatalf("null extensions = %v, want nil", disabled.FileExts)
	}
	if extensions := snapshot.Languages[2].FileExts; len(extensions) != 0 {
		t.Fatalf("empty extensions = %v, want none", extensions)
	}
	if extensions := snapshot.Languages[3].FileExts; len(extensions) != 1 || extensions[0] != "txt" {
		t.Fatalf("single extension = %v, want [txt]", extensions)
	}
	terminal := map[int]bool{-1: true, 0: false, 1: false, 12: true}
	for id, want := range terminal {
		status, ok := snapshot.Statuses[id]
		if !ok {
			t.Fatalf("status %d missing", id)
		}
		if status.Terminal != want {
			t.Fatalf("status %d terminal = %v, want %v", id, status.Terminal, want)
		}
	}
	if snapshot.Statuses[12].Short != "AC" {
		t.Fatalf("status 12 short = %q, want AC", snapshot.Statuses[12].Short)
	}
}

func TestCoverageParseRuntimeConfigRejectsInvalidDocuments(t *testing.T) {
	longExtension := strings.Repeat("a", 33)
	cases := []struct {
		name string
		body string
	}{
		{name: "invalid JSON", body: "{"},
		{name: "empty document", body: ""},
		{name: "missing route table", body: `{}`},
		{name: "empty route table", body: `{"route":{}}`},
		{name: "origin route", body: `{"route":{"home":"https://example.com/x"}}`},
		{name: "protocol-relative route", body: `{"route":{"home":"//example.com/x"}}`},
		{name: "relative route", body: `{"route":{"home":"relative"}}`},
		{name: "backslash route", body: `{"route":{"home":"/a\\b"}}`},
		{name: "control character route", body: `{"route":{"home":"/a\u007fb"}}`},
		{name: "invalid URL escape route", body: `{"route":{"home":"/%zz"}}`},
		{name: "blank route name", body: `{"route":{" ":"/home"}}`},
		{
			name: "non-numeric language key",
			body: configCoverageDocument(`"CodeLanguage":{"cpp":{"id":27,"name":"C++"}}`),
		},
		{
			name: "missing language id",
			body: configCoverageDocument(`"CodeLanguage":{"27":{"name":"C++"}}`),
		},
		{
			name: "language id mismatch",
			body: configCoverageDocument(`"CodeLanguage":{"27":{"id":28,"name":"C++"}}`),
		},
		{
			name: "blank language name",
			body: configCoverageDocument(`"CodeLanguage":{"27":{"id":27,"name":"   "}}`),
		},
		{
			name: "duplicate language id",
			body: configCoverageDocument(
				`"CodeLanguage":{"27":{"id":27,"name":"C++"},"027":{"id":27,"name":"C++ alternate"}}`,
			),
		},
		{
			name: "invalid extension in array",
			body: configCoverageDocument(
				`"CodeLanguage":{"27":{"id":27,"name":"C++","fileExt":["cpp","bad/ext"]}}`,
			),
		},
		{
			name: "empty extension string",
			body: configCoverageDocument(
				`"CodeLanguage":{"27":{"id":27,"name":"C++","fileExt":""}}`,
			),
		},
		{
			name: "long extension",
			body: configCoverageDocument(
				`"CodeLanguage":{"27":{"id":27,"name":"C++","fileExt":"` + longExtension + `"}}`,
			),
		},
		{
			name: "control character extension",
			body: configCoverageDocument(
				`"CodeLanguage":{"27":{"id":27,"name":"C++","fileExt":"a\u0001b"}}`,
			),
		},
		{
			name: "non-ASCII extension",
			body: configCoverageDocument(
				`"CodeLanguage":{"27":{"id":27,"name":"C++","fileExt":"café"}}`,
			),
		},
		{
			name: "numeric extension",
			body: configCoverageDocument(
				`"CodeLanguage":{"27":{"id":27,"name":"C++","fileExt":27}}`,
			),
		},
		{
			name: "object extension",
			body: configCoverageDocument(
				`"CodeLanguage":{"27":{"id":27,"name":"C++","fileExt":{"cpp":true}}}`,
			),
		},
		{
			name: "ambiguous language name",
			body: configCoverageDocument(
				`"CodeLanguage":{"1":{"id":1,"name":"Same"},"2":{"id":2,"name":"same"}}`,
			),
		},
		{
			name: "non-numeric status key",
			body: configCoverageDocument(`"RecordStatus":{"done":{"id":12,"name":"Accepted"}}`),
		},
		{
			name: "missing status id",
			body: configCoverageDocument(`"RecordStatus":{"0":{"name":"Waiting"}}`),
		},
		{
			name: "status id mismatch",
			body: configCoverageDocument(`"RecordStatus":{"0":{"id":1,"name":"Waiting"}}`),
		},
		{
			name: "blank status name",
			body: configCoverageDocument(`"RecordStatus":{"0":{"id":0,"name":" "}}`),
		},
		{
			name: "duplicate status id",
			body: configCoverageDocument(
				`"RecordStatus":{"0":{"id":0,"name":"Waiting"},"00":{"id":0,"name":"Waiting alternate"}}`,
			),
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := ParseRuntimeConfig([]byte(testCase.body), time.Time{})
			if err == nil {
				t.Fatalf("ParseRuntimeConfig(%q) unexpectedly succeeded", testCase.body)
			}
			if !errors.Is(err, domain.ErrMalformedUpstream) {
				t.Fatalf("error category = %v, want ErrMalformedUpstream", err)
			}
			var domainError *domain.Error
			if !errors.As(err, &domainError) {
				t.Fatalf("error %T is not a *domain.Error", err)
			}
			if domainError.Operation != "parse runtime config" {
				t.Fatalf("operation = %q, want %q", domainError.Operation, "parse runtime config")
			}
		})
	}
}
