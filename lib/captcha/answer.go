// Package captcha contains the shared answer contract used by CAPTCHA
// providers and core workflows.
package captcha

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/haomingbai/lgc/lib/domain"
)

// DefaultMaxAnswerBytes bounds one answer produced by any solver.
const DefaultMaxAnswerBytes = 256

// NormalizeAnswer validates one solver answer and returns the canonical value
// that may be sent upstream.
//
// Answers are single-use and must be transcribed without changing non-space
// characters. Surrounding whitespace, line terminators, and internal space
// separators are removed before checking the byte bound. Empty, multiline,
// invalid UTF-8, control-bearing, or oversized answers are rejected.
func NormalizeAnswer(raw string, maxBytes int) (string, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxAnswerBytes
	}
	if !utf8.ValidString(raw) {
		return "", domain.Wrap(domain.ErrCaptchaRequired, "captcha answer", errInvalidUTF8)
	}

	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", domain.Wrap(domain.ErrCaptchaRequired, "captcha answer", errEmpty)
	}
	if strings.ContainsAny(trimmed, "\r\n") {
		return "", domain.Wrap(domain.ErrCaptchaRequired, "captcha answer", errMultiline)
	}

	var builder strings.Builder
	builder.Grow(len(trimmed))
	for _, r := range trimmed {
		if unicode.IsControl(r) {
			return "", domain.Wrap(domain.ErrCaptchaRequired, "captcha answer", errControl)
		}
		if unicode.IsSpace(r) {
			continue
		}
		builder.WriteRune(r)
	}

	answer := builder.String()
	if len(answer) > maxBytes {
		return "", domain.Wrap(domain.ErrCaptchaRequired, "captcha answer", errTooLong)
	}
	return answer, nil
}
