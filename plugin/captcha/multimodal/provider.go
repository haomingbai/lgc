// Package multimodal provides the multimodal-model CAPTCHA solver.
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
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/haomingbai/lgc/lib/captcha"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

const (
	// ProviderID is the stable configuration identifier for this provider.
	ProviderID = "lgc.captcha.multimodal"
	// APIVersion is the extension API version implemented by this provider.
	APIVersion = 1

	defaultPrompt          = `Transcribe the characters shown in this CAPTCHA image exactly. Reply with only a JSON object of the form {"answer":"<text>"} and nothing else.`
	defaultResponseBytes   = int64(64 << 10)
	defaultAnswerBytes     = captcha.DefaultMaxAnswerBytes
	defaultOutputTokens    = 128
	maxResponseBytesLimit  = 64 << 20
	maxAnswerBytesLimit    = 1 << 20
	maxOutputTokensLimit   = 4096
	maxTransportRetriesCap = 10
	maxChallengeImageBytes = 8 << 20
	maxDiscardBytes        = int64(4 << 10)
	backoffBase            = 200 * time.Millisecond
	backoffCap             = 2 * time.Second
)

// Config contains the multimodal CAPTCHA provider settings.
type Config struct {
	Endpoint            string        `json:"endpoint"`
	Model               string        `json:"model"`
	APIKeyRef           string        `json:"api_key_ref"`
	APIKey              string        `json:"api_key,omitempty"` // resolved transiently by cmd
	Timeout             time.Duration `json:"timeout"`
	MaxResponseBytes    int64         `json:"max_response_bytes"`
	MaxAnswerBytes      int           `json:"max_answer_bytes"`
	MaxOutputTokens     int           `json:"max_output_tokens"`
	MaxTransportRetries int           `json:"max_transport_retries"`
	DisableThinking     bool          `json:"disable_thinking"`
	JSONResponse        bool          `json:"json_response"`
	Prompt              string        `json:"prompt"`
}

// Provider registers the multimodal CAPTCHA solver.
type Provider struct{}

// NewProvider creates the bundled provider entry point.
func NewProvider() *Provider {
	return &Provider{}
}

// Descriptor returns the provider compatibility identity.
func (*Provider) Descriptor() port.Descriptor {
	return port.Descriptor{
		ID:         ProviderID,
		Version:    "0.0.0",
		APIVersion: APIVersion,
		Kind:       port.ProviderCaptcha,
	}
}

// Register registers the provider's typed factory.
func (p *Provider) Register(ctx context.Context, registrar port.Registrar) error {
	const operation = "register " + ProviderID
	if registrar == nil {
		return domain.Wrap(domain.ErrPlugin, operation, errors.New("registrar is nil"))
	}
	if err := contextError(ctx); err != nil {
		return domain.Wrap(domain.ErrPlugin, operation, err)
	}
	return registrar.RegisterCaptcha(p.Descriptor(), NewSolver)
}

// NewSolver opens one configured multimodal solver.
func NewSolver(
	ctx context.Context,
	providerConfig port.ProviderConfig,
) (port.CaptchaSolver, error) {
	const operation = "captcha multimodal open"
	if err := contextError(ctx); err != nil {
		return nil, domain.Wrap(domain.ErrPlugin, operation, err)
	}
	config, err := decodeConfig(providerConfig)
	if err != nil {
		return nil, domain.Wrap(domain.ErrPlugin, operation, err)
	}
	key, err := resolveAPIKey(config)
	if err != nil {
		return nil, domain.Wrap(domain.ErrPlugin, operation, err)
	}
	config.APIKey = key

	transport := http.DefaultTransport.(*http.Transport).Clone()
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return &Solver{config: config, client: client}, nil
}

// Solver implements the multimodal CAPTCHA capability.
type Solver struct {
	config Config
	client *http.Client
}

