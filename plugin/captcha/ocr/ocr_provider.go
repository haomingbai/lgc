package ocr

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// OCRRequest holds the normalized image and recognition options for one OCR
// backend call.
type OCRRequest struct {
	MediaType string
	Image     []byte
	Purpose   string
}

// OCRProvider abstracts one remote OCR API backend so CAPTCHA orchestration
// (validation, retry/backoff, and answer normalization) stays decoupled from
// vendor wire formats.
type OCRProvider interface {
	Recognize(ctx context.Context, req OCRRequest) (rawText string, retryable bool, err error)
}

func newOCRProvider(config Config, client *http.Client) (OCRProvider, error) {
	switch config.API {
	case APIDeepSeek:
		return &deepseekOCRProvider{config: config, client: client}, nil
	default:
		return nil, fmt.Errorf("unsupported ocr api %q", config.API)
	}
}

type deepseekOCRProvider struct {
	config Config
	client *http.Client
}

func (p *deepseekOCRProvider) Recognize(
	ctx context.Context,
	req OCRRequest,
) (string, bool, error) {
	body, contentType, err := buildMultipartRequest(req.Purpose, req.MediaType, req.Image)
	if err != nil {
		return "", false, err
	}
	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		p.config.Endpoint,
		bytes.NewReader(body),
	)
	if err != nil {
		return "", false, errors.New("build ocr request")
	}
	request.Header.Set("Content-Type", contentType)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+p.config.APIKey)
	request.Header.Set("User-Agent", "lgc-captcha/1")

	response, err := p.client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return "", false, ctx.Err()
		}
		return "", true, errors.New("ocr request failed")
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxDiscardBytes))
		_ = response.Body.Close()
	}()

	if response.StatusCode != http.StatusOK {
		return "", transientStatus(response.StatusCode),
			fmt.Errorf("ocr endpoint returned status %d", response.StatusCode)
	}

	payload, exceeded, err := readBounded(response.Body, p.config.MaxResponseBytes)
	if err != nil {
		if ctx.Err() != nil {
			return "", false, ctx.Err()
		}
		return "", true, errors.New("ocr response read failed")
	}
	if exceeded {
		return "", false, errors.New("ocr response exceeds the configured bound")
	}

	text, err := decodeOCRText(payload)
	if err != nil {
		return "", false, err
	}
	return text, false, nil
}
