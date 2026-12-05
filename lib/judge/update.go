package judge

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/haomingbai/lgc/lib/domain"
)

// Field keys accepted in RecordUpdate.Fields. A provider may deliver the
// record object's top-level keys or an explicitly nested detail key.
type compilePatch struct {
	success *bool
	message *string
	o2      *bool
}

type judgePatch struct {
	finishedCaseCount *int
	status            *int
	time              *int
	memory            *int
	score             *int
	subtasks          *[]any
}

type recordPatch struct {
	rid      string
	status   *int
	language *int
	enableO2 *bool
	compile  *compilePatch
	judge    *judgePatch
}

type compileUpdate struct {
	Success *bool   `json:"success"`
	Message *string `json:"message"`
	Opt2    *bool   `json:"opt2"`
}

type judgeUpdate struct {
	FinishedCaseCount *int            `json:"finishedCaseCount"`
	Status            *int            `json:"status"`
	Time              *int            `json:"time"`
	Memory            *int            `json:"memory"`
	Score             *int            `json:"score"`
	Subtasks          json.RawMessage `json:"subtasks"`
}

func parseRecordUpdate(update RecordUpdate) (recordPatch, error) {
	rid := strings.TrimSpace(update.RID)
	if rid == "" {
		return recordPatch{}, errMissingRID
	}
	patch := recordPatch{rid: rid}
	// Fields is a map, but aliases such as "detail" and "judgeResult" may both
	// be present. Sorting the keys gives every payload one fixed merge order:
	// later keys override fields supplied by earlier ones.
	keys := sortedFieldKeys(update.Fields)
	for _, key := range keys {
		value := bytes.TrimSpace(update.Fields[key])
		if len(value) == 0 {
			continue
		}
		if err := applyUpdateField(&patch, key, value); err != nil {
			return recordPatch{}, err
		}
	}
	return patch, nil
}

func sortedFieldKeys(fields map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func applyUpdateField(patch *recordPatch, key string, value []byte) error {
	switch key {
	case "id":
		return verifyUpdateID(patch.rid, value)
	case "status":
		number, err := decodeInt(value)
		if err != nil {
			return fmt.Errorf("decode status: %w", err)
		}
		patch.status = &number
	case "language":
		number, err := decodeInt(value)
		if err != nil {
			return fmt.Errorf("decode language: %w", err)
		}
		patch.language = &number
	case "enableO2":
		var enabled bool
		if err := json.Unmarshal(value, &enabled); err != nil {
			return fmt.Errorf("decode enableO2: %w", err)
		}
		patch.enableO2 = &enabled
	case "detail":
		return applyDetailUpdate(patch, value)
	case "compileResult", "detail.compileResult":
		return applyCompileUpdate(patch, value)
	case "judgeResult", "detail.judgeResult":
		return applyJudgeUpdate(patch, value)
	}
	return nil
}

func verifyUpdateID(expectedRID string, value []byte) error {
	id, err := decodeIdentifier(value)
	if err != nil {
		return fmt.Errorf("decode id: %w", err)
	}
	if id != "" && id != expectedRID {
		return errRecordIDMismatch
	}
	return nil
}

func applyDetailUpdate(patch *recordPatch, value []byte) error {
	var detail struct {
		CompileResult *compileUpdate `json:"compileResult"`
		JudgeResult   *judgeUpdate   `json:"judgeResult"`
	}
	if err := json.Unmarshal(value, &detail); err != nil {
		return fmt.Errorf("decode detail: %w", err)
	}
	if detail.CompileResult != nil {
		patch.compile = mergeCompilePatch(
			patch.compile, compilePatchFrom(detail.CompileResult),
		)
	}
	if detail.JudgeResult == nil {
		return nil
	}
	judge, err := judgePatchFrom(detail.JudgeResult)
	if err != nil {
		return fmt.Errorf("decode judge result: %w", err)
	}
	patch.judge = mergeJudgePatch(patch.judge, judge)
	return nil
}

func applyCompileUpdate(patch *recordPatch, value []byte) error {
	var payload compileUpdate
	if err := json.Unmarshal(value, &payload); err != nil {
		return fmt.Errorf("decode compile result: %w", err)
	}
	patch.compile = mergeCompilePatch(patch.compile, compilePatchFrom(&payload))
	return nil
}

func applyJudgeUpdate(patch *recordPatch, value []byte) error {
	var payload judgeUpdate
	if err := json.Unmarshal(value, &payload); err != nil {
		return fmt.Errorf("decode judge result: %w", err)
	}
	judge, err := judgePatchFrom(&payload)
	if err != nil {
		return fmt.Errorf("decode judge result: %w", err)
	}
	patch.judge = mergeJudgePatch(patch.judge, judge)
	return nil
}

func compilePatchFrom(update *compileUpdate) *compilePatch {
	return &compilePatch{
		success: update.Success,
		message: update.Message,
		o2:      update.Opt2,
	}
}

func judgePatchFrom(update *judgeUpdate) (*judgePatch, error) {
	patch := &judgePatch{
		finishedCaseCount: update.FinishedCaseCount,
		status:            update.Status,
		time:              update.Time,
		memory:            update.Memory,
		score:             update.Score,
	}
	raw := bytes.TrimSpace(update.Subtasks)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return patch, nil
	}
	var subtasks []any
	if err := json.Unmarshal(raw, &subtasks); err != nil {
		return nil, fmt.Errorf("decode subtasks: %w", err)
	}
	if subtasks == nil {
		subtasks = []any{}
	}
	patch.subtasks = &subtasks
	return patch, nil
}

