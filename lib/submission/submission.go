// Package submission owns construction policy, request serialization, and
// submission execution.
package submission

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/haomingbai/lgc/lib/captcha"
	"github.com/haomingbai/lgc/lib/config"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
	"github.com/haomingbai/lgc/lib/problem"
	"github.com/haomingbai/lgc/lib/session"
)

// SubmissionInput contains parsed caller values.
type SubmissionInput struct {
	Problem           problem.Problem
	RequestedLanguage string
	Code              string
	RequestO2         bool
}

// Submission contains final values ready for encoding.
type Submission struct {
	Problem    problem.Problem
	LanguageID domain.LanguageID
	Code       string
	EnableO2   int
}

// SubmissionReceipt identifies an accepted submission.
type SubmissionReceipt struct {
	RID string
}

// SubmissionEncoder serializes one final submission.
type SubmissionEncoder interface {
	Encode(submission Submission, captcha *string) ([]byte, error)
}

// SubmissionRoutes contains one coherent submission and challenge route pair.
type SubmissionRoutes struct {
	Submit            string
	SubmissionCaptcha string
}

var (
	errMissingCatalog   = errors.New("submission builder has no runtime catalog")
	errMissingEncoder   = errors.New("submission executor has no encoder")
	errEmptyRoute       = errors.New("route template is empty")
	errInvalidRoute     = errors.New("route is not a same-origin path")
	errMissingRID       = errors.New("submission response has no rid")
	errZeroRID          = errors.New("submission response rid is zero")
	errNoSolver         = errors.New("no CAPTCHA solver is configured")
	errCaptchaExhausted = errors.New("submission CAPTCHA retries exhausted")
	errInvalidChallenge = errors.New("submission CAPTCHA is not an image")
)

// SubmissionBuilder applies language, O2, and source construction policy.
type SubmissionBuilder struct {
	catalog *config.Catalog
}

// NewSubmissionBuilder creates a builder over one runtime catalog.
func NewSubmissionBuilder(catalog *config.Catalog) *SubmissionBuilder {
	return &SubmissionBuilder{catalog: catalog}
}

// Build applies all construction policy exactly once.
//
// The catalog resolves the requested language against one immutable runtime
// snapshot; the builder performs exactly one lookup and never repeats the
// language, O2, or trim decisions later in the pipeline.
func (b *SubmissionBuilder) Build(
	input SubmissionInput,
) (Submission, error) {
	if b == nil || b.catalog == nil {
		return Submission{}, domain.Wrap(
			domain.ErrInvalidLanguage, "build submission", errMissingCatalog,
		)
	}
	language, found := b.catalog.LookupLanguage(input.RequestedLanguage)
	if !found {
		return Submission{}, domain.Wrap(
			domain.ErrInvalidLanguage,
			"build submission",
			fmt.Errorf("language %q is not available", input.RequestedLanguage),
		)
	}
	if language.Disabled {
		return Submission{}, domain.Wrap(
			domain.ErrInvalidLanguage,
			"build submission",
			fmt.Errorf("language %q is disabled", input.RequestedLanguage),
		)
	}
	enableO2 := 0
	if input.RequestO2 {
		if !language.CanO2 {
			return Submission{}, domain.Wrap(
				domain.ErrO2Unsupported,
				"build submission",
				fmt.Errorf("language %q does not support O2", input.RequestedLanguage),
			)
		}
		enableO2 = 1
	}
	return Submission{
		Problem:    input.Problem,
		LanguageID: language.ID,
		Code:       strings.TrimSpace(input.Code),
		EnableO2:   enableO2,
	}, nil
}

// JSONSubmissionEncoder is the internal seam for the verified JSON request
// shape.
type JSONSubmissionEncoder struct{}

// NewSubmissionEncoder creates the verified submission encoder.
func NewSubmissionEncoder() SubmissionEncoder {
	return &JSONSubmissionEncoder{}
}

