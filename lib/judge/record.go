package judge

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/haomingbai/lgc/lib/domain"
)

// recordPayload is the verified data.record shape.
type recordPayload struct {
	ID       json.RawMessage `json:"id"`
	Status   *int            `json:"status"`
	Language int             `json:"language"`
	EnableO2 bool            `json:"enableO2"`
	// The terminal record aggregates score/time/memory at the top level while
	// detail.judgeResult repeats them only for some problems. Both observed
	// shapes are accepted; top-level values are the fallback.
	Score  int           `json:"score"`
	Time   int           `json:"time"`
	Memory int           `json:"memory"`
	Detail *recordDetail `json:"detail"`
}

type recordDetail struct {
	CompileResult *compilePayload `json:"compileResult"`
	JudgeResult   *judgePayload   `json:"judgeResult"`
}

type compilePayload struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Opt2    bool   `json:"opt2"`
}

type judgePayload struct {
	FinishedCaseCount int             `json:"finishedCaseCount"`
	Status            int             `json:"status"`
	Time              int             `json:"time"`
	Memory            int             `json:"memory"`
	Score             int             `json:"score"`
	Subtasks          json.RawMessage `json:"subtasks"`
}

// parseRecord decodes one Lentille record envelope. The top-level status is the
// envelope status; only data.record.status controls observation.
func parseRecord(body []byte, rid string) (JudgeRecord, error) {
	payload, err := decodeRecordEnvelope(body)
	if err != nil {
		return JudgeRecord{}, err
	}
	if err := verifyRecordID(payload.ID, rid); err != nil {
		return JudgeRecord{}, err
	}
	record := JudgeRecord{
		RID:        rid,
		Status:     domain.RecordStatus{ID: *payload.Status},
		LanguageID: domain.LanguageID(payload.Language),
		EnableO2:   payload.EnableO2,
		Judge: JudgeResult{
			Score:  payload.Score,
			Time:   payload.Time,
			Memory: payload.Memory,
		},
		ReceivedAt: time.Now().UTC(),
	}
	if err := applyRecordDetail(&record, payload); err != nil {
		return JudgeRecord{}, err
	}
	return record, nil
}

func decodeRecordEnvelope(body []byte) (*recordPayload, error) {
	if len(bytes.TrimSpace(body)) == 0 {
		return nil, errors.New("empty response body")
	}
	var envelope struct {
		Status   *int   `json:"status"`
		Template string `json:"template"`
		Data     *struct {
			Record *recordPayload `json:"record"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("decode envelope: %w", err)
	}
	if envelope.Template == "error" {
		return nil, errErrorTemplate
	}
	if envelope.Status != nil && *envelope.Status != http.StatusOK {
		return nil, fmt.Errorf("%w: %d", errEnvelopeStatus, *envelope.Status)
	}
	if envelope.Data == nil || envelope.Data.Record == nil {
		return nil, errMissingRecord
	}
	if envelope.Data.Record.Status == nil {
		return nil, errMissingStatus
	}
	return envelope.Data.Record, nil
}

func verifyRecordID(raw json.RawMessage, expectedRID string) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	id, err := decodeIdentifier(raw)
	if err != nil {
		return fmt.Errorf("decode record id: %w", err)
	}
	if id != "" && id != expectedRID {
		return errRecordIDMismatch
	}
	return nil
}

func applyRecordDetail(record *JudgeRecord, payload *recordPayload) error {
	if payload.Detail == nil {
		return nil
	}
	if compile := payload.Detail.CompileResult; compile != nil {
		record.Compile = CompileResult{
			Success: compile.Success,
			Message: compile.Message,
			O2:      compile.Opt2,
		}
	}
	if payload.Detail.JudgeResult == nil {
		return nil
	}
	judgeResult, err := decodeJudgeDetail(payload, payload.Detail.JudgeResult)
	if err != nil {
		return err
	}
	record.Judge = judgeResult
	return nil
}

func decodeJudgeDetail(payload *recordPayload, detail *judgePayload) (JudgeResult, error) {
	result := JudgeResult{
		FinishedCaseCount: detail.FinishedCaseCount,
		Status:            detail.Status,
		Time:              detail.Time,
		Memory:            detail.Memory,
		Score:             detail.Score,
	}
	// Prefer the detailed values when present, but keep the top-level
	// aggregate when the detail section leaves them at zero.
	if result.Time == 0 {
		result.Time = payload.Time
	}
	if result.Memory == 0 {
		result.Memory = payload.Memory
	}
	if result.Score == 0 {
		result.Score = payload.Score
	}
	raw := bytes.TrimSpace(detail.Subtasks)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return result, nil
	}
	var subtasks []any
	if err := json.Unmarshal(raw, &subtasks); err != nil {
		return JudgeResult{}, fmt.Errorf("decode subtasks: %w", err)
	}
	result.Subtasks = subtasks
	return result, nil
}

// decodeIdentifier accepts the numeric or string form of a record identifier.
func decodeIdentifier(raw json.RawMessage) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", nil
	}
	if trimmed[0] == '"' {
		var value string
		if err := json.Unmarshal(trimmed, &value); err != nil {
			return "", err
		}
		return strings.TrimSpace(value), nil
	}
	var number json.Number
	if err := json.Unmarshal(trimmed, &number); err != nil {
		return "", err
	}
	return number.String(), nil
}

func decodeInt(raw []byte) (int, error) {
	var number int
	if err := json.Unmarshal(raw, &number); err != nil {
		return 0, err
	}
	return number, nil
}
