package multimodal

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

const anthropicAPIVersion = "2023-06-01"

// ImageRequest holds the normalized prompt and image payload for one model call.
type ImageRequest struct {
	Prompt    string
	MediaType string
	Image     []byte
}

// ModelProvider abstracts one remote multimodal model API protocol so OCR
// orchestration (validation, retries, answer extraction) stays decoupled from
// vendor wire formats.
type ModelProvider interface {
	Recognize(ctx context.Context, req ImageRequest) (rawText string, retryable bool, err error)
}

func newModelProvider(config Config, client *http.Client) (ModelProvider, error) {
	switch config.API {
	case APIChatCompletions:
		return &chatCompletionsProvider{config: config, client: client}, nil
	case APIResponses:
		return &responsesProvider{config: config, client: client}, nil
	case APIAnthropics:
		return &anthropicsProvider{config: config, client: client}, nil
	default:
		return nil, fmt.Errorf("unsupported multimodal api %q", config.API)
	}
}

type chatCompletionsProvider struct {
	config Config
	client *http.Client
}

func (p *chatCompletionsProvider) Recognize(
	ctx context.Context,
	req ImageRequest,
) (string, bool, error) {
	dataURI := buildDataURI(req.MediaType, req.Image)
	payload := chatRequest{
		Model: p.config.Model,
		Messages: []chatMessage{{
			Role: "user",
			Content: []chatContent{
				{Type: "text", Text: req.Prompt},
				{Type: "image_url", ImageURL: &imageURL{URL: dataURI}},
			},
		}},
		MaxTokens:   p.config.MaxOutputTokens,
		Temperature: 0,
	}
	if p.config.DisableThinking {
		payload.Thinking = &thinkingMode{Type: "disabled"}
	}
	if p.config.JSONResponse {
		payload.ResponseFormat = &responseFormat{Type: "json_object"}
	}
	headers := map[string]string{
		"Authorization": "Bearer " + p.config.APIKey,
	}
	body, retryable, err := postJSONRequest(
		ctx,
		p.client,
		p.config.Endpoint,
		headers,
		payload,
		p.config.MaxResponseBytes,
	)
	if err != nil {
		return "", retryable, err
	}
	text, err := decodeChatResponse(body)
	return text, false, err
}

func decodeChatResponse(payload []byte) (string, error) {
	var decoded chatResponse
	if err := json.Unmarshal(payload, &decoded); err != nil {
		return "", errors.New("model response is malformed")
	}
	if len(decoded.Choices) == 0 {
		return "", errors.New("model response contains no choices")
	}
	if len(decoded.Choices) > 1 {
		return "", errors.New("model response contains multiple choices")
	}
	return decoded.Choices[0].Message.Content, nil
}

type responsesProvider struct {
	config Config
	client *http.Client
}

func (p *responsesProvider) Recognize(
	ctx context.Context,
	req ImageRequest,
) (string, bool, error) {
	dataURI := buildDataURI(req.MediaType, req.Image)
	payload := responsesRequest{
		Model: p.config.Model,
		Input: []responsesInput{{
			Role: "user",
			Content: []responsesContent{
				{Type: "input_text", Text: req.Prompt},
				{Type: "input_image", ImageURL: dataURI},
			},
		}},
		MaxOutputTokens: p.config.MaxOutputTokens,
		Temperature:     0,
	}
	if p.config.DisableThinking {
		payload.Reasoning = &responsesReasoning{Effort: "none"}
	}
	if p.config.JSONResponse {
		payload.Text = &responsesTextConfig{Format: responseFormat{Type: "json_object"}}
	}
	headers := map[string]string{
		"Authorization": "Bearer " + p.config.APIKey,
	}
	body, retryable, err := postJSONRequest(
		ctx,
		p.client,
		p.config.Endpoint,
		headers,
		payload,
		p.config.MaxResponseBytes,
	)
	if err != nil {
		return "", retryable, err
	}
	text, err := decodeResponsesResponse(body)
	return text, false, err
}