// submissionPayload is the exact verified wire shape. Field order is fixed so
// serialization is deterministic for one submission and CAPTCHA answer.
type submissionPayload struct {
	Language domain.LanguageID `json:"lang"`
	Code     string            `json:"code"`
	EnableO2 int               `json:"enableO2"`
	Captcha  *string           `json:"captcha,omitempty"`
}

// Encode serializes final submission values.
func (*JSONSubmissionEncoder) Encode(
	submission Submission,
	captcha *string,
) ([]byte, error) {
	body, err := json.Marshal(submissionPayload{
		Language: submission.LanguageID,
		Code:     submission.Code,
		EnableO2: submission.EnableO2,
		Captcha:  captcha,
	})
	if err != nil {
		return nil, fmt.Errorf("encode submission: %w", err)
	}
	return body, nil
}

// SubmissionExecutor performs the initial POST and verified CAPTCHA retry.
type SubmissionExecutor struct {
	encoder SubmissionEncoder
	captcha port.CaptchaSolver
	routes  SubmissionRoutes
	// MaxCaptchaRetries bounds fresh-challenge attempts after the verified
	// InvalidCaptchaException signal. Zero means one retry.
	MaxCaptchaRetries int
}

// NewSubmissionExecutor creates an executor from already-selected resources.
func NewSubmissionExecutor(
	encoder SubmissionEncoder,
	captcha port.CaptchaSolver,
	routes SubmissionRoutes,
) *SubmissionExecutor {
	return &SubmissionExecutor{
		encoder: encoder,
		captcha: captcha,
		routes:  routes,
	}
}

// Execute submits one already-built submission and returns its RID.
//
// The only automatic replay is the verified CAPTCHA branch: the same final
// Submission is re-encoded with one fresh answer. Transport failures are never
// retried because a lost success response may already have created a RID.
func (e *SubmissionExecutor) Execute(
	ctx context.Context,
	session *session.LuoguSession,
	submission Submission,
) (SubmissionReceipt, error) {
	if e == nil || e.encoder == nil {
		return SubmissionReceipt{}, domain.Wrap(
			domain.ErrSubmissionRejected, "execute submission", errMissingEncoder,
		)
	}
	if session == nil || !session.Authenticated() {
		return SubmissionReceipt{}, domain.Wrap(
			domain.ErrUnauthenticated, "execute submission", nil,
		)
	}
	submitPath, err := expandSubmitRoute(e.routes.Submit, submission.Problem.ID)
	if err != nil {
		return SubmissionReceipt{}, err
	}
	csrf, err := session.EnsureCSRF(ctx)
	if err != nil {
		return SubmissionReceipt{}, wrapPreparationError(err)
	}
	headers := submissionRequestHeaders(session.BaseURL(), csrf)
	maxAttempts := e.MaxCaptchaRetries
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	var answer *string
	for attempt := 0; ; attempt++ {
		body, err := e.encoder.Encode(submission, answer)
		if err != nil {
			return SubmissionReceipt{}, err
		}
		response, err := session.Do(ctx, port.AuthorizedRequest{
			Method: http.MethodPost,
			Path:   submitPath,
			Header: headers.Clone(),
			Body:   body,
		})
		if err != nil {
			return SubmissionReceipt{}, fmt.Errorf("submit problem: %w", err)
		}
		if response.StatusCode == http.StatusOK {
			rid, err := decodeSubmissionRID(response.Body)
			if err != nil {
				return SubmissionReceipt{}, domain.Wrap(
					domain.ErrMalformedUpstream, "decode submission response", err,
				)
			}
			return SubmissionReceipt{RID: rid}, nil
		}
		if response.StatusCode == http.StatusUnauthorized {
			return SubmissionReceipt{}, domain.Wrap(
				domain.ErrUnauthenticated,
				"submit problem",
				fmt.Errorf("upstream returned HTTP %d", response.StatusCode),
			)
		}
		if response.StatusCode != http.StatusForbidden ||
			!hasInvalidCaptchaSignal(response.Body) {
			return SubmissionReceipt{}, submissionRejected(response.StatusCode)
		}
		if e.captcha == nil {
			return SubmissionReceipt{}, domain.Wrap(
				domain.ErrCaptchaRequired, "submit problem", errNoSolver,
			)
		}
		if attempt >= maxAttempts {
			return SubmissionReceipt{}, domain.Wrap(
				domain.ErrSubmissionRejected, "submit problem", errCaptchaExhausted,
			)
		}
		solved, err := e.solveSubmissionCaptcha(ctx, session, csrf)
		if err != nil {
			return SubmissionReceipt{}, err
		}
		answer = &solved
	}
}

