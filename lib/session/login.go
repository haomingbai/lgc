package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/haomingbai/lgc/lib/captcha"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
)

// Login performs the password authentication workflow.
func (s *LuoguSession) Login(ctx context.Context, credentials Credentials) error {
	if strings.TrimSpace(credentials.Account) == "" || credentials.Password == "" {
		return domain.Wrap(domain.ErrUsage, "login", errMissingCredentials)
	}

	// Serialize the whole challenge workflow so two logins cannot interleave
	// one-time challenge state.
	s.loginMu.Lock()
	defer s.loginMu.Unlock()

	solver, maxAttempts, err := s.prepareLogin()
	if err != nil {
		return err
	}

	// A failed login must not destroy an already usable session. Snapshot the
	// jar and restore it unless the login fully succeeds.
	original := s.jar.snapshot()
	authenticated := false
	defer s.restoreJarIfUnauthenticated(&authenticated, original)

	csrfToken, err := s.fetchLoginCSRF(ctx)
	if err != nil {
		return err
	}

	for attempt := 1; ; attempt++ {
		answer, retryable, err := s.solveLoginChallenge(ctx, solver)
		if err != nil {
			if retryable && attempt < maxAttempts {
				continue
			}
			return err
		}

		status, responseBody, err := s.postPasswordLogin(ctx, credentials, csrfToken, answer)
		if err != nil {
			return err
		}
		if status == http.StatusOK {
			if err := s.commitAuthenticatedLogin(credentials.Account, responseBody); err != nil {
				return err
			}
			authenticated = true
			// Refresh the authenticated CSRF token. Failure is not fatal: the
			// cached value stays empty and the next EnsureCSRF retries.
			_, _ = s.EnsureCSRF(ctx)
			return nil
		}

		retryable, err = classifyLoginFailure(status, responseBody)
		if retryable && attempt < maxAttempts {
			continue
		}
		return err
	}
}

func (s *LuoguSession) prepareLogin() (port.CaptchaSolver, int, error) {
	s.mu.RLock()
	closed := s.closed
	solver := s.options.CaptchaSolver
	maxAttempts := loginMaxAttempts(s.options.CaptchaRetries)
	s.mu.RUnlock()
	if closed {
		return nil, 0, s.closedError()
	}
	if solver == nil {
		return nil, 0, domain.Wrap(domain.ErrCaptchaRequired, "login", errNoCaptchaSolver)
	}
	return solver, maxAttempts, nil
}

func loginMaxAttempts(retries *int) int {
	if retries == nil {
		return defaultLoginCaptchaRetries + 1
	}
	if *retries <= 0 {
		return 1
	}
	return *retries + 1
}

