package domain

import (
	"errors"
	"testing"
)

func TestCoverageErrorFormatting(t *testing.T) {
	category := errors.New("category")
	cause := errors.New("cause")
	inner := Wrap(ErrUsage, "inner", cause)

	cases := []struct {
		name string
		err  *Error
		want string
	}{
		{
			name: "operation and cause",
			err:  &Error{Category: category, Operation: "submit", Err: cause},
			want: "submit: cause",
		},
		{
			name: "operation and category",
			err:  &Error{Category: category, Operation: "submit"},
			want: "submit: category",
		},
		{
			name: "cause only",
			err:  &Error{Err: cause},
			want: "cause",
		},
		{
			name: "category only",
			err:  &Error{Category: category},
			want: "category",
		},
		{
			name: "operation only",
			err:  &Error{Operation: "submit"},
			want: "lgc error",
		},
		{
			name: "empty",
			err:  &Error{},
			want: "lgc error",
		},
		{
			name: "nested wrapped error",
			err:  &Error{Category: ErrPlugin, Operation: "outer", Err: inner},
			want: "outer: inner: cause",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := testCase.err.Error(); got != testCase.want {
				t.Fatalf("Error() = %q, want %q", got, testCase.want)
			}
		})
	}
}

func TestCoverageErrorUnwrapCombinations(t *testing.T) {
	category := errors.New("category")
	cause := errors.New("cause")

	cases := []struct {
		name string
		err  *Error
		want []error
	}{
		{
			name: "category and cause",
			err:  &Error{Category: category, Operation: "op", Err: cause},
			want: []error{category, cause},
		},
		{
			name: "category only",
			err:  &Error{Category: category},
			want: []error{category},
		},
		{
			name: "cause only",
			err:  &Error{Err: cause},
			want: []error{cause},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got := testCase.err.Unwrap()
			if len(got) != len(testCase.want) {
				t.Fatalf("Unwrap() returned %d errors, want %d: %v", len(got), len(testCase.want), got)
			}
			for index := range testCase.want {
				if got[index] != testCase.want[index] {
					t.Fatalf("Unwrap()[%d] = %v, want %v", index, got[index], testCase.want[index])
				}
			}
		})
	}
}

func TestCoverageWrapClassification(t *testing.T) {
	cause := errors.New("underlying cause")
	categories := []error{
		ErrUsage,
		ErrUnauthenticated,
		ErrInvalidLanguage,
		ErrO2Unsupported,
		ErrSubmissionRejected,
		ErrCaptchaRequired,
		ErrMalformedUpstream,
		ErrJudgeTimeout,
		ErrPlugin,
	}
	for _, category := range categories {
		t.Run(category.Error(), func(t *testing.T) {
			wrapped := Wrap(category, "operation", cause)
			if wrapped == nil {
				t.Fatal("Wrap returned nil")
			}
			if !errors.Is(wrapped, category) {
				t.Fatalf("errors.Is(wrapped, category) = false for %v", category)
			}
			if !errors.Is(wrapped, cause) {
				t.Fatalf("errors.Is(wrapped, cause) = false for %v", category)
			}
			if category != ErrPlugin && errors.Is(wrapped, ErrPlugin) {
				t.Fatal("unexpected ErrPlugin classification")
			}

			var target *Error
			if !errors.As(wrapped, &target) {
				t.Fatal("errors.As failed to find *Error")
			}
			if target.Category != category {
				t.Fatalf("Category = %v, want %v", target.Category, category)
			}
			if target.Operation != "operation" {
				t.Fatalf("Operation = %q, want %q", target.Operation, "operation")
			}
			if target.Err != cause {
				t.Fatalf("Err = %v, want %v", target.Err, cause)
			}
		})
	}
}

func TestCoverageWrapNestedCategories(t *testing.T) {
	cause := errors.New("network failure")
	outer := Wrap(ErrPlugin, "captcha", Wrap(ErrMalformedUpstream, "decode", cause))

	if !errors.Is(outer, ErrPlugin) {
		t.Fatal("outer category not classified")
	}
	if !errors.Is(outer, ErrMalformedUpstream) {
		t.Fatal("inner category not classified")
	}
	if !errors.Is(outer, cause) {
		t.Fatal("cause not classified")
	}
	if errors.Is(outer, ErrUsage) {
		t.Fatal("unrelated category classified")
	}

	var target *Error
	if !errors.As(outer, &target) {
		t.Fatal("errors.As failed")
	}
	if target.Operation != "captcha" {
		t.Fatalf("Operation = %q, want %q", target.Operation, "captcha")
	}
}
