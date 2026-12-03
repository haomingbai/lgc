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
// Answers are single-use and must be transcribed exactly. Surrounding
// whitespace and line terminators are removed; internal characters are never
// changed. Empty, multiline, control-bearing, oversized, or whitespace-bearing
// answers are rejected.
func NormalizeAnswer(raw string, maxBytes int) (string, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxAnswerBytes
	}
	if len(raw) > maxBytes {
		return "", domain.Wrap(domain.ErrCaptchaRequired, "captcha answer", errTooLong)
	}

	answer := strings.TrimSpace(raw)
	if answer == "" {
		return "", domain.Wrap(domain.ErrCaptchaRequired, "captcha answer", errEmpty)
	}
	if !utf8.ValidString(answer) {
		return "", domain.Wrap(domain.ErrCaptchaRequired, "captcha answer", errInvalidUTF8)
	}
	if strings.ContainsAny(answer, "\r\n") {
		return "", domain.Wrap(domain.ErrCaptchaRequired, "captcha answer", errMultiline)
	}
	for _, r := range answer {
		if unicode.IsControl(r) {
			return "", domain.Wrap(domain.ErrCaptchaRequired, "captcha answer", errControl)
		}
		if unicode.IsSpace(r) {
			return "", domain.Wrap(domain.ErrCaptchaRequired, "captcha answer", errInnerSpace)
		}
	}
	if len(answer) > maxBytes {
		return "", domain.Wrap(domain.ErrCaptchaRequired, "captcha answer", errTooLong)
	}
	return answer, nil
}
