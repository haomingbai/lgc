package judge

import (
	"encoding/json"
	"testing"
)

func TestCoverageParseRecordUpdateAliasOrderIsStable(t *testing.T) {
	fields := map[string]json.RawMessage{
		"detail.judgeResult": json.RawMessage(`{"score":10}`),
		"judgeResult":        json.RawMessage(`{"score":20}`),
		"detail":             json.RawMessage(`{"judgeResult":{"score":30}}`),
	}
	for attempt := 0; attempt < 50; attempt++ {
		patch, err := parseRecordUpdate(RecordUpdate{RID: "1", Fields: fields})
		if err != nil {
			t.Fatalf("parseRecordUpdate: %v", err)
		}
		if patch.judge.score == nil || *patch.judge.score != 20 {
			t.Fatalf("attempt %d: score = %v, want the last sorted alias (20)",
				attempt, patch.judge.score)
		}
	}
}