func decodeResponsesResponse(payload []byte) (string, error) {
	var decoded responsesResponse
	if err := json.Unmarshal(payload, &decoded); err != nil {
		return "", errors.New("model response is malformed")
	}
	var builder strings.Builder
	for _, item := range decoded.Output {
		if item.Type != "" && item.Type != "message" {
			continue
		}
		for _, part := range item.Content {
			if part.Type == "" || part.Type == "output_text" || part.Type == "text" {
				builder.WriteString(part.Text)
			}
		}
	}
	if text := builder.String(); strings.TrimSpace(text) != "" {
		return text, nil
	}
	if strings.TrimSpace(decoded.OutputText) != "" {
		return decoded.OutputText, nil
	}
	return "", errors.New("model response contains no output text")
}

type anthropicsProvider struct {
	config Config
	client *http.Client
}

func (p *anthropicsProvider) Recognize(
	ctx context.Context,
	req ImageRequest,
) (string, bool, error) {
	encodedImage := base64.StdEncoding.EncodeToString(req.Image)
	payload := anthropicRequest{
		Model: p.config.Model,
		Messages: []anthropicMessage{{
			Role: "user",
			Content: []anthropicContent{
				{
					Type: "image",
					Source: &anthropicImageSource{
						Type:      "base64",
						MediaType: req.MediaType,
						Data:      encodedImage,
					},
				},
				{Type: "text", Text: req.Prompt},
			},
		}},
		MaxTokens:   p.config.MaxOutputTokens,
		Temperature: 0,
	}
	if p.config.DisableThinking {
		payload.Thinking = &thinkingMode{Type: "disabled"}
	}
	headers := map[string]string{
		"x-api-key":         p.config.APIKey,
		"anthropic-version": anthropicAPIVersion,
	}
	body, retryable, err := postJSONRequest(
		ctx,
		p.client,
		p.config.Endpoint,
		headers,
		payload,
		p.config.MaxResponseBytes,
	)
	if err != nil {
		return "", retryable, err
	}
	text, err := decodeAnthropicResponse(body)
	return text, false, err
}

func decodeAnthropicResponse(payload []byte) (string, error) {
	var decoded anthropicResponse
	if err := json.Unmarshal(payload, &decoded); err != nil {
		return "", errors.New("model response is malformed")
	}
	var builder strings.Builder
	for _, block := range decoded.Content {
		if block.Type == "text" {
			builder.WriteString(block.Text)
		}
	}
	text := builder.String()
	if strings.TrimSpace(text) == "" {
		return "", errors.New("model response contains no text content")
	}
	return text, nil
}

func buildDataURI(mediaType string, image []byte) string {
	return "data:" + mediaType + ";base64," + base64.StdEncoding.EncodeToString(image)
}

func postJSONRequest(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	headers map[string]string,
	requestPayload any,
	maxResponseBytes int64,
) ([]byte, bool, error) {
	encoded, err := json.Marshal(requestPayload)
	if err != nil {
		return nil, false, errors.New("encode model request")
	}
	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		endpoint,
		bytes.NewReader(encoded),
	)
	if err != nil {
		return nil, false, errors.New("build model request")
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "lgc-captcha/1")
	for key, value := range headers {
		request.Header.Set(key, value)
	}

	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
		return nil, true, errors.New("model request failed")
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxDiscardBytes))
		_ = response.Body.Close()
	}()

	if response.StatusCode != http.StatusOK {
		return nil, transientStatus(response.StatusCode),
			fmt.Errorf("model endpoint returned status %d", response.StatusCode)
	}

	payload, exceeded, err := readBounded(response.Body, maxResponseBytes)
	if err != nil {
		if ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
		return nil, true, errors.New("model response read failed")
	}
	if exceeded {
		return nil, false, errors.New("model response exceeds the configured bound")
	}
	return payload, false, nil
}
