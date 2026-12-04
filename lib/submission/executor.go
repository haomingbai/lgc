package submission

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/haomingbai/lgc/lib/captcha"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
	"github.com/haomingbai/lgc/lib/session"
)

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
