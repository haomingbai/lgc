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
	if err := contextError(ctx); err != nil {
		return domain.Wrap(domain.ErrPlugin, operation, err)
	}
	return registrar.RegisterProblemLoader(p.Descriptor(), NewLoader)
}

// NewLoader opens one configured problem loader.
func NewLoader(
	ctx context.Context,
	requester port.AuthorizedRequester,
	providerConfig port.ProviderConfig,
) (port.ProblemLoader, error) {
	const operation = "problem loader open"
	if err := contextError(ctx); err != nil {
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

// Load fetches and parses one problem statement.
func (l *Loader) Load(
	ctx context.Context,
	problemID string,
) (domain.Problem, error) {
	const operation = "problem load"
	if err := validateProblemID(problemID); err != nil {
		return domain.Problem{}, domain.Wrap(domain.ErrPlugin, operation, err)
	}
	if err := contextError(ctx); err != nil {
		return domain.Problem{}, domain.Wrap(domain.ErrPlugin, operation, err)
	}

	header := http.Header{}
	header.Set("Accept", "application/json, text/plain, */*")
	header.Set("X-Lentille-Request", "content-only")
	header.Set("X-Requested-With", "XMLHttpRequest")
	header.Set("Referer", luoguReferer)

	response, err := l.requester.Do(ctx, port.AuthorizedRequest{
		Method: http.MethodGet,
		Path:   "/problem/" + url.PathEscape(problemID) + "?_contentOnly=1",
		Header: header,
	})
	if err != nil {
		return domain.Problem{}, domain.Wrap(domain.ErrPlugin, operation, err)
	}

	switch response.StatusCode {
	case http.StatusOK:
		// Continue below.
	case http.StatusUnauthorized, http.StatusForbidden:
		return domain.Problem{}, domain.Wrap(
			domain.ErrUnauthenticated,
			operation,
			fmt.Errorf("upstream returned status %d", response.StatusCode),
		)
	default:
		return domain.Problem{}, domain.Wrap(
			domain.ErrMalformedUpstream,
			operation,
			fmt.Errorf("upstream returned status %d", response.StatusCode),
		)
	}

	if int64(len(response.Body)) > l.config.MaxResponseBytes {
		return domain.Problem{}, domain.Wrap(
			domain.ErrMalformedUpstream,
			operation,
			errors.New("upstream response exceeds the configured bound"),
		)
	}
	if isHTML(response.Header, response.Body) {
		return domain.Problem{}, domain.Wrap(
			domain.ErrMalformedUpstream,
			operation,
			errors.New("upstream returned HTML instead of problem JSON"),
		)
	}

	var envelope problemEnvelope
	if err := json.Unmarshal(response.Body, &envelope); err != nil {
		return domain.Problem{}, domain.Wrap(
			domain.ErrMalformedUpstream,
			operation,
			errors.New("upstream response is not valid problem JSON"),
		)
	}
	if envelope.Status == http.StatusUnauthorized || envelope.Status == http.StatusForbidden {
		return domain.Problem{}, domain.Wrap(
			domain.ErrUnauthenticated,
			operation,
			fmt.Errorf("upstream status %d", envelope.Status),
		)
	}
	if envelope.Status != http.StatusOK {
		return domain.Problem{}, domain.Wrap(
			domain.ErrMalformedUpstream,
			operation,
			fmt.Errorf("upstream envelope status %d", envelope.Status),
		)
	}
	if envelope.Data.Problem == nil {
		return domain.Problem{}, domain.Wrap(
			domain.ErrMalformedUpstream,
			operation,
			errors.New("upstream response has no problem data"),
		)
	}

	return convertProblem(problemID, envelope.Data.Problem)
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
	if len(providerConfig) == 0 {
		return config, nil
	}
	raw, err := json.Marshal(providerConfig)
	if err != nil {
		return Config{}, fmt.Errorf("encode provider configuration: %w", err)
	}
	var wire struct {
		MaxResponseBytes *int64 `json:"max_response_bytes"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&wire); err != nil {
		return Config{}, fmt.Errorf("decode provider configuration: %w", err)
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

func contextError(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	return ctx.Err()
}

var (
	_ port.Provider      = (*Provider)(nil)
	_ port.ProblemLoader = (*Loader)(nil)
)
