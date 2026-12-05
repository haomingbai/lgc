// Package problemhttp provides the optional HTTP problem loader.
package problemhttp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
	"github.com/haomingbai/lgc/plugin/internal/pluginutil"
)

const (
	// ProviderID is the stable configuration identifier for this provider.
	ProviderID = "lgc.problem.http"
	// APIVersion is the extension API version implemented by this provider.
	APIVersion = 1

	defaultMaxResponseBytes = 4 << 20
	maxResponseBytesLimit   = 64 << 20
	maxProblemIDBytes       = 128
	luoguReferer            = "https://www.luogu.com.cn/"
)

// Config contains the optional problem-loader settings.
type Config struct {
	MaxResponseBytes int64 `json:"max_response_bytes"`
}

// Provider registers the optional HTTP problem loader.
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
		Kind:       port.ProviderProblemLoader,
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
	return registrar.RegisterProblemLoader(p.Descriptor(), NewLoader)
}

// ValidateConfig checks the structure and bounds of providerConfig.
func (*Provider) ValidateConfig(providerConfig port.ProviderConfig) error {
	_, err := decodeConfig(providerConfig)
	return err
}

// DefaultConfig returns the default non-secret configuration for the HTTP
// problem loader.
func (*Provider) DefaultConfig() port.ProviderConfig {
	return port.ProviderConfig{
		"max_response_bytes": pluginutil.MarshalRaw(defaultMaxResponseBytes),
	}
}

// NewLoader opens one configured problem loader.
func NewLoader(
	ctx context.Context,
	requester port.AuthorizedRequester,
	providerConfig port.ProviderConfig,
) (port.ProblemLoader, error) {
	const operation = "problem loader open"
	if err := pluginutil.ContextError(ctx); err != nil {
		return nil, domain.Wrap(domain.ErrPlugin, operation, err)
	}
	if requester == nil {
		return nil, domain.Wrap(domain.ErrPlugin, operation, errors.New("requester is nil"))
	}
	config, err := decodeConfig(providerConfig)
	if err != nil {
		return nil, domain.Wrap(domain.ErrPlugin, operation, err)
	}
	return &Loader{config: config, requester: requester}, nil
}

// Loader implements optional problem-content loading.
type Loader struct {
	config    Config
	requester port.AuthorizedRequester
}

type baseURLProvider interface {
	BaseURL() string
}

// Load fetches and parses one problem statement.
func (l *Loader) Load(
	ctx context.Context,
	problemID string,
) (domain.Problem, error) {
	const operation = "problem load"
	if err := validateProblemID(problemID); err != nil {
		return domain.Problem{}, domain.Wrap(domain.ErrPlugin, operation, err)
	}
	if err := pluginutil.ContextError(ctx); err != nil {
		return domain.Problem{}, domain.Wrap(domain.ErrPlugin, operation, err)
	}
	response, err := l.fetchProblem(ctx, problemID)
	if err != nil {
		return domain.Problem{}, err
	}
	payload, err := l.decodeProblemEnvelope(response)
	if err != nil {
		return domain.Problem{}, err
	}
	return convertProblem(problemID, payload)
}

func (l *Loader) fetchProblem(
	ctx context.Context,
	problemID string,
) (port.AuthorizedResponse, error) {
	const operation = "problem load"

	header := http.Header{}
	header.Set("Accept", "application/json, text/plain, */*")
	header.Set("X-Lentille-Request", "content-only")
	header.Set("X-Requested-With", "XMLHttpRequest")
	header.Set("Referer", l.referer())

	response, err := l.requester.Do(ctx, port.AuthorizedRequest{
		Method: http.MethodGet,
		Path:   "/problem/" + url.PathEscape(problemID) + "?_contentOnly=1",
		Header: header,
	})
	if err != nil {
		return port.AuthorizedResponse{}, domain.Wrap(domain.ErrPlugin, operation, err)
	}

	switch response.StatusCode {
	case http.StatusOK:
		return response, nil
	case http.StatusUnauthorized, http.StatusForbidden:
		return port.AuthorizedResponse{}, domain.Wrap(
			domain.ErrUnauthenticated,
			operation,
			fmt.Errorf("upstream returned status %d", response.StatusCode),
		)
	default:
		return port.AuthorizedResponse{}, domain.Wrap(
			domain.ErrMalformedUpstream,
			operation,
			fmt.Errorf("upstream returned status %d", response.StatusCode),
		)
	}
}

func (l *Loader) referer() string {
	if provider, ok := l.requester.(baseURLProvider); ok {
		if baseURL := strings.TrimSpace(provider.BaseURL()); baseURL != "" {
			return strings.TrimRight(baseURL, "/") + "/"
		}
	}
	return luoguReferer
}

func (l *Loader) decodeProblemEnvelope(
	response port.AuthorizedResponse,
) (*problemPayload, error) {
	const operation = "problem load"

	if int64(len(response.Body)) > l.config.MaxResponseBytes {
		return nil, domain.Wrap(
			domain.ErrMalformedUpstream,
			operation,
			errors.New("upstream response exceeds the configured bound"),
		)
	}
	if isHTML(response.Header, response.Body) {
		return nil, domain.Wrap(
			domain.ErrMalformedUpstream,
			operation,
			errors.New("upstream returned HTML instead of problem JSON"),
		)
	}

	var envelope problemEnvelope
	if err := json.Unmarshal(response.Body, &envelope); err != nil {
		return nil, domain.Wrap(
			domain.ErrMalformedUpstream,
			operation,
			errors.New("upstream response is not valid problem JSON"),
		)
	}
	if envelope.Status == http.StatusUnauthorized || envelope.Status == http.StatusForbidden {
		return nil, domain.Wrap(
			domain.ErrUnauthenticated,
			operation,
			fmt.Errorf("upstream status %d", envelope.Status),
		)
	}
	if envelope.Status != http.StatusOK {
		return nil, domain.Wrap(
			domain.ErrMalformedUpstream,
			operation,
			fmt.Errorf("upstream envelope status %d", envelope.Status),
		)
	}
	if envelope.Data.Problem == nil {
		return nil, domain.Wrap(
			domain.ErrMalformedUpstream,
			operation,
			errors.New("upstream response has no problem data"),
		)
	}
	return envelope.Data.Problem, nil
}

