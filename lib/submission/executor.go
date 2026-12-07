package submission

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strings"

	"github.com/haomingbai/lgc/lib/captcha"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

const defaultMaxCaptchaRetries = 1

// Session is the narrow session capability required to execute submissions.
type Session interface {
	port.AuthorizedRequester
	Authenticated() bool
	EnsureCSRF(ctx context.Context) (string, error)
	BaseURL() string
}

type csrfClearer interface {
	ClearCSRF()
}

// SubmissionExecutor performs the initial POST and verified CAPTCHA retry.
type SubmissionExecutor struct {
	encoder SubmissionEncoder
	captcha port.CaptchaSolver
	routes  SubmissionRoutes
	// MaxCaptchaRetries bounds fresh-challenge attempts after the verified
	// InvalidCaptchaException signal. NewSubmissionExecutor defaults this to
	// 1; zero or negative values disable CAPTCHA retries.
	MaxCaptchaRetries int
}

// NewSubmissionExecutor creates an executor from already-selected resources.
func NewSubmissionExecutor(
	encoder SubmissionEncoder,
	captcha port.CaptchaSolver,
	routes SubmissionRoutes,
) *SubmissionExecutor {
	return &SubmissionExecutor{
		encoder:           encoder,
		captcha:           captcha,
		routes:            routes,
		MaxCaptchaRetries: defaultMaxCaptchaRetries,
	}
}

// Execute submits one already-built submission and returns its RID.
//
// An initial HTTP 403 without InvalidCaptchaException triggers at most one
// CSRF refresh and replay when the session supports ClearCSRF; the only other
// automatic replay is the verified CAPTCHA branch, where the same final
// Submission is re-encoded with one fresh answer. Transport failures are never
// retried because a lost success response may already have created a RID.
func (e *SubmissionExecutor) Execute(
	ctx context.Context,
	sess Session,
	submission Submission,
) (SubmissionReceipt, error) {
	submitPath, csrf, headers, err := e.prepareExecute(ctx, sess, submission)
	if err != nil {
		return SubmissionReceipt{}, err
	}
	maxRetries := e.MaxCaptchaRetries
	if maxRetries < 0 {
		maxRetries = 0
	}
	receipt, needCaptcha, csrf, headers, err := e.submitInitial(
		ctx, sess, submitPath, csrf, headers, submission,
	)
	if err != nil || !needCaptcha {
		return receipt, err
	}
	if e.captcha == nil {
		return SubmissionReceipt{}, domain.Wrap(
			domain.ErrCaptchaRequired, "submit problem", errNoSolver,
		)
	}
	for captchaAttempt := 1; captchaAttempt <= maxRetries; captchaAttempt++ {
		solved, err := e.solveSubmissionCaptcha(ctx, sess, csrf)
		if err != nil {
			if ctx.Err() == nil && captchaAttempt < maxRetries {
				continue
			}
			return SubmissionReceipt{}, err
		}
		receipt, needCaptcha, err = e.submitAndClassify(
			ctx, sess, submitPath, headers, submission, &solved,
		)
		if err != nil || !needCaptcha {
			return receipt, err
		}
	}
	return SubmissionReceipt{}, domain.Wrap(
		domain.ErrSubmissionRejected, "submit problem", errCaptchaExhausted,
	)
}

func (e *SubmissionExecutor) submitInitial(
	ctx context.Context,
	sess Session,
	submitPath string,
	csrf string,
	headers http.Header,
	submission Submission,
) (SubmissionReceipt, bool, string, http.Header, error) {
	csrfRefreshed := false
	for {
		receipt, needCaptcha, statusCode, err := e.submitAndClassifyWithStatus(
			ctx, sess, submitPath, headers, submission, nil,
		)
		if err == nil || needCaptcha {
			return receipt, needCaptcha, csrf, headers, err
		}
		if statusCode != http.StatusForbidden || csrfRefreshed {
			return SubmissionReceipt{}, false, csrf, headers, err
		}
		clearer, ok := sess.(csrfClearer)
		if !ok {
			return SubmissionReceipt{}, false, csrf, headers, err
		}
		clearer.ClearCSRF()
		refreshedCSRF, err := sess.EnsureCSRF(ctx)
		if err != nil {
			return SubmissionReceipt{}, false, csrf, headers, wrapPreparationError(err)
		}
		csrf = refreshedCSRF
		headers = submissionRequestHeaders(sess.BaseURL(), csrf)
		csrfRefreshed = true
	}
}

