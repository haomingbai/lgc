package domain

import (
	"strings"
	"testing"
)

func TestValidateProfile(t *testing.T) {
	valid := []string{"default", "user_1", "work-2.0", strings.Repeat("a", 64)}
	for _, profile := range valid {
		if err := ValidateProfile(profile); err != nil {
			t.Errorf("ValidateProfile(%q) = %v, want nil", profile, err)
		}
	}

	invalid := []string{"", ".", "..", "a/b", "bad space", strings.Repeat("a", 65)}
	for _, profile := range invalid {
		if err := ValidateProfile(profile); err == nil {
			t.Errorf("ValidateProfile(%q) = nil, want error", profile)
		}
	}
}

func TestValidateProblemID(t *testing.T) {
	valid := []string{"P1001", "CF123A", "B2001_1-a.2"}
	for _, problemID := range valid {
		if err := ValidateProblemID(problemID); err != nil {
			t.Errorf("ValidateProblemID(%q) = %v, want nil", problemID, err)
		}
	}

	invalid := []string{"", " P1001", "P1001 ", ".", "..", "P1001/extra", "P1001?x=1"}
	for _, problemID := range invalid {
		if err := ValidateProblemID(problemID); err == nil {
			t.Errorf("ValidateProblemID(%q) = nil, want error", problemID)
		}
	}
}
