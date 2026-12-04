package submission

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/haomingbai/lgc/lib/domain"
)

func TestCoverageDecodeSubmissionRIDNumericVariants(t *testing.T) {
	cases := map[string]struct {
		body string
		want string
	}{
		"negative":       {body: `{"rid":-42}`, want: "-42"},
		"float":          {body: `{"rid":1.5}`, want: "1.5"},
		"exponent":       {body: `{"rid":1e3}`, want: "1e3"},
		"large integer":  {body: `{"rid":9007199254740993}`, want: "9007199254740993"},
		"padded numbers": {body: " \n\t{\"rid\" : 77 } \n", want: "77"},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			rid, err := decodeSubmissionRID([]byte(testCase.body))
			if err != nil {
				t.Fatalf("decodeSubmissionRID(%s): %v", testCase.body, err)
			}
			if rid != testCase.want {
				t.Fatalf("rid = %q, want %q", rid, testCase.want)
			}
		})
	}
}

func TestCoverageDecodeSubmissionRIDStringVariants(t *testing.T) {
	cases := map[string]struct {
		body string
		want string
	}{
		"alphanumeric":  {body: `{"rid":"abc123"}`, want: "abc123"},
		"padded":        {body: `{"rid":" 987 "}`, want: "987"},
		"unicode":       {body: `{"rid":"记录-1"}`, want: "记录-1"},
		"negative text": {body: `{"rid":"-5"}`, want: "-5"},
		"big digit text": {
			body: `{"rid":"9007199254740993"}`,
			want: "9007199254740993",
		},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			rid, err := decodeSubmissionRID([]byte(testCase.body))
			if err != nil {
				t.Fatalf("decodeSubmissionRID(%s): %v", testCase.body, err)
			}
			if rid != testCase.want {
				t.Fatalf("rid = %q, want %q", rid, testCase.want)
			}
		})
	}
}

func TestCoverageDecodeSubmissionRIDZeroForms(t *testing.T) {
	cases := map[string]string{
		"numeric zero":       `{"rid":0}`,
		"numeric float zero": `{"rid":0.0}`,
		"numeric neg zero":   `{"rid":-0}`,
		"string zero":        `{"rid":"0"}`,
		"string float zero":  `{"rid":"0.00"}`,
		"string neg zero":    `{"rid":"-0"}`,
		"string padded zero": `{"rid":"  0.0  "}`,
		"string all spaces":  `{"rid":"   "}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			rid, err := decodeSubmissionRID([]byte(body))
			if err == nil {
				t.Fatalf("rid %q was accepted, want a zero-identifier error", rid)
			}
			if !errors.Is(err, errZeroRID) {
				t.Fatalf("error = %v, want errZeroRID", err)
			}
		})
	}
}

func TestCoverageDecodeSubmissionRIDMissingAndMalformed(t *testing.T) {
	cases := map[string]struct {
		body     string
		sentinel error
	}{
		"empty object":    {body: `{}`, sentinel: errMissingRID},
		"null":            {body: `{"rid":null}`, sentinel: errZeroRID},
		"invalid json":    {body: `not json`, sentinel: nil},
		"trailing text":   {body: `{"rid":1} extra`, sentinel: nil},
		"boolean":         {body: `{"rid":true}`, sentinel: nil},
		"array":           {body: `{"rid":[1]}`, sentinel: nil},
		"object":          {body: `{"rid":{}}`, sentinel: nil},
		"non-object body": {body: `[1,2,3]`, sentinel: nil},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			rid, err := decodeSubmissionRID([]byte(testCase.body))
			if err == nil {
				t.Fatalf("body %q was accepted with rid %q", testCase.body, rid)
			}
			if testCase.sentinel != nil && !errors.Is(err, testCase.sentinel) {
				t.Fatalf("error = %v, want sentinel %v", err, testCase.sentinel)
			}
		})
	}
}

func TestCoverageDecodeOpaqueIdentifierMalformed(t *testing.T) {
	cases := map[string]string{
		"empty raw":      ``,
		"whitespace raw": " \n\t ",
		"unterminated":   `"abc`,
		"invalid escape": `"a\q"`,
		"bare boolean":   `true`,
		"bare array":     `[]`,
		"bare object":    `{}`,
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			value, err := decodeOpaqueIdentifier([]byte(raw))
			if err == nil {
				t.Fatalf("raw %q was accepted as %q", raw, value)
			}
		})
	}

	if _, err := decodeOpaqueIdentifier([]byte(`"abc`)); err == nil ||
		!strings.Contains(err.Error(), "decode rid") {
		t.Fatalf("malformed string error = %v, want decode rid context", err)
	}
	if _, err := decodeOpaqueIdentifier([]byte(`true`)); err == nil ||
		!strings.Contains(err.Error(), "decode rid") {
		t.Fatalf("boolean error = %v, want decode rid context", err)
	}
}

