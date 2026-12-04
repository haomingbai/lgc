package multimodal

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/haomingbai/lgc/lib/captcha"
)

func (s *Solver) attempt(ctx context.Context, body []byte) (string, bool, error) {
	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		s.config.Endpoint,
		bytes.NewReader(body),
	)
	if err != nil {
		return "", false, errors.New("build model request")
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+s.config.APIKey)
	request.Header.Set("User-Agent", "lgc-captcha/1")

	response, err := s.client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return "", false, ctx.Err()
		}
		return "", true, errors.New("model request failed")
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxDiscardBytes))
		_ = response.Body.Close()
	}()

	if response.StatusCode != http.StatusOK {
		return "", transientStatus(response.StatusCode),
			fmt.Errorf("model endpoint returned status %d", response.StatusCode)
	}

	payload, exceeded, err := readBounded(response.Body, s.config.MaxResponseBytes)
	if err != nil {
		if ctx.Err() != nil {
			return "", false, ctx.Err()
		}
		return "", true, errors.New("model response read failed")
	}
	if exceeded {
		return "", false, errors.New("model response exceeds the configured bound")
	}

	var decoded chatResponse
	if err := json.Unmarshal(payload, &decoded); err != nil {
		return "", false, errors.New("model response is malformed")
	}
	if len(decoded.Choices) == 0 {
		return "", false, errors.New("model response contains no choices")
	}
	if len(decoded.Choices) > 1 {
		return "", false, errors.New("model response contains multiple choices")
	}

	answer, err := extractAnswer(decoded.Choices[0].Message.Content, s.config.MaxAnswerBytes)
	if err != nil {
		return "", false, err
	}
	return answer, false, nil
}

func (s *Solver) buildRequest(mediaType string, image []byte) ([]byte, error) {
	prompt := s.config.Prompt
	if strings.TrimSpace(prompt) == "" {
		prompt = defaultPrompt
	}
	dataURI := "data:" + mediaType + ";base64," + base64.StdEncoding.EncodeToString(image)
	request := chatRequest{
		Model: s.config.Model,
		Messages: []chatMessage{{
			Role: "user",
			Content: []chatContent{
				{Type: "text", Text: prompt},
				{Type: "image_url", ImageURL: &imageURL{URL: dataURI}},
			},
		}},
		MaxTokens:   s.config.MaxOutputTokens,
		Temperature: 0,
	}
	if s.config.DisableThinking {
		request.Thinking = &thinkingMode{Type: "disabled"}
	}
	if s.config.JSONResponse {
		request.ResponseFormat = &responseFormat{Type: "json_object"}
	}
	encoded, err := json.Marshal(request)
	if err != nil {
		return nil, errors.New("encode model request")
	}
	return encoded, nil
}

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

func contextCause(parent, run context.Context) error {
	if parent.Err() != nil {
		return parent.Err()
	}
	return run.Err()
}