// solveSubmissionCaptcha fetches one fresh challenge image and solves it.
func (e *SubmissionExecutor) solveSubmissionCaptcha(
	ctx context.Context,
	session *session.LuoguSession,
	csrf string,
) (string, error) {
	route, err := expandChallengeRoute(e.routes.SubmissionCaptcha)
	if err != nil {
		return "", err
	}
	headers := make(http.Header)
	headers.Set("Accept", "image/avif,image/jxl,image/webp,image/png,image/svg+xml,image/*")
	if referer := siteReferer(session.BaseURL()); referer != "" {
		headers.Set("Referer", referer)
	}
	if csrf != "" {
		headers.Set("X-CSRF-Token", csrf)
	}
	response, err := session.Do(ctx, port.AuthorizedRequest{
		Method: http.MethodGet,
		Path:   route,
		Header: headers,
	})
	if err != nil {
		return "", fmt.Errorf("fetch submission CAPTCHA: %w", err)
	}
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return "", domain.Wrap(
			domain.ErrUnauthenticated,
			"fetch submission CAPTCHA",
			fmt.Errorf("upstream returned HTTP %d", response.StatusCode),
		)
	default:
		return "", domain.Wrap(
			domain.ErrCaptchaRequired,
			"fetch submission CAPTCHA",
			fmt.Errorf("upstream returned HTTP %d", response.StatusCode),
		)
	}
	mediaType := responseMediaType(response.Header, response.Body)
	if len(response.Body) == 0 || !strings.HasPrefix(mediaType, "image/") {
		return "", domain.Wrap(
			domain.ErrMalformedUpstream, "fetch submission CAPTCHA", errInvalidChallenge,
		)
	}
	raw, err := e.captcha.Solve(ctx, domain.CaptchaChallenge{
		Kind:      domain.CaptchaSubmission,
		MediaType: mediaType,
		Image:     response.Body,
	})
	if err != nil {
		return "", domain.Wrap(
			domain.ErrCaptchaRequired, "solve submission CAPTCHA", err,
		)
	}
	answer, err := captcha.NormalizeAnswer(raw, captcha.DefaultMaxAnswerBytes)
	if err != nil {
		return "", err
	}
	return answer, nil
}

// expandSubmitRoute substitutes the escaped problem identifier into the
// validated submission route template.
func expandSubmitRoute(template, problemID string) (string, error) {
	path := strings.TrimSpace(template)
	if path == "" {
		return "", domain.Wrap(
			domain.ErrMalformedUpstream, "resolve submission route", errEmptyRoute,
		)
	}
	path = strings.ReplaceAll(path, "{pid}", url.PathEscape(problemID))
	if !validRequestPath(path) {
		return "", domain.Wrap(
			domain.ErrMalformedUpstream, "resolve submission route", errInvalidRoute,
		)
	}
	return path, nil
}

// expandChallengeRoute validates the challenge route and adds a cache-busting
// timestamp query value.
func expandChallengeRoute(template string) (string, error) {
	path := strings.TrimSpace(template)
	if path == "" {
		return "", domain.Wrap(
			domain.ErrMalformedUpstream,
			"resolve submission CAPTCHA route",
			errEmptyRoute,
		)
	}
	if !validRequestPath(path) {
		return "", domain.Wrap(
			domain.ErrMalformedUpstream,
			"resolve submission CAPTCHA route",
			errInvalidRoute,
		)
	}
	separator := "?"
	if strings.Contains(path, "?") {
		separator = "&"
	}
	return path + separator + "_t=" + strconv.FormatInt(time.Now().UnixMilli(), 10), nil
}

