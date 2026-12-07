package ocr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"time"
)

func decodeOCRText(payload []byte) (string, error) {
	var decoded ocrResponse
	if err := json.Unmarshal(payload, &decoded); err != nil {
		return "", errors.New("ocr response is malformed")
	}
	if len(decoded.Pages) == 0 {
		return "", errors.New("ocr response contains no pages")
	}
	if len(decoded.Pages) > 1 {
		return "", errors.New("ocr response contains multiple pages")
	}
	if decoded.Pages[0].FinishReason == "length" {
		return "", errors.New("ocr response was truncated")
	}
	return decoded.Pages[0].Text, nil
}

func buildMultipartRequest(purpose, mediaType string, image []byte) ([]byte, string, error) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	if err := writer.WriteField("purpose", purpose); err != nil {
		return nil, "", errors.New("encode ocr purpose field")
	}

	header := make(textproto.MIMEHeader)
	header.Set(
		"Content-Disposition",
		fmt.Sprintf(`form-data; name="file"; filename="%s"`, imageFilename(mediaType)),
	)
	header.Set("Content-Type", mediaType)
	part, err := writer.CreatePart(header)
	if err != nil {
		return nil, "", errors.New("create ocr file part")
	}
	if _, err := part.Write(image); err != nil {
		return nil, "", errors.New("write ocr image bytes")
	}
	if err := writer.Close(); err != nil {
		return nil, "", errors.New("finalize ocr request body")
	}
	return body.Bytes(), writer.FormDataContentType(), nil
}

func imageFilename(mediaType string) string {
	switch mediaType {
	case "image/png":
		return "challenge.png"
	case "image/jpeg":
		return "challenge.jpg"
	case "image/webp":
		return "challenge.webp"
	case "image/gif":
		return "challenge.gif"
	case "image/bmp":
		return "challenge.bmp"
	case "image/tiff":
		return "challenge.tiff"
	default:
		return "challenge.bin"
	}
}

func imageMediaType(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("challenge media type is missing")
	}
	parsed, _, err := mime.ParseMediaType(raw)
	if err != nil {
		return "", errors.New("challenge media type is invalid")
	}
	if !strings.HasPrefix(parsed, "image/") {
		return "", errors.New("challenge is not an image")
	}
	return parsed, nil
}

func readBounded(reader io.Reader, limit int64) ([]byte, bool, error) {
	payload, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(payload)) > limit {
		return nil, true, nil
	}
	return payload, false, nil
}

func transientStatus(code int) bool {
	switch code {
	case http.StatusTooManyRequests,
		http.StatusInternalServerError,
		http.StatusBadGateway,
		http.StatusServiceUnavailable,
		http.StatusGatewayTimeout:
		return true
	default:
		return false
	}
}

func waitBackoff(ctx context.Context, attempt int) error {
	delay := backoffBase << (attempt - 1)
	if delay > backoffCap || delay <= 0 {
		delay = backoffCap
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
