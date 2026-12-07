package captcha

import (
	"errors"
	"strings"
	"testing"

	"github.com/haomingbai/lgc/lib/domain"
)

func TestCoverageNormalizeAnswerRejectsInvalidUTF8(t *testing.T) {
	cases := map[string]string{
		"lone continuation": "ab\x80cd",
		"invalid lead byte": "ab\xffcd",
		"truncated rune":    "ab\xe6\xb1",
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			answer, err := NormalizeAnswer(value, DefaultMaxAnswerBytes)
			if err == nil {
				t.Fatalf("invalid UTF-8 %q was accepted as %q", value, answer)
			}
			if !errors.Is(err, domain.ErrCaptchaRequired) {
				t.Fatalf("error = %v, want ErrCaptchaRequired", err)
			}
			if !errors.Is(err, errInvalidUTF8) {
				t.Fatalf("error = %v, want errInvalidUTF8", err)
			}
		})
	}
}

func TestCoverageNormalizeAnswerStripsUnicodeSpace(t *testing.T) {
	cases := map[string]string{
		"plain space":       "a b",
		"non-breaking":      "a\u00a0b",
		"em space":          "a\u2003b",
		"ideographic space": "a\u3000b",
		"line separator":    "a\u2028b",
		"padded spaces":     "  a b c d  ",
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			answer, err := NormalizeAnswer(value, DefaultMaxAnswerBytes)
			if err != nil {
				t.Fatalf("NormalizeAnswer(%q) returned error: %v", value, err)
			}
			want := "ab"
			if name == "padded spaces" {
				want = "abcd"
			}
			if answer != want {
				t.Fatalf("answer = %q, want %q", answer, want)
			}
		})
	}
}

func TestCoverageNormalizeAnswerRejectsControlCharacters(t *testing.T) {
	cases := map[string]string{
		"nul":      "a\x00b",
		"delete":   "a\x7fb",
		"bell":     "a\ab",
		"escape":   "a\x1bb",
		"unit sep": "a\x1fb",
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			answer, err := NormalizeAnswer(value, DefaultMaxAnswerBytes)
			if err == nil {
				t.Fatalf("control-bearing answer %q was accepted as %q", value, answer)
			}
			if !errors.Is(err, domain.ErrCaptchaRequired) {
				t.Fatalf("error = %v, want ErrCaptchaRequired", err)
			}
			if !errors.Is(err, errControl) {
				t.Fatalf("error = %v, want errControl", err)
			}
		})
	}
}

func TestCoverageNormalizeAnswerTrimsSurroundingWhitespace(t *testing.T) {
	cases := map[string]struct {
		raw  string
		want string
	}{
		"mixed line terminators": {raw: " \n\ta1B2\r\n ", want: "a1B2"},
		"non-breaking space":     {raw: " abc ", want: "abc"},
		"ideographic space":      {raw: "　答案　", want: "答案"},
		"trailing newline only":  {raw: "abc\n", want: "abc"},
		"surrounding tabs":       {raw: "\t\tabc\t\t", want: "abc"},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			answer, err := NormalizeAnswer(testCase.raw, DefaultMaxAnswerBytes)
			if err != nil {
				t.Fatalf("NormalizeAnswer(%q): %v", testCase.raw, err)
			}
			if answer != testCase.want {
				t.Fatalf("answer = %q, want %q", answer, testCase.want)
			}
		})
	}
}

func TestCoverageNormalizeAnswerWhitespaceOnlyIsEmpty(t *testing.T) {
	for _, value := range []string{"", "   ", "\t\r\n", " ", "　"} {
		answer, err := NormalizeAnswer(value, DefaultMaxAnswerBytes)
		if err == nil {
			t.Fatalf("whitespace-only answer %q was accepted as %q", value, answer)
		}
		if !errors.Is(err, domain.ErrCaptchaRequired) || !errors.Is(err, errEmpty) {
			t.Fatalf("answer %q error = %v, want errEmpty", value, err)
		}
	}
}

func TestCoverageNormalizeAnswerRejectsCarriageReturn(t *testing.T) {
	for _, value := range []string{"a\rb", "a\r\nb", "a\nb"} {
		answer, err := NormalizeAnswer(value, DefaultMaxAnswerBytes)
		if err == nil {
			t.Fatalf("multiline answer %q was accepted as %q", value, answer)
		}
		if !errors.Is(err, errMultiline) {
			t.Fatalf("answer %q error = %v, want errMultiline", value, err)
		}
	}
}

func TestCoverageNormalizeAnswerBoundaries(t *testing.T) {
	cases := map[string]struct {
		value   string
		limit   int
		want    string
		wantErr bool
	}{
		"exact limit":                {value: "12345678", limit: 8, want: "12345678"},
		"one over limit":             {value: "123456789", limit: 8, wantErr: true},
		"default bound exact":        {value: strings.Repeat("a", DefaultMaxAnswerBytes), limit: 0, want: strings.Repeat("a", DefaultMaxAnswerBytes)},
		"default bound exceeded":     {value: strings.Repeat("a", DefaultMaxAnswerBytes+1), limit: 0, wantErr: true},
		"negative limit exact":       {value: strings.Repeat("a", DefaultMaxAnswerBytes), limit: -7, want: strings.Repeat("a", DefaultMaxAnswerBytes)},
		"negative limit exceed":      {value: strings.Repeat("a", DefaultMaxAnswerBytes+1), limit: -7, wantErr: true},
		"multibyte exact":            {value: "汉字", limit: 6, want: "汉字"},
		"multibyte over":             {value: "汉字", limit: 5, wantErr: true},
		"spaces stripped before len": {value: "  a b c d e  ", limit: 5, want: "abcde"},
		"stripped still exceeds len": {value: "  a b c d e f  ", limit: 5, wantErr: true},
		"surrounding spaces under":   {value: "  abcd  ", limit: 8, want: "abcd"},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			answer, err := NormalizeAnswer(testCase.value, testCase.limit)
			if testCase.wantErr {
				if err == nil {
					t.Fatalf("answer %q was accepted as %q", testCase.value, answer)
				}
				if !errors.Is(err, domain.ErrCaptchaRequired) || !errors.Is(err, errTooLong) {
					t.Fatalf("error = %v, want errTooLong", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizeAnswer(%q, %d): %v", testCase.value, testCase.limit, err)
			}
			if answer != testCase.want {
				t.Fatalf("answer = %q, want %q", answer, testCase.want)
			}
		})
	}
}

func TestCoverageNormalizeAnswerAllowsNonControlUnicode(t *testing.T) {
	cases := map[string]string{
		"zero width joiner": "a‍b",
		"emoji":             "😀",
		"punctuation":       "a-b_c",
		"mixed scripts":     "汉a字1",
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			answer, err := NormalizeAnswer(value, DefaultMaxAnswerBytes)
			if err != nil {
				t.Fatalf("NormalizeAnswer(%q): %v", value, err)
			}
			if answer != value {
				t.Fatalf("answer = %q, want %q", answer, value)
			}
		})
	}
}
