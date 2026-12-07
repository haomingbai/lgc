// Package multimodal provides the multimodal-model CAPTCHA solver.
package multimodal

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/haomingbai/lgc/lib/captcha"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
	"github.com/haomingbai/lgc/plugin/internal/pluginutil"
)

const (
	// ProviderID is the stable configuration identifier for this provider.
	ProviderID = "lgc.captcha.multimodal"
	// APIVersion is the extension API version implemented by this provider.
	APIVersion = 1

	// APIChatCompletions selects the OpenAI-compatible Chat Completions API.
	APIChatCompletions = "chat_completions"
	// APIResponses selects the OpenAI Responses API.
	APIResponses = "responses"
	// APIAnthropics selects the Anthropic Messages API.
	APIAnthropics = "anthropics"

	defaultBaseURL          = "https://api.deepseek.com"
	defaultAPI              = APIChatCompletions
	defaultChatPath         = "/chat/completions"
	defaultResponsesPath    = "/responses"
	defaultAnthropicPath    = "/v1/messages"
	defaultModel            = "deepseek-flash"
	defaultAPIKeyRef        = "env:LGC_CAPTCHA_API_KEY"
	defaultTimeout          = 60 * time.Second
	defaultTimeoutString    = "60s"
	defaultPrompt           = `Transcribe the characters shown in this CAPTCHA image exactly. Reply with only a JSON object of the form {"answer":"<text>"} and nothing else.`
	defaultResponseBytes    = int64(64 << 10)
	defaultAnswerBytes      = captcha.DefaultMaxAnswerBytes
	defaultOutputTokens     = 128
	defaultTransportRetries = 1
	maxResponseBytesLimit   = 64 << 20
	maxAnswerBytesLimit     = 1 << 20
	maxOutputTokensLimit    = 4096
	maxTransportRetriesCap  = 10
	maxChallengeImageBytes  = 8 << 20
	maxDiscardBytes         = int64(4 << 10)
	backoffBase             = 200 * time.Millisecond
	backoffCap              = 2 * time.Second
)

// Config contains the multimodal CAPTCHA provider settings.
type Config struct {
	BaseURL             string        `json:"base_url"`
	Endpoint            string        `json:"endpoint,omitempty"`
	API                 string        `json:"api"`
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
	if err := pluginutil.ContextError(ctx); err != nil {
		return domain.Wrap(domain.ErrPlugin, operation, err)
	}
	return registrar.RegisterCaptcha(p.Descriptor(), NewSolver)
}

// ValidateConfig checks the structure, value bounds, and credential syntax of
// providerConfig without requiring secret environment variables to be populated.
func (*Provider) ValidateConfig(providerConfig port.ProviderConfig) error {
	return validateConfig(providerConfig)
}

// DefaultConfig returns the default non-secret configuration for the multimodal
// CAPTCHA solver.
func (*Provider) DefaultConfig() port.ProviderConfig {
	return port.ProviderConfig{
		"base_url":              pluginutil.MarshalRaw(defaultBaseURL),
		"api":                   pluginutil.MarshalRaw(defaultAPI),
		"model":                 pluginutil.MarshalRaw(defaultModel),
		"api_key_ref":           pluginutil.MarshalRaw(defaultAPIKeyRef),
		"timeout":               pluginutil.MarshalRaw(defaultTimeoutString),
		"max_response_bytes":    pluginutil.MarshalRaw(defaultResponseBytes),
		"max_answer_bytes":      pluginutil.MarshalRaw(defaultAnswerBytes),
		"max_output_tokens":     pluginutil.MarshalRaw(defaultOutputTokens),
		"max_transport_retries": pluginutil.MarshalRaw(defaultTransportRetries),
		"disable_thinking":      pluginutil.MarshalRaw(true),
	}
}

// NewSolver opens one configured multimodal solver.
func NewSolver(
	ctx context.Context,
	providerConfig port.ProviderConfig,
) (port.CaptchaSolver, error) {
	const operation = "captcha multimodal open"
	if err := pluginutil.ContextError(ctx); err != nil {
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
	modelProvider, err := newModelProvider(config, client)
	if err != nil {
		return nil, domain.Wrap(domain.ErrPlugin, operation, err)
	}
	return &Solver{
		config:        config,
		modelProvider: modelProvider,
	}, nil
}

// Solver implements the multimodal CAPTCHA capability.
type Solver struct {
	config        Config
	modelProvider ModelProvider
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
	mediaType, err := validateChallenge(challenge)
	if err != nil {
		return "", domain.Wrap(domain.ErrCaptchaRequired, operation, err)
	}
	prompt := s.config.Prompt
	if strings.TrimSpace(prompt) == "" {
		prompt = defaultPrompt
	}
	request := ImageRequest{
		Prompt:    prompt,
		MediaType: mediaType,
		Image:     challenge.Image,
	}

	runCtx, cancel := context.WithTimeout(ctx, s.config.Timeout)
	defer cancel()

	totalAttempts := s.config.MaxTransportRetries + 1
	var lastErr error
	for attempt := 0; attempt < totalAttempts; attempt++ {
		if attempt > 0 {
			if err := waitBackoff(runCtx, attempt); err != nil {
				return "", domain.Wrap(domain.ErrCaptchaRequired, operation, pluginutil.ContextCause(ctx, runCtx))
			}
		}
		rawText, retryable, err := s.modelProvider.Recognize(runCtx, request)
		if err == nil {
			answer, extractErr := extractAnswer(rawText, s.config.MaxAnswerBytes)
			if extractErr == nil {
				return answer, nil
			}
			return "", domain.Wrap(domain.ErrCaptchaRequired, operation, extractErr)
		}
		lastErr = err
		if runCtx.Err() != nil {
			return "", domain.Wrap(domain.ErrCaptchaRequired, operation, pluginutil.ContextCause(ctx, runCtx))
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

func validateChallenge(challenge domain.CaptchaChallenge) (string, error) {
	if len(challenge.Image) == 0 {
		return "", errors.New("challenge image is empty")
	}
	if len(challenge.Image) > maxChallengeImageBytes {
		return "", errors.New("challenge image exceeds the supported bound")
	}
	return imageMediaType(challenge.MediaType)
}

var (
	_ port.Provider              = (*Provider)(nil)
	_ port.ConfigValidator       = (*Provider)(nil)
	_ port.DefaultConfigProvider = (*Provider)(nil)
	_ port.CaptchaSolver         = (*Solver)(nil)
)
