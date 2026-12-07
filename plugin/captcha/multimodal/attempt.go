package multimodal

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/haomingbai/lgc/lib/captcha"
)

func extractAnswer(raw string, maxAnswerBytes int) (string, error) {
	content := strings.TrimSpace(raw)
	if content == "" {
		return "", errors.New("model response is empty")
	}

	// Prefer the explicit answer field the prompt asks for. Models occasionally
	// wrap the object in prose or append a closing fence, so decode the first
	// JSON object that carries an "answer" field and ignore only trailing
	// non-JSON decoration.
	for offset := 0; offset < len(content); offset++ {
		if content[offset] != '{' {
			continue
		}
		var parsed struct {
			Answer string `json:"answer"`
		}
		decoder := json.NewDecoder(strings.NewReader(content[offset:]))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&parsed); err != nil {
			continue
		}
		if strings.TrimSpace(parsed.Answer) == "" {
			continue
		}
		return captcha.NormalizeAnswer(parsed.Answer, maxAnswerBytes)
	}

	// A small number of compatible endpoints return the transcription as one
	// clean line. Accept that form only when it contains no structural
	// characters that would indicate prose or a partial object.
	if strings.ContainsAny(content, "{}\"[]`") {
		return "", errors.New("model response does not contain a usable answer object")
	}
	lines := 0
	for _, line := range strings.Split(content, "\n") {
		if strings.TrimSpace(line) != "" {
			lines++
		}
	}
	if lines != 1 {
		return "", errors.New("model response contains multiple lines")
	}
	if strings.IndexFunc(content, unicode.IsSpace) >= 0 {
		return "", errors.New("model response does not contain a usable answer object")
	}
	return captcha.NormalizeAnswer(content, maxAnswerBytes)
}

func imageMediaType(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("challenge media type is missing")
	}
	parsed, _, err := mime.ParseMediaType(raw)
	if err != nil {
		return "", errors.New("challenge media type is invalid")
	}
	if !strings.HasPrefix(parsed, "image/") {
		return "", errors.New("challenge is not an image")
	}
	return parsed, nil
}

func readBounded(reader io.Reader, limit int64) ([]byte, bool, error) {
	payload, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(payload)) > limit {
		return nil, true, nil
	}
	return payload, false, nil
}

func transientStatus(code int) bool {
	switch code {
	case http.StatusTooManyRequests,
		http.StatusInternalServerError,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

func waitBackoff(ctx context.Context, attempt int) error {
	delay := backoffBase << (attempt - 1)
	if delay > backoffCap || delay <= 0 {
		delay = backoffCap
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
