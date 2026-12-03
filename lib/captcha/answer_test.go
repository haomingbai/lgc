package captcha

import (
	"errors"
	"strings"
	"testing"

	"github.com/haomingbai/lgc/lib/domain"
)

func TestNormalizeAnswer(t *testing.T) {
	answer, err := NormalizeAnswer("  a1B2\n", 32)
	if err != nil {
		t.Fatalf("NormalizeAnswer returned error: %v", err)
	}
	if answer != "a1B2" {
		t.Fatalf("answer = %q", answer)
	}

	valid := []string{"abcd", "7mU1", "汉字"}
	for _, value := range valid {
		if _, err := NormalizeAnswer(value, 32); err != nil {
			t.Fatalf("NormalizeAnswer(%q) returned error: %v", value, err)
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
