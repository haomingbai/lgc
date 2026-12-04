// Package multimodal provides the multimodal-model CAPTCHA solver.
package multimodal

import (
	"context"
	"errors"
	"fmt"
	"net/http"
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
