package submission

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/haomingbai/lgc/lib/domain"
)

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
