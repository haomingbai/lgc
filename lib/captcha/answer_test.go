package captcha

import (
	"errors"
	"strings"
	"testing"

	"github.com/haomingbai/lgc/lib/domain"
)

func TestNormalizeAnswer(t *testing.T) {
	cases := []struct {
		raw   string
		limit int
		want  string
	}{
		{raw: "  a1B2\n", limit: 32, want: "a1B2"},
		{raw: "  a 1 B 2 \n", limit: 4, want: "a1B2"},
		{raw: "abcd", limit: 32, want: "abcd"},
		{raw: "7mU1", limit: 32, want: "7mU1"},
		{raw: "汉字", limit: 32, want: "汉字"},
	}
	for _, testCase := range cases {
		answer, err := NormalizeAnswer(testCase.raw, testCase.limit)
		if err != nil {
			t.Fatalf("NormalizeAnswer(%q, %d) returned error: %v", testCase.raw, testCase.limit, err)
		}
		if answer != testCase.want {
			t.Fatalf("NormalizeAnswer(%q, %d) = %q, want %q", testCase.raw, testCase.limit, answer, testCase.want)
		}
	}
}

func TestNormalizeAnswerRejects(t *testing.T) {
	cases := map[string]struct {
		value string
		limit int
	}{
		"empty":      {"   ", 32},
		"multiline":  {"a1b2\nc3d4", 32},
		"control":    {"a1b2\x00", 32},
		"oversized":  {strings.Repeat("a", 33), 32},
		"inner tab":  {"a1\tb2", 32},
		"inner crlf": {"a1\r\nb2", 32},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := NormalizeAnswer(testCase.value, testCase.limit); err == nil {
				t.Fatal("answer was accepted")
			} else if !errors.Is(err, domain.ErrCaptchaRequired) {
				t.Fatalf("error = %v, want ErrCaptchaRequired", err)
			}
		})
	}
}

func TestNormalizeAnswerUsesDefaultBound(t *testing.T) {
	value := strings.Repeat("a", DefaultMaxAnswerBytes+1)
	if _, err := NormalizeAnswer(value, 0); err == nil {
		t.Fatal("oversized answer was accepted with the default bound")
	}
}
