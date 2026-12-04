package judge

import (
	"strings"
	"sync"

	"github.com/haomingbai/lgc/lib/domain"
)

// RecordReducer merges canonical snapshots and advisory updates.
type RecordReducer struct {
	mu      sync.Mutex
	rid     string
	record  JudgeRecord
	hasData bool
}

// NewRecordReducer creates an empty reducer.
func NewRecordReducer() *RecordReducer {
	return &RecordReducer{}
}

// ApplySnapshot applies one canonical record snapshot.
//
// A canonical snapshot replaces prior snapshot-derived fields. A snapshot that
// would move an already terminal record back to a non-terminal status is
// ignored so that a verdict never regresses.
func (r *RecordReducer) ApplySnapshot(record JudgeRecord) error {
	if strings.TrimSpace(record.RID) == "" {
		return domain.Wrap(
			domain.ErrMalformedUpstream, "apply record snapshot", errMissingRID,
		)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.rid != "" && record.RID != r.rid {
		return domain.Wrap(
			domain.ErrMalformedUpstream, "apply record snapshot", errRIDMismatch,
		)
	}
	if r.hasData && r.record.Status.Terminal && !record.Status.Terminal {
		return nil
	}
	r.rid = record.RID
	r.record = cloneRecord(record)
	r.hasData = true
	return nil
}

// ApplyUpdate applies one advisory record update.
//
// Updates for another RID are rejected. An update older than the current
// snapshot is ignored. A terminal status is never overwritten.
func (r *RecordReducer) ApplyUpdate(update RecordUpdate) error {
	patch, err := parseRecordUpdate(update)
	if err != nil {
		return domain.Wrap(
			domain.ErrMalformedUpstream, "apply record update", err,
		)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.rid != "" && patch.rid != r.rid {
		return domain.Wrap(
			domain.ErrMalformedUpstream, "apply record update", errRIDMismatch,
		)
	}
	if r.hasData && !update.ReceivedAt.IsZero() &&
		update.ReceivedAt.Before(r.record.ReceivedAt) {
		return nil
	}
	if r.rid == "" {
		r.rid = patch.rid
	}
	if !r.hasData {
		r.record = JudgeRecord{RID: patch.rid}
		r.hasData = true
	}
	applyRecordPatch(&r.record, patch)
	if update.ReceivedAt.After(r.record.ReceivedAt) {
		r.record.ReceivedAt = update.ReceivedAt
	}
	return nil
}

// Snapshot returns one coherent reduced record.
func (r *RecordReducer) Snapshot() JudgeRecord {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.hasData {
		if r.rid == "" {
			return JudgeRecord{}
		}
		return JudgeRecord{RID: r.rid}
	}
	return cloneRecord(r.record)
}

func cloneRecord(record JudgeRecord) JudgeRecord {
	record.Judge.Subtasks = cloneSubtasks(record.Judge.Subtasks)
	return record
}

func cloneSubtasks(subtasks []any) []any {
	if subtasks == nil {
		return nil
	}
	cloned := make([]any, len(subtasks))
	for index, value := range subtasks {
		cloned[index] = cloneValue(value)
	}
	return cloned
}

func cloneValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		cloned := make(map[string]any, len(typed))
		for key, item := range typed {
			cloned[key] = cloneValue(item)
		}
		return cloned
	case []any:
		cloned := make([]any, len(typed))
		for index, item := range typed {
			cloned[index] = cloneValue(item)
		}
		return cloned
	default:
		return value
	}
}