func mergeCompilePatch(dst, src *compilePatch) *compilePatch {
	if dst == nil {
		return src
	}
	if src == nil {
		return dst
	}
	if src.success != nil {
		dst.success = src.success
	}
	if src.message != nil {
		dst.message = src.message
	}
	if src.o2 != nil {
		dst.o2 = src.o2
	}
	return dst
}

func mergeJudgePatch(dst, src *judgePatch) *judgePatch {
	if dst == nil {
		return src
	}
	if src == nil {
		return dst
	}
	if src.finishedCaseCount != nil {
		dst.finishedCaseCount = src.finishedCaseCount
	}
	if src.status != nil {
		dst.status = src.status
	}
	if src.time != nil {
		dst.time = src.time
	}
	if src.memory != nil {
		dst.memory = src.memory
	}
	if src.score != nil {
		dst.score = src.score
	}
	if src.subtasks != nil {
		dst.subtasks = src.subtasks
	}
	return dst
}

func applyRecordPatch(record *JudgeRecord, patch recordPatch) {
	if patch.status != nil && !record.Status.Terminal {
		if *patch.status != record.Status.ID {
			record.Status = domain.RecordStatus{ID: *patch.status}
		}
	}
	if patch.language != nil {
		record.LanguageID = domain.LanguageID(*patch.language)
	}
	if patch.enableO2 != nil {
		record.EnableO2 = *patch.enableO2
	}
	if patch.compile != nil {
		if patch.compile.success != nil {
			record.Compile.Success = *patch.compile.success
		}
		if patch.compile.message != nil {
			record.Compile.Message = *patch.compile.message
		}
		if patch.compile.o2 != nil {
			record.Compile.O2 = *patch.compile.o2
		}
	}
	if patch.judge != nil {
		if patch.judge.finishedCaseCount != nil {
			record.Judge.FinishedCaseCount = *patch.judge.finishedCaseCount
		}
		if patch.judge.status != nil {
			record.Judge.Status = *patch.judge.status
		}
		if patch.judge.time != nil {
			record.Judge.Time = *patch.judge.time
		}
		if patch.judge.memory != nil {
			record.Judge.Memory = *patch.judge.memory
		}
		if patch.judge.score != nil {
			record.Judge.Score = *patch.judge.score
		}
		if patch.judge.subtasks != nil {
			record.Judge.Subtasks = cloneSubtasks(*patch.judge.subtasks)
		}
	}
}
