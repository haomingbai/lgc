# CAPTCHA OCR Roadmap

## Current Architecture

Both remote CAPTCHA plugins now decouple CAPTCHA OCR orchestration (challenge
validation, deadline/retry backoff, and answer normalization) from vendor wire
protocols:

- `lgc.captcha.multimodal` (`plugin/captcha/multimodal`) uses `ModelProvider`
  with `chat_completions`, `responses`, and `anthropics` implementations
  selectable via `--captcha-multimodal-api`.
- `lgc.captcha.ocr` (`plugin/captcha/ocr`) uses `OCRProvider` with the
  `deepseek` backend (`/v1/tools/ocr`) selectable via `--captcha-ocr-api` and
  configured via `--captcha-ocr-*` flags.

## Planned Extensions

1. **Support Additional OCR Backends in `lgc.captcha.ocr`**:
   - Add more `OCRProvider` implementations behind `--captcha-ocr-api` / `"api"`
     (for example, PaddleOCR, Tesseract HTTP services, or other hosted OCR
     APIs) without modifying `Solver.Solve`, retry/backoff, or answer
     normalization.
   - Allow backend-specific endpoint path resolution from `base_url` when
     `endpoint` is omitted, matching the pattern in `multimodal`.
2. **Optional Shared Transport Helpers**:
   - Extract bounded response reading, transient HTTP status classification, and
     exponential backoff into `plugin/internal/` if additional HTTP CAPTCHA
     plugins are introduced.
