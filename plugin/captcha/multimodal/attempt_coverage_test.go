package multimodal

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

type captchaFailingReader struct{}

func (captchaFailingReader) Read([]byte) (int, error) {
	return 0, errors.New("read boom")
}

func TestCoverageAttemptRejectsInvalidEndpoint(t *testing.T) {
	solver := &Solver{
		config: Config{Endpoint: "http://[::1"},
		client: http.DefaultClient,
	}
	_, retryable, err := solver.attempt(context.Background(), []byte("{}"))
	if err == nil {
		t.Fatal("attempt accepted an invalid endpoint")
	}
	if !strings.Contains(err.Error(), "build model request") {
		t.Fatalf("error = %v, want build diagnostic", err)
	}
	if retryable {
		t.Fatal("invalid endpoint must not be retryable")
	}
}

func TestCoverageImageMediaType(t *testing.T) {
	cases := []struct {
		name    string
		raw     string
		want    string
		wantErr bool
	}{
		{"parameterized png", "image/png; charset=binary", "image/png", false},
		{"invalid parameter", "image/jpeg; charset", "", true},
		{"not an image", "text/plain", "", true},
		{"missing type", "   ", "", true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			mediaType, err := imageMediaType(testCase.raw)
			if testCase.wantErr {
				if err == nil {
					t.Fatalf("imageMediaType(%q) = %q, want error", testCase.raw, mediaType)
				}
				return
			}
			if err != nil {
				t.Fatalf("imageMediaType(%q): %v", testCase.raw, err)
			}
			if mediaType != testCase.want {
				t.Fatalf("imageMediaType(%q) = %q, want %q", testCase.raw, mediaType, testCase.want)
			}
		})
	}
}

func TestCoverageReadBounded(t *testing.T) {
	payload, exceeded, err := readBounded(strings.NewReader("abcd"), 4)
	if err != nil || exceeded {
		t.Fatalf("readBounded exact: payload %q exceeded %v err %v", payload, exceeded, err)
	}
	if string(payload) != "abcd" {
		t.Fatalf("payload = %q", payload)
	}

	payload, exceeded, err = readBounded(strings.NewReader("abcde"), 4)
	if err != nil {
		t.Fatalf("readBounded over: %v", err)
	}
	if !exceeded || payload != nil {
		t.Fatalf("readBounded over: payload %q exceeded %v", payload, exceeded)
	}

	if _, _, err := readBounded(captchaFailingReader{}, 16); err == nil {
		t.Fatal("readBounded swallowed a reader failure")
	}
}

func TestCoverageWaitBackoffHonorsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	start := time.Now()
	if err := waitBackoff(ctx, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("waitBackoff = %v, want context canceled", err)
	}
	if err := waitBackoff(ctx, 40); !errors.Is(err, context.Canceled) {
		t.Fatalf("waitBackoff with capped delay = %v, want context canceled", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("waitBackoff with canceled context took %v", elapsed)
	}
}

func TestCoverageContextCausePrecedence(t *testing.T) {
	parentCtx, parentCancel := context.WithCancel(context.Background())
	parentCancel()
	runCtx, runCancel := context.WithTimeout(context.Background(), time.Hour)
	defer runCancel()

	if err := contextCause(parentCtx, runCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("contextCause(parent canceled) = %v, want parent error", err)
	}

	if err := contextCause(context.Background(), parentCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("contextCause(run canceled) = %v, want run error", err)
	}
}

func TestCoverageExtractAnswerForms(t *testing.T) {
	accepted := map[string]string{
		"object":        `{"answer":"a1b2"}`,
		"code fence":    "```json\n{\"answer\":\"a1b2\"}\n```",
		"trailing text": `{"answer":"a1b2"} extra`,
		"plain line":    "  a1b2  ",
	}
	for name, content := range accepted {
		t.Run(name, func(t *testing.T) {
			answer, err := extractAnswer(content, 64)
			if err != nil {
				t.Fatalf("extractAnswer(%q): %v", content, err)
			}
			if answer != "a1b2" {
				t.Fatalf("answer = %q, want a1b2", answer)
			}
		})
	}

	rejected := map[string]string{
		"blank object":    `{"answer":"   "}`,
		"blank line":      "ab\n\ncd",
		"prose":           "The answer is a1b2",
		"array":           `["a1b2"]`,
		"escaped newline": `{"answer":"ab\ncd"}`,
		"oversized":       strings.Repeat("a", 65),
	}
	for name, content := range rejected {
		t.Run(name, func(t *testing.T) {
			if _, err := extractAnswer(content, 64); err == nil {
				t.Fatalf("extractAnswer(%q) was accepted", content)
			}
		})
	}
}

func TestCoverageTransientStatusClassification(t *testing.T) {
	for _, code := range []int{
		http.StatusTooManyRequests,
		http.StatusInternalServerError,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout,
	} {
		if !transientStatus(code) {
			t.Errorf("transientStatus(%d) = false, want true", code)
		}
	}
	for _, code := range []int{
		http.StatusOK,
		http.StatusBadRequest,
		http.StatusUnauthorized,
		http.StatusForbidden,
		http.StatusNotFound,
		http.StatusUnprocessableEntity,
	} {
		if transientStatus(code) {
			t.Errorf("transientStatus(%d) = true, want false", code)
		}
	}
}
