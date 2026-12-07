# CAPTCHA OCR Refactoring Roadmap

## Background

`lgc.captcha.multimodal` now separates CAPTCHA OCR orchestration (challenge
validation, retry/backoff, and answer extraction) from remote wire protocols
through an internal `ModelProvider` interface supporting `chat_completions`,
`responses`, and `anthropics`.

`lgc.captcha.deepseek_ocr` (`plugin/captcha/deepseekocr`) remains intentionally
unchanged for now and still couples its OCR retry/normalization flow directly
to the `/v1/tools/ocr` HTTP request/response shape.

## Planned Refactoring for DeepSeek OCR

1. **Extract an OCR / Model Client Seam in `deepseekocr`**:
   - Introduce a small internal interface (matching `ModelProvider` in
     `multimodal`) that accepts a normalized image + purpose request and returns
     `(rawText string, retryable bool, err error)`.
   - Keep `Solver.Solve` focused on challenge validation, deadline/retry
     orchestration, and `captcha.NormalizeAnswer`.
2. **Support Multiple OCR Backends or API Versions**:
   - Allow `lgc.captcha.deepseek_ocr` to swap or extend OCR endpoint adapters
     (for example, future DeepSeek OCR API versions or compatible third-party
     hosted OCR endpoints) via configuration and `--captcha-deepseek-ocr-*` CLI
     flags without duplicating retry or normalization logic.
3. **Evaluate Shared Internal CAPTCHA Transport Helpers**:
   - If both `multimodal` and `deepseekocr` continue to share bounded response
     reading, transient HTTP status classification, and exponential backoff,
     extract those pure helpers into a shared internal package under
     `plugin/internal/` once a second consumer is refactored.
