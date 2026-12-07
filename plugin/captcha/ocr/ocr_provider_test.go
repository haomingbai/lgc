package ocr

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/port"
	"github.com/haomingbai/lgc/plugin/internal/pluginutil"
)

type stubOCRProvider struct {
	rawText string
}

func (s stubOCRProvider) Recognize(context.Context, OCRRequest) (string, bool, error) {
	return s.rawText, false, nil
}

func TestSolverDecoupledOCRProvider(t *testing.T) {
	t.Parallel()

	solver := &Solver{
		config: Config{
			Timeout:        time.Second,
			MaxAnswerBytes: 32,
			Purpose:        defaultPurpose,
		},
		ocrProvider: stubOCRProvider{rawText: "  aB34 \n"},
	}
	answer, err := solver.Solve(context.Background(), domain.CaptchaChallenge{
		Image:     []byte("img"),
		MediaType: "image/png",
	})
	if err != nil || answer != "aB34" {
		t.Fatalf("Solve = (%q, %v), want (aB34, nil)", answer, err)
	}
}

func TestOCRAPIValidation(t *testing.T) {
	t.Parallel()

	provider := NewProvider()
	if err := provider.ValidateConfig(port.ProviderConfig{
		"base_url": pluginutil.MarshalRaw("https://api.deepseek.com"),
		"api":      pluginutil.MarshalRaw("unknown_ocr"),
		"api_key":  pluginutil.MarshalRaw("key"),
	}); err == nil {
		t.Fatal("ValidateConfig accepted unsupported ocr api")
	}

	if _, err := newOCRProvider(Config{API: "unknown_ocr"}, http.DefaultClient); err == nil {
		t.Fatal("newOCRProvider accepted unsupported ocr api")
	}
}
