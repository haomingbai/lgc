package domain

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var profilePattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// ValidateProfile checks that a profile name is a safe single-segment
// identifier that cannot traverse directories.
func ValidateProfile(profile string) error {
	if !profilePattern.MatchString(profile) {
		return fmt.Errorf("profile %q must match [A-Za-z0-9._-]{1,64}", profile)
	}
	if profile == "." || profile == ".." {
		return errors.New("profile name must not be a directory reference")
	}
	return nil
}

// ValidateProblemID checks that a problem identifier uses only safe identifier
// characters and cannot traverse URL path segments.
func ValidateProblemID(problemID string) error {
	if problemID == "" {
		return errors.New("problem ID must not be empty")
	}
	if strings.TrimSpace(problemID) != problemID {
		return errors.New("problem ID must not contain surrounding whitespace")
	}
	if problemID == "." || problemID == ".." {
		return fmt.Errorf("problem ID %q must not be a path traversal segment", problemID)
	}
	for _, character := range problemID {
		switch {
		case character >= 'A' && character <= 'Z':
		case character >= 'a' && character <= 'z':
		case character >= '0' && character <= '9':
		case character == '_', character == '-', character == '.':
		default:
			return fmt.Errorf("problem ID %q contains an invalid character", problemID)
		}
	}
	return nil
}