func TestCoverageIsZeroIdentifier(t *testing.T) {
	cases := map[string]bool{
		"":        true,
		"   ":     true,
		"0":       true,
		"0.0":     true,
		"-0":      true,
		"+0":      true,
		"00":      true,
		"1":       false,
		"-1":      false,
		"1e-3":    false,
		"abc":     false,
		"NaN":     false,
		"+Inf":    false,
		"9007199": false,
	}
	for value, want := range cases {
		if got := isZeroIdentifier(value); got != want {
			t.Fatalf("isZeroIdentifier(%q) = %v, want %v", value, got, want)
		}
	}
}

func TestCoverageWrapPreparationError(t *testing.T) {
	unauthorized := domain.Wrap(
		domain.ErrUnauthenticated, "inner", errors.New("cookie expired"),
	)
	wrapped := wrapPreparationError(unauthorized)
	if !errors.Is(wrapped, domain.ErrUnauthenticated) {
		t.Fatalf("error = %v, want ErrUnauthenticated", wrapped)
	}
	if !strings.Contains(wrapped.Error(), "prepare submission") {
		t.Fatalf("error = %v, want prepare submission context", wrapped)
	}

	cause := errors.New("network down")
	generic := wrapPreparationError(cause)
	if errors.Is(generic, domain.ErrUnauthenticated) {
		t.Fatalf("generic error was categorized as unauthenticated: %v", generic)
	}
	if !errors.Is(generic, cause) {
		t.Fatalf("error = %v, want wrapped cause", generic)
	}
	if generic.Error() != "prepare submission: network down" {
		t.Fatalf("error = %q", generic)
	}
}

func TestCoverageSubmissionRejected(t *testing.T) {
	for _, status := range []int{
		http.StatusBadRequest,
		http.StatusForbidden,
		http.StatusConflict,
		http.StatusTooManyRequests,
	} {
		err := submissionRejected(status)
		if !errors.Is(err, domain.ErrSubmissionRejected) {
			t.Fatalf("status %d error = %v, want ErrSubmissionRejected", status, err)
		}
		if !strings.Contains(err.Error(), "submit problem") {
			t.Fatalf("status %d error = %v, want submit context", status, err)
		}
	}
}

func TestCoverageHasInvalidCaptchaSignalVariants(t *testing.T) {
	cases := map[string]struct {
		body string
		want bool
	}{
		"verified":      {body: `{"errorType":"Luogu\\Exception\\Request\\InvalidCaptchaException"}`, want: true},
		"embedded":      {body: `{"errorType":"prefixInvalidCaptchaExceptionsuffix"}`, want: true},
		"other":         {body: `{"errorType":"OtherException"}`, want: false},
		"missing field": {body: `{"message":"nope"}`, want: false},
		"numeric field": {body: `{"errorType":123}`, want: false},
		"null field":    {body: `{"errorType":null}`, want: false},
		"invalid json":  {body: `{"errorType":`, want: false},
		"empty body":    {body: ``, want: false},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			if got := hasInvalidCaptchaSignal([]byte(testCase.body)); got != testCase.want {
				t.Fatalf("hasInvalidCaptchaSignal(%q) = %v, want %v", testCase.body, got, testCase.want)
			}
		})
	}
}
