// Package ocr provides the OCR API CAPTCHA solver.
package ocr

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/haomingbai/lgc/lib/captcha"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
	"github.com/haomingbai/lgc/plugin/internal/pluginutil"
)

const (
	// ProviderID is the stable configuration identifier for this provider.
	ProviderID = "lgc.captcha.ocr"
	// APIVersion is the extension API version implemented by this provider.
	APIVersion = 1

	// APIDeepSeek selects the DeepSeek OCR API backend.
	APIDeepSeek = "deepseek"

	defaultBaseURL          = "https://api.deepseek.com"
	defaultAPI              = APIDeepSeek
	defaultOCRPath          = "/v1/tools/ocr"
	defaultPurpose          = "text_recognition"
	defaultAPIKeyRef        = "env:LGC_CAPTCHA_API_KEY"
	defaultTimeout          = 60 * time.Second
	defaultTimeoutString    = "60s"
	defaultResponseBytes    = int64(64 << 10)
	defaultAnswerBytes      = captcha.DefaultMaxAnswerBytes
	defaultTransportRetries = 1
	maxResponseBytesLimit   = 64 << 20
	maxAnswerBytesLimit     = 1 << 20
	maxTransportRetriesCap  = 10
	maxChallengeImageBytes  = 8 << 20
	maxDiscardBytes         = int64(4 << 10)
	backoffBase             = 200 * time.Millisecond
	backoffCap              = 2 * time.Second
)

// Config contains the OCR CAPTCHA provider settings.
type Config struct {
	BaseURL             string        `json:"base_url"`
	Endpoint            string        `json:"endpoint,omitempty"`
	API                 string        `json:"api"`
	Purpose             string        `json:"purpose"`
	APIKeyRef           string        `json:"api_key_ref"`
	APIKey              string        `json:"api_key,omitempty"` // resolved transiently by cmd
	Timeout             time.Duration `json:"timeout"`
	MaxResponseBytes    int64         `json:"max_response_bytes"`
	MaxAnswerBytes      int           `json:"max_answer_bytes"`
	MaxTransportRetries int           `json:"max_transport_retries"`
}

// Provider registers the OCR CAPTCHA solver.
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

// DefaultConfig returns the default non-secret configuration for the OCR
// CAPTCHA solver.
func (*Provider) DefaultConfig() port.ProviderConfig {
	return port.ProviderConfig{
		"base_url":              pluginutil.MarshalRaw(defaultBaseURL),
		"api":                   pluginutil.MarshalRaw(defaultAPI),
		"purpose":               pluginutil.MarshalRaw(defaultPurpose),
		"api_key_ref":           pluginutil.MarshalRaw(defaultAPIKeyRef),
		"timeout":               pluginutil.MarshalRaw(defaultTimeoutString),
		"max_response_bytes":    pluginutil.MarshalRaw(defaultResponseBytes),
		"max_answer_bytes":      pluginutil.MarshalRaw(defaultAnswerBytes),
		"max_transport_retries": pluginutil.MarshalRaw(defaultTransportRetries),
	}
}

// NewSolver opens one configured OCR solver.
func NewSolver(
	ctx context.Context,
	providerConfig port.ProviderConfig,
) (port.CaptchaSolver, error) {
	const operation = "captcha ocr open"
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
	ocrProvider, err := newOCRProvider(config, client)
	if err != nil {
		return nil, domain.Wrap(domain.ErrPlugin, operation, err)
	}
	return &Solver{config: config, ocrProvider: ocrProvider}, nil
}

// Solver implements the OCR CAPTCHA capability.
type Solver struct {
	config      Config
	ocrProvider OCRProvider
}

// Solve sends one fetched challenge to the configured OCR endpoint.
func (s *Solver) Solve(
	ctx context.Context,
	challenge domain.CaptchaChallenge,
) (string, error) {
	const operation = "captcha ocr solve"
	if ctx == nil {
		ctx = context.Background()
	}
	mediaType, err := validateChallenge(challenge)
	if err != nil {
		return "", domain.Wrap(domain.ErrCaptchaRequired, operation, err)
	}
	request := OCRRequest{
		MediaType: mediaType,
		Image:     challenge.Image,
		Purpose:   s.config.Purpose,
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
		rawText, retryable, err := s.ocrProvider.Recognize(runCtx, request)
		if err == nil {
			answer, normErr := captcha.NormalizeAnswer(rawText, s.config.MaxAnswerBytes)
			if normErr == nil {
				return answer, nil
			}
			return "", domain.Wrap(domain.ErrCaptchaRequired, operation, normErr)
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
