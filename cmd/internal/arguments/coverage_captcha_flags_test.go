package arguments

import (
	"errors"
	"testing"

	"github.com/haomingbai/lgc/lib/domain"
)

func TestCoverageCaptchaStrategyAndProviderFlags(t *testing.T) {
	t.Parallel()

	reader := NewReader()
	inv, err := reader.Read([]string{
		"config", "show",
		"--captcha-strategy", "round_robin",
		"--captcha-providers", "lgc.captcha.ocr",
		"--captcha-providers", "lgc.captcha.multimodal",
		"--captcha-retries", "3",
	})
	if err != nil {
		t.Fatalf("Read valid strategy flags: %v", err)
	}
	if inv.CaptchaStrategy != "round_robin" || !inv.CaptchaStrategySet {
		t.Fatalf("CaptchaStrategy = %q (%v)", inv.CaptchaStrategy, inv.CaptchaStrategySet)
	}
	if len(inv.CaptchaProviders) != 2 || !inv.CaptchaProvidersSet {
		t.Fatalf("CaptchaProviders = %v (%v)", inv.CaptchaProviders, inv.CaptchaProvidersSet)
	}
	if inv.CaptchaRetries != 3 || !inv.CaptchaRetriesSet {
		t.Fatalf("CaptchaRetries = %d (%v)", inv.CaptchaRetries, inv.CaptchaRetriesSet)
	}

	invalidCases := [][]string{
		{"config", "show", "--captcha-strategy", "  "},
		{"config", "show", "--captcha-providers", "  "},
		{"config", "show", "--captcha-retries", "-1"},
	}
	for _, args := range invalidCases {
		if _, err := reader.Read(args); !errors.Is(err, domain.ErrUsage) {
			t.Errorf("Read(%v) = %v, want ErrUsage", args, err)
		}
	}
}

func TestCoverageOCRAndMultimodalFlags(t *testing.T) {
	t.Parallel()

	reader := NewReader()
	inv, err := reader.Read([]string{
		"config", "show",
		"--captcha-ocr-base-url", "https://api.deepseek.com",
		"--captcha-ocr-api", "deepseek",
		"--captcha-ocr-purpose", "rich_layout_recognition",
		"--captcha-ocr-api-key", "sk-ocr-key",
		"--captcha-ocr-retries", "2",
		"--captcha-multimodal-base-url", "https://api.deepseek.com",
		"--captcha-multimodal-api", "responses",
		"--captcha-multimodal-model", "deepseek-flash",
		"--captcha-multimodal-api-key", "sk-mm-key",
		"--captcha-multimodal-thinking",
		"--captcha-multimodal-retries", "4",
	})
	if err != nil {
		t.Fatalf("Read valid OCR/multimodal flags: %v", err)
	}
	if !inv.CaptchaOCRBaseURLSet || inv.CaptchaOCRBaseURL != "https://api.deepseek.com" {
		t.Fatalf("OCRBaseURL = %q (%v)", inv.CaptchaOCRBaseURL, inv.CaptchaOCRBaseURLSet)
	}
	if !inv.CaptchaOCRAPISet || inv.CaptchaOCRAPI != "deepseek" {
		t.Fatalf("OCRAPI = %q (%v)", inv.CaptchaOCRAPI, inv.CaptchaOCRAPISet)
	}
	if !inv.CaptchaOCRPurposeSet || inv.CaptchaOCRPurpose != "rich_layout_recognition" {
		t.Fatalf("OCRPurpose = %q (%v)", inv.CaptchaOCRPurpose, inv.CaptchaOCRPurposeSet)
	}
	if !inv.CaptchaOCRAPIKeySet || inv.CaptchaOCRAPIKey != "sk-ocr-key" {
		t.Fatalf("OCRAPIKey = %q (%v)", inv.CaptchaOCRAPIKey, inv.CaptchaOCRAPIKeySet)
	}
	if !inv.CaptchaOCRRetriesSet || inv.CaptchaOCRRetries != 2 {
		t.Fatalf("OCRRetries = %d (%v)", inv.CaptchaOCRRetries, inv.CaptchaOCRRetriesSet)
	}
	if !inv.CaptchaMultimodalBaseURLSet || inv.CaptchaMultimodalBaseURL != "https://api.deepseek.com" {
		t.Fatalf("MultimodalBaseURL = %q (%v)", inv.CaptchaMultimodalBaseURL, inv.CaptchaMultimodalBaseURLSet)
	}
	if !inv.CaptchaMultimodalAPISet || inv.CaptchaMultimodalAPI != "responses" {
		t.Fatalf("MultimodalAPI = %q (%v)", inv.CaptchaMultimodalAPI, inv.CaptchaMultimodalAPISet)
	}
	if !inv.CaptchaModelSet || inv.CaptchaModel != "deepseek-flash" {
		t.Fatalf("CaptchaModel = %q (%v)", inv.CaptchaModel, inv.CaptchaModelSet)
	}
	if !inv.CaptchaMultimodalAPIKeySet || inv.CaptchaMultimodalAPIKey != "sk-mm-key" {
		t.Fatalf("CaptchaMultimodalAPIKey = %q (%v)", inv.CaptchaMultimodalAPIKey, inv.CaptchaMultimodalAPIKeySet)
	}
	if !inv.CaptchaThinkingSet || !inv.CaptchaThinking {
		t.Fatalf("CaptchaThinking = %v (%v)", inv.CaptchaThinking, inv.CaptchaThinkingSet)
	}
	if !inv.CaptchaMultimodalRetriesSet || inv.CaptchaMultimodalRetries != 4 {
		t.Fatalf("MultimodalRetries = %d (%v)", inv.CaptchaMultimodalRetries, inv.CaptchaMultimodalRetriesSet)
	}

	invalidCases := [][]string{
		{"config", "show", "--captcha-ocr-base-url", "  "},
		{"config", "show", "--captcha-ocr-api", "  "},
		{"config", "show", "--captcha-ocr-purpose", "  "},
		{"config", "show", "--captcha-ocr-api-key", "  "},
		{"config", "show", "--captcha-ocr-retries", "-1"},
		{"config", "show", "--captcha-multimodal-base-url", "  "},
		{"config", "show", "--captcha-multimodal-api", "  "},
		{"config", "show", "--captcha-multimodal-model", "  "},
		{"config", "show", "--captcha-multimodal-api-key", "  "},
		{"config", "show", "--captcha-multimodal-retries", "-1"},
	}
	for _, args := range invalidCases {
		if _, err := reader.Read(args); !errors.Is(err, domain.ErrUsage) {
			t.Errorf("Read(%v) = %v, want ErrUsage", args, err)
		}
	}
}
