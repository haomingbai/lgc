// Package submission owns construction policy, request serialization, and
// submission execution.
package submission

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/haomingbai/lgc/lib/config"
	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/problem"
)

// SubmissionInput contains parsed caller values.
type SubmissionInput struct {
	Problem           problem.Problem
	RequestedLanguage string
	SourcePath        string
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
	var (
		language domain.Language
		found    bool
	)
	requestedLanguage := strings.TrimSpace(input.RequestedLanguage)
	if requestedLanguage != "" {
		language, found = b.catalog.LookupLanguage(input.RequestedLanguage)
		if !found {
			return Submission{}, domain.Wrap(
				domain.ErrInvalidLanguage,
				"build submission",
				fmt.Errorf("language %q is not available", input.RequestedLanguage),
			)
		}
	} else {
		ext := filepath.Ext(strings.TrimSpace(input.SourcePath))
		if ext == "" {
			return Submission{}, domain.Wrap(
				domain.ErrInvalidLanguage,
				"build submission",
				fmt.Errorf("language %q is not available", input.RequestedLanguage),
			)
		}
		language, found = b.catalog.LookupLanguageByExtension(ext)
		if !found {
			return Submission{}, domain.Wrap(
				domain.ErrInvalidLanguage,
				"build submission",
				fmt.Errorf("no enabled language matches file extension %q", ext),
			)
		}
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
			languageLabel := requestedLanguage
			if languageLabel == "" {
				languageLabel = language.Name
			}
			return Submission{}, domain.Wrap(
				domain.ErrO2Unsupported,
				"build submission",
				fmt.Errorf("language %q does not support O2", languageLabel),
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

var _ SubmissionEncoder = (*JSONSubmissionEncoder)(nil)