// Solve sends one fetched challenge to the configured model endpoint.
func (s *Solver) Solve(
	ctx context.Context,
	challenge domain.CaptchaChallenge,
) (string, error) {
	const operation = "captcha multimodal solve"
	if ctx == nil {
		ctx = context.Background()
	}
	if len(challenge.Image) == 0 {
		return "", domain.Wrap(
			domain.ErrCaptchaRequired,
			operation,
			errors.New("challenge image is empty"),
		)
	}
	if len(challenge.Image) > maxChallengeImageBytes {
		return "", domain.Wrap(
			domain.ErrCaptchaRequired,
			operation,
			errors.New("challenge image exceeds the supported bound"),
		)
	}
	mediaType, err := imageMediaType(challenge.MediaType)
	if err != nil {
		return "", domain.Wrap(domain.ErrCaptchaRequired, operation, err)
	}
	body, err := s.buildRequest(mediaType, challenge.Image)
	if err != nil {
		return "", domain.Wrap(domain.ErrCaptchaRequired, operation, err)
	}

	runCtx, cancel := context.WithTimeout(ctx, s.config.Timeout)
	defer cancel()

	totalAttempts := s.config.MaxTransportRetries + 1
	var lastErr error
	for attempt := 0; attempt < totalAttempts; attempt++ {
		if attempt > 0 {
			if err := waitBackoff(runCtx, attempt); err != nil {
				return "", domain.Wrap(domain.ErrCaptchaRequired, operation, contextCause(ctx, runCtx))
			}
		}
		answer, retryable, err := s.attempt(runCtx, body)
		if err == nil {
			return answer, nil
		}
		lastErr = err
		if runCtx.Err() != nil {
			return "", domain.Wrap(domain.ErrCaptchaRequired, operation, contextCause(ctx, runCtx))
		}
		if !retryable {
			return "", domain.Wrap(domain.ErrCaptchaRequired, operation, err)
		}
	}
	return "", domain.Wrap(
		domain.ErrCaptchaRequired,
		operation,
		fmt.Errorf("%w after %d attempt(s)", lastErr, totalAttempts),
	)
}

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

func resolveAPIKey(config Config) (string, error) {
	if strings.TrimSpace(config.APIKey) != "" {
		return config.APIKey, nil
	}
	reference := strings.TrimSpace(config.APIKeyRef)
	if reference == "" {
		return "", errors.New("api_key_ref is required when api_key is not provided")
	}
	const scheme = "env:"
	if !strings.HasPrefix(reference, scheme) {
		return "", errors.New("api_key_ref must use the env:NAME form")
	}
	name := strings.TrimPrefix(reference, scheme)
	if name == "" || strings.ContainsAny(name, "=\x00 \t\r\n") {
		return "", errors.New("api_key_ref must name a valid environment variable")
	}
	value, present := os.LookupEnv(name)
	if !present {
		return "", fmt.Errorf("environment variable %s is not set", name)
	}
	if strings.TrimSpace(value) == "" {
		return "", fmt.Errorf("environment variable %s is empty", name)
	}
	return value, nil
}

type durationConfig struct {
	time.Duration
}

func (d *durationConfig) UnmarshalJSON(data []byte) error {
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return errors.New(`duration must be a string such as "60s"`)
	}
	parsed, err := time.ParseDuration(text)
	if err != nil {
		return fmt.Errorf("invalid duration: %w", err)
	}
	d.Duration = parsed
	return nil
}

