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
		"--captcha-providers", "lgc.captcha.deepseek_ocr",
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

func TestCoverageDeepSeekOCRAndMultimodalFlags(t *testing.T) {
	t.Parallel()

	reader := NewReader()
	inv, err := reader.Read([]string{
		"config", "show",
		"--captcha-deepseek-ocr-base-url", "https://api.deepseek.com",
		"--captcha-deepseek-ocr-purpose", "rich_layout_recognition",
		"--captcha-deepseek-ocr-api-key-env", "OCR_KEY",
		"--captcha-deepseek-ocr-retries", "2",
		"--captcha-multimodal-base-url", "https://api.deepseek.com",
		"--captcha-multimodal-api", "responses",
		"--captcha-multimodal-model", "deepseek-flash",
		"--captcha-multimodal-api-key-env", "MM_KEY",
		"--captcha-multimodal-thinking",
		"--captcha-multimodal-retries", "4",
	})
	if err != nil {
		t.Fatalf("Read valid OCR/multimodal flags: %v", err)
	}
	if !inv.CaptchaDeepSeekOCRBaseURLSet || inv.CaptchaDeepSeekOCRBaseURL != "https://api.deepseek.com" {
		t.Fatalf("DeepSeekOCRBaseURL = %q (%v)", inv.CaptchaDeepSeekOCRBaseURL, inv.CaptchaDeepSeekOCRBaseURLSet)
	}
	if !inv.CaptchaDeepSeekOCRPurposeSet || inv.CaptchaDeepSeekOCRPurpose != "rich_layout_recognition" {
		t.Fatalf("DeepSeekOCRPurpose = %q (%v)", inv.CaptchaDeepSeekOCRPurpose, inv.CaptchaDeepSeekOCRPurposeSet)
	}
	if !inv.CaptchaDeepSeekOCRAPIKeyEnvSet || inv.CaptchaDeepSeekOCRAPIKeyEnv != "OCR_KEY" {
		t.Fatalf("DeepSeekOCRAPIKeyEnv = %q (%v)", inv.CaptchaDeepSeekOCRAPIKeyEnv, inv.CaptchaDeepSeekOCRAPIKeyEnvSet)
	}
	if !inv.CaptchaDeepSeekOCRRetriesSet || inv.CaptchaDeepSeekOCRRetries != 2 {
		t.Fatalf("DeepSeekOCRRetries = %d (%v)", inv.CaptchaDeepSeekOCRRetries, inv.CaptchaDeepSeekOCRRetriesSet)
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
	if !inv.CaptchaAPIKeyEnvSet || inv.CaptchaAPIKeyEnv != "MM_KEY" {
		t.Fatalf("CaptchaAPIKeyEnv = %q (%v)", inv.CaptchaAPIKeyEnv, inv.CaptchaAPIKeyEnvSet)
	}
	if !inv.CaptchaThinkingSet || !inv.CaptchaThinking {
		t.Fatalf("CaptchaThinking = %v (%v)", inv.CaptchaThinking, inv.CaptchaThinkingSet)
	}
	if !inv.CaptchaMultimodalRetriesSet || inv.CaptchaMultimodalRetries != 4 {
		t.Fatalf("MultimodalRetries = %d (%v)", inv.CaptchaMultimodalRetries, inv.CaptchaMultimodalRetriesSet)
	}

	invalidCases := [][]string{
		{"config", "show", "--captcha-deepseek-ocr-base-url", "  "},
		{"config", "show", "--captcha-deepseek-ocr-purpose", "  "},
		{"config", "show", "--captcha-deepseek-ocr-api-key-env", "1BAD"},
		{"config", "show", "--captcha-deepseek-ocr-retries", "-1"},
		{"config", "show", "--captcha-multimodal-base-url", "  "},
		{"config", "show", "--captcha-multimodal-api", "  "},
		{"config", "show", "--captcha-multimodal-model", "  "},
		{"config", "show", "--captcha-multimodal-api-key-env", "1BAD"},
		{"config", "show", "--captcha-multimodal-retries", "-1"},
	}
	for _, args := range invalidCases {
		if _, err := reader.Read(args); !errors.Is(err, domain.ErrUsage) {
			t.Errorf("Read(%v) = %v, want ErrUsage", args, err)
		}
	}
}