func (s *LuoguSession) restoreJarIfUnauthenticated(
	authenticated *bool,
	original []cookieRecord,
) {
	if *authenticated {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.jar.restore(original)
}

func (s *LuoguSession) solveLoginChallenge(
	ctx context.Context,
	solver port.CaptchaSolver,
) (string, bool, error) {
	image, mediaType, err := s.fetchChallenge(ctx, loginCaptchaPath, s.origin.String()+loginPath)
	if err != nil {
		return "", false, err
	}
	rawAnswer, err := solver.Solve(ctx, domain.CaptchaChallenge{
		Kind:      domain.CaptchaLogin,
		MediaType: mediaType,
		Image:     image,
	})
	if err != nil {
		if ctx.Err() != nil {
			return "", false, domain.Wrap(domain.ErrCaptchaRequired, "login captcha solver", ctx.Err())
		}
		// Recognition can fail for one image without meaning the whole login
		// must fail. Obtain a fresh single-use challenge while attempts remain.
		return "", true, domain.Wrap(domain.ErrCaptchaRequired, "login captcha solver", err)
	}
	answer, err := captcha.NormalizeAnswer(rawAnswer, captcha.DefaultMaxAnswerBytes)
	if err != nil {
		return "", true, err
	}
	return answer, false, nil
}

func (s *LuoguSession) postPasswordLogin(
	ctx context.Context,
	credentials Credentials,
	csrfToken string,
	answer string,
) (int, []byte, error) {
	requestBody, err := json.Marshal(passwordLoginRequest{
		Username: credentials.Account,
		Password: credentials.Password,
		Captcha:  answer,
	})
	if err != nil {
		return 0, nil, fmt.Errorf("login request encode: %w", err)
	}
	headers := http.Header{}
	headers.Set("Content-Type", "application/json")
	headers.Set("Accept", "application/json, text/plain, */*")
	headers.Set("X-Requested-With", "XMLHttpRequest")
	headers.Set("X-CSRF-Token", csrfToken)
	headers.Set("Origin", s.origin.String())
	headers.Set("Referer", s.origin.String()+loginPath)

	status, _, responseBody, err := s.do(ctx, http.MethodPost, passwordLoginPath, headers, requestBody)
	clearBytes(requestBody)
	if err != nil {
		return 0, nil, err
	}
	return status, responseBody, nil
}

func (s *LuoguSession) commitAuthenticatedLogin(
	fallbackAccount string,
	responseBody []byte,
) error {
	response, err := decodePasswordLoginResponse(responseBody)
	if err != nil {
		return domain.Wrap(domain.ErrMalformedUpstream, "login", err)
	}
	cookieURL := s.cookieURL("/")
	if _, ok := s.jar.cookieValue(cookieURL, "_uid"); !ok {
		return domain.Wrap(domain.ErrMalformedUpstream, "login", errMissingSessionCookies)
	}
	if _, ok := s.jar.cookieValue(cookieURL, "__client_id"); !ok {
		return domain.Wrap(domain.ErrMalformedUpstream, "login", errMissingSessionCookies)
	}

	account := strings.TrimSpace(response.Username)
	if account == "" {
		account = fallbackAccount
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return s.closedError()
	}
	s.user = &UserInfo{Account: account, Locked: response.Locked}
	s.session = &SessionInfo{syncToken: response.SyncToken}
	s.csrfToken = ""
	return nil
}

func classifyLoginFailure(status int, responseBody []byte) (bool, error) {
	var failure loginFailure
	_ = json.Unmarshal(responseBody, &failure)
	if strings.Contains(failure.ErrorType, "CaptchaChallengeException") {
		return true, domain.Wrap(domain.ErrCaptchaRequired, "login captcha", errCaptchaRejected)
	}
	return false, domain.Wrap(
		domain.ErrUnauthenticated,
		"login",
		fmt.Errorf("login rejected (HTTP %d)", status),
	)
}

// fetchLoginCSRF reads the login page CSRF metadata, refetching once when the
// first page does not contain it.
func (s *LuoguSession) fetchLoginCSRF(ctx context.Context) (string, error) {
	headers := http.Header{}
	headers.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	for attempt := 0; attempt < 2; attempt++ {
		status, _, body, err := s.do(ctx, http.MethodGet, loginPath, headers, nil)
		if err != nil {
			return "", err
		}
		if status != http.StatusOK {
			return "", domain.Wrap(
				domain.ErrUnauthenticated,
				"login",
				fmt.Errorf("login page returned HTTP %d", status),
			)
		}
		if token := parseCSRFToken(body); token != "" {
			return token, nil
		}
	}
	return "", domain.Wrap(domain.ErrMalformedUpstream, "login", errMissingCSRFToken)
}

// fetchChallenge downloads one CAPTCHA image through the shared jar.
func (s *LuoguSession) fetchChallenge(
	ctx context.Context,
	path string,
	referer string,
) ([]byte, string, error) {
	now := time.Now()
	timestamp := fmt.Sprintf("%d.%06d", now.UnixMilli(), now.Nanosecond()/1000)
	separator := "?"
	if strings.Contains(path, "?") {
		separator = "&"
	}
	challengePath := path + separator + "_t=" + url.QueryEscape(timestamp)

	headers := http.Header{}
	headers.Set("Accept", "image/avif,image/jxl,image/webp,image/png,image/svg+xml,image/*;q=0.8,*/*;q=0.5")
	headers.Set("Referer", referer)

	status, responseHeader, body, err := s.do(ctx, http.MethodGet, challengePath, headers, nil)
	if err != nil {
		return nil, "", err
	}
	if status != http.StatusOK {
		return nil, "", domain.Wrap(
			domain.ErrCaptchaRequired,
			"captcha challenge",
			fmt.Errorf("challenge returned HTTP %d", status),
		)
	}
	mediaType := strings.TrimSpace(responseHeader.Get("Content-Type"))
	if parsed, _, err := mime.ParseMediaType(mediaType); err == nil {
		mediaType = parsed
	}
	if mediaType == "" || !strings.HasPrefix(strings.ToLower(mediaType), "image/") {
		return nil, "", domain.Wrap(domain.ErrCaptchaRequired, "captcha challenge", errCaptchaNotImage)
	}
	if len(body) == 0 {
		return nil, "", domain.Wrap(domain.ErrCaptchaRequired, "captcha challenge", errEmptyCaptchaImage)
	}
	return body, mediaType, nil
}

// Password login payloads.

type passwordLoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Captcha  string `json:"captcha"`
}

type passwordLoginResponse struct {
	Username  string `json:"username"`
	Locked    bool   `json:"locked"`
	SyncToken string `json:"syncToken"`
}

type loginFailure struct {
	ErrorType    string `json:"errorType"`
	ErrorMessage string `json:"errorMessage"`
}

func decodePasswordLoginResponse(body []byte) (passwordLoginResponse, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return passwordLoginResponse{}, errors.New("login response is not a JSON object")
	}
	var response passwordLoginResponse
	if err := json.Unmarshal(trimmed, &response); err != nil {
		return passwordLoginResponse{}, err
	}
	return response, nil
}