func decodeConfig(providerConfig port.ProviderConfig) (Config, error) {
	var wire struct {
		Endpoint            string         `json:"endpoint"`
		Model               string         `json:"model"`
		APIKeyRef           string         `json:"api_key_ref"`
		APIKey              string         `json:"api_key"`
		Timeout             durationConfig `json:"timeout"`
		MaxResponseBytes    *int64         `json:"max_response_bytes"`
		MaxAnswerBytes      *int           `json:"max_answer_bytes"`
		MaxOutputTokens     *int           `json:"max_output_tokens"`
		MaxTransportRetries *int           `json:"max_transport_retries"`
		DisableThinking     *bool          `json:"disable_thinking"`
		JSONResponse        *bool          `json:"json_response"`
		Prompt              string         `json:"prompt"`
	}
	if len(providerConfig) > 0 {
		raw, err := json.Marshal(providerConfig)
		if err != nil {
			return Config{}, fmt.Errorf("encode provider configuration: %w", err)
		}
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&wire); err != nil {
			return Config{}, fmt.Errorf("decode provider configuration: %w", err)
		}
	}

	config := Config{
		Endpoint:        wire.Endpoint,
		Model:           strings.TrimSpace(wire.Model),
		APIKeyRef:       wire.APIKeyRef,
		APIKey:          wire.APIKey,
		Timeout:         wire.Timeout.Duration,
		DisableThinking: true,
		JSONResponse:    true,
		Prompt:          wire.Prompt,
	}
	if wire.DisableThinking != nil {
		config.DisableThinking = *wire.DisableThinking
	}
	if wire.JSONResponse != nil {
		config.JSONResponse = *wire.JSONResponse
	}
	if strings.TrimSpace(config.Endpoint) == "" {
		return Config{}, errors.New("endpoint is required")
	}
	if err := validateEndpoint(config.Endpoint); err != nil {
		return Config{}, err
	}
	if config.Model == "" {
		return Config{}, errors.New("model is required")
	}
	if config.Timeout <= 0 {
		return Config{}, errors.New("timeout must be a positive duration")
	}

	config.MaxResponseBytes = defaultResponseBytes
	if wire.MaxResponseBytes != nil {
		if *wire.MaxResponseBytes <= 0 {
			return Config{}, errors.New("max_response_bytes must be positive")
		}
		if *wire.MaxResponseBytes > maxResponseBytesLimit {
			return Config{}, errors.New("max_response_bytes is unreasonably large")
		}
		config.MaxResponseBytes = *wire.MaxResponseBytes
	}
	config.MaxAnswerBytes = defaultAnswerBytes
	if wire.MaxAnswerBytes != nil {
		if *wire.MaxAnswerBytes <= 0 {
			return Config{}, errors.New("max_answer_bytes must be positive")
		}
		if *wire.MaxAnswerBytes > maxAnswerBytesLimit {
			return Config{}, errors.New("max_answer_bytes is unreasonably large")
		}
		config.MaxAnswerBytes = *wire.MaxAnswerBytes
	}
	config.MaxOutputTokens = defaultOutputTokens
	if wire.MaxOutputTokens != nil {
		if *wire.MaxOutputTokens <= 0 {
			return Config{}, errors.New("max_output_tokens must be positive")
		}
		if *wire.MaxOutputTokens > maxOutputTokensLimit {
			return Config{}, errors.New("max_output_tokens is unreasonably large")
		}
		config.MaxOutputTokens = *wire.MaxOutputTokens
	}
	if wire.MaxTransportRetries != nil {
		if *wire.MaxTransportRetries < 0 {
			return Config{}, errors.New("max_transport_retries must not be negative")
		}
		if *wire.MaxTransportRetries > maxTransportRetriesCap {
			return Config{}, errors.New("max_transport_retries is unreasonably large")
		}
		config.MaxTransportRetries = *wire.MaxTransportRetries
	}
	return config, nil
}

func validateEndpoint(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return errors.New("endpoint is not a valid URL")
	}
	if parsed.Host == "" {
		return errors.New("endpoint must include a host")
	}
	if parsed.User != nil {
		return errors.New("endpoint must not embed credentials")
	}
	switch strings.ToLower(parsed.Scheme) {
	case "https":
		return nil
	case "http":
		if isLoopbackHost(parsed.Hostname()) {
			return nil
		}
		return errors.New("endpoint must use HTTPS")
	default:
		return errors.New("endpoint must use HTTPS")
	}
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	address := net.ParseIP(host)
	return address != nil && address.IsLoopback()
}

type chatRequest struct {
	Model          string          `json:"model"`
	Messages       []chatMessage   `json:"messages"`
	MaxTokens      int             `json:"max_tokens"`
	Temperature    float64         `json:"temperature"`
	Thinking       *thinkingMode   `json:"thinking,omitempty"`
	ResponseFormat *responseFormat `json:"response_format,omitempty"`
}

type responseFormat struct {
	Type string `json:"type"`
}

type thinkingMode struct {
	Type string `json:"type"`
}

type chatMessage struct {
	Role    string        `json:"role"`
	Content []chatContent `json:"content"`
}

type chatContent struct {
	Type     string    `json:"type"`
	Text     string    `json:"text,omitempty"`
	ImageURL *imageURL `json:"image_url,omitempty"`
}

type imageURL struct {
	URL string `json:"url"`
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

func contextError(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	return ctx.Err()
}

var (
	_ port.Provider      = (*Provider)(nil)
	_ port.CaptchaSolver = (*Solver)(nil)
)