func (e *SubmissionExecutor) submitAndClassify(
	ctx context.Context,
	sess Session,
	submitPath string,
	headers http.Header,
	submission Submission,
	answer *string,
) (SubmissionReceipt, bool, error) {
	receipt, needCaptcha, _, err := e.submitAndClassifyWithStatus(
		ctx, sess, submitPath, headers, submission, answer,
	)
	return receipt, needCaptcha, err
}

func (e *SubmissionExecutor) submitAndClassifyWithStatus(
	ctx context.Context,
	sess Session,
	submitPath string,
	headers http.Header,
	submission Submission,
	answer *string,
) (SubmissionReceipt, bool, int, error) {
	response, err := e.submitOnce(ctx, sess, submitPath, headers, submission, answer)
	if err != nil {
		return SubmissionReceipt{}, false, 0, err
	}
	receipt, needCaptcha, err := classifySubmitResponse(response)
	return receipt, needCaptcha, response.StatusCode, err
}

func (e *SubmissionExecutor) prepareExecute(
	ctx context.Context,
	sess Session,
	submission Submission,
) (string, string, http.Header, error) {
	if e == nil || e.encoder == nil {
		return "", "", nil, domain.Wrap(
			domain.ErrSubmissionRejected, "execute submission", errMissingEncoder,
		)
	}
	if isNilSession(sess) || !sess.Authenticated() {
		return "", "", nil, domain.Wrap(
			domain.ErrUnauthenticated, "execute submission", nil,
		)
	}
	submitPath, err := expandSubmitRoute(e.routes.Submit, submission.Problem.ID)
	if err != nil {
		return "", "", nil, err
	}
	csrf, err := sess.EnsureCSRF(ctx)
	if err != nil {
		return "", "", nil, wrapPreparationError(err)
	}
	return submitPath, csrf, submissionRequestHeaders(sess.BaseURL(), csrf), nil
}

func (e *SubmissionExecutor) submitOnce(
	ctx context.Context,
	sess Session,
	submitPath string,
	headers http.Header,
	submission Submission,
	answer *string,
) (port.AuthorizedResponse, error) {
	body, err := e.encoder.Encode(submission, answer)
	if err != nil {
		return port.AuthorizedResponse{}, err
	}
	response, err := sess.Do(ctx, port.AuthorizedRequest{
		Method: http.MethodPost,
		Path:   submitPath,
		Header: headers.Clone(),
		Body:   body,
	})
	if err != nil {
		return port.AuthorizedResponse{}, fmt.Errorf("submit problem: %w", err)
	}
	return response, nil
}

func classifySubmitResponse(
	response port.AuthorizedResponse,
) (SubmissionReceipt, bool, error) {
	if response.StatusCode == http.StatusOK {
		rid, err := decodeSubmissionRID(response.Body)
		if err != nil {
			return SubmissionReceipt{}, false, domain.Wrap(
				domain.ErrMalformedUpstream, "decode submission response", err,
			)
		}
		return SubmissionReceipt{RID: rid}, false, nil
	}
	if response.StatusCode == http.StatusUnauthorized {
		return SubmissionReceipt{}, false, domain.Wrap(
			domain.ErrUnauthenticated,
			"submit problem",
			fmt.Errorf("upstream returned HTTP %d", response.StatusCode),
		)
	}
	if response.StatusCode == http.StatusForbidden &&
		hasInvalidCaptchaSignal(response.Body) {
		return SubmissionReceipt{}, true, nil
	}
	return SubmissionReceipt{}, false, submissionRejected(response.StatusCode)
}

func isNilSession(sess Session) bool {
	if sess == nil {
		return true
	}
	value := reflect.ValueOf(sess)
	return value.Kind() == reflect.Pointer && value.IsNil()
}

// solveSubmissionCaptcha fetches one fresh challenge image and solves it.
func (e *SubmissionExecutor) solveSubmissionCaptcha(
	ctx context.Context,
	sess Session,
	csrf string,
) (string, error) {
	route, err := expandChallengeRoute(e.routes.SubmissionCaptcha)
	if err != nil {
		return "", err
	}
	headers := make(http.Header)
	headers.Set("Accept", "image/avif,image/jxl,image/webp,image/png,image/svg+xml,image/*")
	if referer := siteReferer(sess.BaseURL()); referer != "" {
		headers.Set("Referer", referer)
	}
	if csrf != "" {
		headers.Set("X-CSRF-Token", csrf)
	}
	response, err := sess.Do(ctx, port.AuthorizedRequest{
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