// validRequestPath accepts only a rooted same-origin path. It rejects an
// absolute URL, a scheme-relative path, and control or backslash characters
// that a browser or proxy could reinterpret.
func validRequestPath(path string) bool {
	if path == "" || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return false
	}
	if strings.ContainsAny(path, "\\\r\n") {
		return false
	}
	parsed, err := url.Parse(path)
	if err != nil {
		return false
	}
	return parsed.Scheme == "" && parsed.Host == "" && parsed.User == nil
}

func submissionRequestHeaders(baseURL, csrf string) http.Header {
	header := make(http.Header)
	header.Set("Content-Type", "application/json")
	header.Set("Accept", "application/json, text/plain, */*")
	header.Set("X-Requested-With", "XMLHttpRequest")
	if origin := siteOrigin(baseURL); origin != "" {
		header.Set("Origin", origin)
		header.Set("Referer", origin+"/")
	}
	if csrf != "" {
		header.Set("X-CSRF-Token", csrf)
	}
	return header
}

func siteOrigin(baseURL string) string {
	return strings.TrimRight(strings.TrimSpace(baseURL), "/")
}

func siteReferer(baseURL string) string {
	origin := siteOrigin(baseURL)
	if origin == "" {
		return ""
	}
	return origin + "/"
}

func responseMediaType(header http.Header, body []byte) string {
	value := strings.TrimSpace(header.Get("Content-Type"))
	if value == "" {
		if len(body) > 0 {
			return strings.ToLower(http.DetectContentType(body))
		}
		return ""
	}
	mediaType, _, err := mime.ParseMediaType(value)
	if err != nil {
		return strings.ToLower(value)
	}
	return strings.ToLower(mediaType)
}

// decodeSubmissionRID extracts a non-zero opaque record identifier from the
// verified success envelope.
func decodeSubmissionRID(body []byte) (string, error) {
	var envelope struct {
		RID json.RawMessage `json:"rid"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return "", fmt.Errorf("decode JSON: %w", err)
	}
	return decodeOpaqueIdentifier(envelope.RID)
}

func decodeOpaqueIdentifier(raw json.RawMessage) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "", errMissingRID
	}
	if trimmed[0] == '"' {
		var value string
		if err := json.Unmarshal(trimmed, &value); err != nil {
			return "", fmt.Errorf("decode rid: %w", err)
		}
		value = strings.TrimSpace(value)
		if value == "" || isZeroIdentifier(value) {
			return "", errZeroRID
		}
		return value, nil
	}
	var number json.Number
	if err := json.Unmarshal(trimmed, &number); err != nil {
		return "", fmt.Errorf("decode rid: %w", err)
	}
	if number.String() == "" || isZeroIdentifier(number.String()) {
		return "", errZeroRID
	}
	return number.String(), nil
}

func isZeroIdentifier(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" {
		return true
	}
	number, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return false
	}
	return number == 0
}

// hasInvalidCaptchaSignal reports whether a rejection body carries the
// verified InvalidCaptchaException identifier.
func hasInvalidCaptchaSignal(body []byte) bool {
	var envelope struct {
		ErrorType string `json:"errorType"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return false
	}
	return strings.Contains(envelope.ErrorType, "InvalidCaptchaException")
}

func submissionRejected(status int) error {
	return domain.Wrap(
		domain.ErrSubmissionRejected,
		"submit problem",
		fmt.Errorf("upstream returned HTTP %d", status),
	)
}

func wrapPreparationError(err error) error {
	if errors.Is(err, domain.ErrUnauthenticated) {
		return domain.Wrap(domain.ErrUnauthenticated, "prepare submission", err)
	}
	return fmt.Errorf("prepare submission: %w", err)
}

var _ SubmissionEncoder = (*JSONSubmissionEncoder)(nil)