func convertProblem(problemID string, payload *problemPayload) (domain.Problem, error) {
	const operation = "problem load"

	content := &domain.ProblemContent{
		Background:   payload.Content.Background,
		Description:  payload.Content.Description,
		InputFormat:  payload.Content.FormatI,
		OutputFormat: payload.Content.FormatO,
		Hint:         payload.Content.Hint,
	}
	if !contentPresent(payload.Content.Name, content) {
		return domain.Problem{}, domain.Wrap(
			domain.ErrMalformedUpstream,
			operation,
			errors.New("upstream problem has no statement content"),
		)
	}

	samples := make([]domain.ProblemSample, 0, len(payload.Samples))
	for _, sample := range payload.Samples {
		if len(sample) < 2 {
			return domain.Problem{}, domain.Wrap(
				domain.ErrMalformedUpstream,
				operation,
				errors.New("upstream problem sample is malformed"),
			)
		}
		samples = append(samples, domain.ProblemSample{
			Input:  sample[0],
			Output: sample[1],
		})
	}

	languages := make([]domain.LanguageID, 0, len(payload.AcceptLanguages))
	for _, id := range payload.AcceptLanguages {
		languages = append(languages, domain.LanguageID(id))
	}

	name := payload.Content.Name
	if name == "" {
		name = payload.Title
	}
	if name == "" {
		name = problemID
	}

	return domain.Problem{
		ID:              problemID,
		Name:            name,
		Difficulty:      payload.Difficulty,
		Tags:            append([]int(nil), payload.Tags...),
		Content:         content,
		Samples:         samples,
		Limits:          domain.ProblemLimits{TimeMS: append([]int(nil), payload.Limits.Time...), MemoryKB: append([]int(nil), payload.Limits.Memory...)},
		AcceptLanguages: languages,
		TotalSubmit:     payload.TotalSubmit,
		TotalAccepted:   payload.TotalAccepted,
	}, nil
}

func contentPresent(name string, content *domain.ProblemContent) bool {
	return name != "" ||
		content.Background != "" ||
		content.Description != "" ||
		content.InputFormat != "" ||
		content.OutputFormat != "" ||
		content.Hint != ""
}

func isHTML(header http.Header, body []byte) bool {
	if strings.Contains(strings.ToLower(header.Get("Content-Type")), "text/html") {
		return true
	}
	trimmed := bytes.TrimLeft(body, " \t\r\n")
	return len(trimmed) > 0 && trimmed[0] == '<'
}

func validateProblemID(problemID string) error {
	if problemID == "" {
		return errors.New("problem ID is required")
	}
	if problemID == "." || problemID == ".." {
		return fmt.Errorf("problem ID %q must not be a path traversal segment", problemID)
	}
	if len(problemID) > maxProblemIDBytes {
		return errors.New("problem ID is too long")
	}
	if !utf8.ValidString(problemID) {
		return errors.New("problem ID is not valid UTF-8")
	}
	for _, r := range problemID {
		if r < 0x20 || r == 0x7f {
			return errors.New("problem ID contains a control character")
		}
	}
	return nil
}

type problemEnvelope struct {
	Status int `json:"status"`
	Data   struct {
		Problem *problemPayload `json:"problem"`
	} `json:"data"`
}

type problemPayload struct {
	PID     string `json:"pid"`
	Title   string `json:"title"`
	Content struct {
		Name        string `json:"name"`
		Background  string `json:"background"`
		Description string `json:"description"`
		FormatI     string `json:"formatI"`
		FormatO     string `json:"formatO"`
		Hint        string `json:"hint"`
	} `json:"content"`
	Samples [][]string `json:"samples"`
	Limits  struct {
		Time   []int `json:"time"`
		Memory []int `json:"memory"`
	} `json:"limits"`
	AcceptLanguages []int `json:"acceptLanguages"`
	Difficulty      int   `json:"difficulty"`
	Tags            []int `json:"tags"`
	TotalSubmit     int   `json:"totalSubmit"`
	TotalAccepted   int   `json:"totalAccepted"`
}

func decodeConfig(providerConfig port.ProviderConfig) (Config, error) {
	config := Config{MaxResponseBytes: defaultMaxResponseBytes}
	var wire struct {
		MaxResponseBytes *int64 `json:"max_response_bytes"`
	}
	if err := pluginutil.DecodeStrict(providerConfig, &wire); err != nil {
		return Config{}, err
	}
	if wire.MaxResponseBytes != nil {
		if *wire.MaxResponseBytes <= 0 {
			return Config{}, errors.New("max_response_bytes must be positive")
		}
		if *wire.MaxResponseBytes > maxResponseBytesLimit {
			return Config{}, errors.New("max_response_bytes is unreasonably large")
		}
		config.MaxResponseBytes = *wire.MaxResponseBytes
	}
	return config, nil
}

var (
	_ port.Provider              = (*Provider)(nil)
	_ port.ConfigValidator       = (*Provider)(nil)
	_ port.DefaultConfigProvider = (*Provider)(nil)
	_ port.ProblemLoader         = (*Loader)(nil)
)
