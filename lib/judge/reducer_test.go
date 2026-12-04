package judge

import (
	"errors"
	"sync"
	"testing"
	"time"

	"encoding/json"

	"github.com/haomingbai/lgc/lib/domain"
)

func pendingRecord(rid string, receivedAt time.Time) JudgeRecord {
	return JudgeRecord{
		RID:        rid,
		Status:     domain.RecordStatus{ID: 0, Type: "Waiting"},
		ReceivedAt: receivedAt,
	}
}

func terminalRecord(rid string, receivedAt time.Time) JudgeRecord {
	return JudgeRecord{
		RID:        rid,
		Status:     domain.RecordStatus{ID: 12, Type: "Accepted", Terminal: true},
		ReceivedAt: receivedAt,
	}
}

func TestReducerSnapshotReplaces(t *testing.T) {
	reducer := NewRecordReducer()
	base := time.Now()
	if err := reducer.ApplySnapshot(pendingRecord("1", base)); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	terminal := terminalRecord("1", base.Add(time.Second))
	terminal.Judge.Score = 100
	terminal.Compile.Message = "ok"
	if err := reducer.ApplySnapshot(terminal); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	got := reducer.Snapshot()
	if got.Status.ID != 12 || !got.Status.Terminal {
		t.Fatalf("status = %+v", got.Status)
	}
	if got.Judge.Score != 100 || got.Compile.Message != "ok" {
		t.Fatalf("record = %+v", got)
	}
}

func TestReducerTerminalNeverRegresses(t *testing.T) {
	reducer := NewRecordReducer()
	base := time.Now()
	if err := reducer.ApplySnapshot(terminalRecord("1", base)); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	regressive := pendingRecord("1", base.Add(time.Second))
	regressive.Compile.Message = "late pending snapshot"
	if err := reducer.ApplySnapshot(regressive); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	got := reducer.Snapshot()
	if !got.Status.Terminal || got.Status.ID != 12 {
		t.Fatalf("terminal status regressed: %+v", got.Status)
	}
	if got.Compile.Message == "late pending snapshot" {
		t.Fatal("regressive snapshot replaced terminal fields")
	}

	again := terminalRecord("1", base.Add(2*time.Second))
	again.Judge.Score = 42
	if err := reducer.ApplySnapshot(again); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if score := reducer.Snapshot().Judge.Score; score != 42 {
		t.Fatalf("newer terminal snapshot not applied, score = %d", score)
	}
}

func TestReducerUpdateRules(t *testing.T) {
	reducer := NewRecordReducer()
	base := time.Now()
	snapshot := pendingRecord("1", base)
	snapshot.LanguageID = 34
	snapshot.Judge.Subtasks = []any{map[string]any{"id": float64(1)}}
	if err := reducer.ApplySnapshot(snapshot); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	update := RecordUpdate{
		RID:        "1",
		ReceivedAt: base.Add(time.Second),
		Fields: map[string]json.RawMessage{
			"status":   json.RawMessage("1"),
			"enableO2": json.RawMessage("true"),
			"detail": json.RawMessage(
				`{"judgeResult":{"score":50,"finishedCaseCount":3}}`,
			),
		},
	}
	if err := reducer.ApplyUpdate(update); err != nil {
		t.Fatalf("update: %v", err)
	}
	got := reducer.Snapshot()
	if got.Status.ID != 1 {
		t.Fatalf("status = %d", got.Status.ID)
	}
	if !got.EnableO2 {
		t.Fatal("enableO2 not applied")
	}
	if got.Judge.Score != 50 || got.Judge.FinishedCaseCount != 3 {
		t.Fatalf("judge = %+v", got.Judge)
	}
	if got.LanguageID != domain.LanguageID(34) {
		t.Fatalf("language = %d", got.LanguageID)
	}

	stale := RecordUpdate{
		RID:        "1",
		ReceivedAt: base.Add(-time.Second),
		Fields: map[string]json.RawMessage{
			"status": json.RawMessage("2"),
		},
	}
	if err := reducer.ApplyUpdate(stale); err != nil {
		t.Fatalf("stale update: %v", err)
	}
	if status := reducer.Snapshot().Status.ID; status != 1 {
		t.Fatalf("stale update overwrote status: %d", status)
	}
}

func TestReducerUpdateCannotRegressTerminalStatus(t *testing.T) {
	reducer := NewRecordReducer()
	base := time.Now()
	if err := reducer.ApplySnapshot(terminalRecord("1", base)); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	update := RecordUpdate{
		RID:        "1",
		ReceivedAt: base.Add(time.Second),
		Fields: map[string]json.RawMessage{
			"status": json.RawMessage("0"),
		},
	}
	if err := reducer.ApplyUpdate(update); err != nil {
		t.Fatalf("update: %v", err)
	}
	got := reducer.Snapshot()
	if !got.Status.Terminal || got.Status.ID != 12 {
		t.Fatalf("terminal status regressed: %+v", got.Status)
	}
}

func TestReducerRejectsOtherRID(t *testing.T) {
	reducer := NewRecordReducer()
	base := time.Now()
	if err := reducer.ApplySnapshot(pendingRecord("1", base)); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	err := reducer.ApplyUpdate(RecordUpdate{
		RID:        "2",
		ReceivedAt: base.Add(time.Second),
		Fields: map[string]json.RawMessage{
			"status": json.RawMessage("1"),
		},
	})
	if !errors.Is(err, domain.ErrMalformedUpstream) {
		t.Fatalf("update error = %v", err)
	}
	if err := reducer.ApplySnapshot(pendingRecord("2", base.Add(time.Second))); !errors.Is(
		err, domain.ErrMalformedUpstream,
	) {
		t.Fatalf("snapshot error = %v", err)
	}
	if rid := reducer.Snapshot().RID; rid != "1" {
		t.Fatalf("RID = %q", rid)
	}
}

func TestReducerEmptyAdoptsUpdateRID(t *testing.T) {
	reducer := NewRecordReducer()
	err := reducer.ApplyUpdate(RecordUpdate{
		RID:        "9",
		ReceivedAt: time.Now(),
		Fields: map[string]json.RawMessage{
			"status": json.RawMessage("0"),
		},
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if rid := reducer.Snapshot().RID; rid != "9" {
		t.Fatalf("RID = %q", rid)
	}
}

func TestReducerSnapshotIsolation(t *testing.T) {
	reducer := NewRecordReducer()
	snapshot := pendingRecord("1", time.Now())
	snapshot.Judge.Subtasks = []any{
		map[string]any{"id": float64(1), "score": float64(100)},
	}
	if err := reducer.ApplySnapshot(snapshot); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	first := reducer.Snapshot()
	subtask, ok := first.Judge.Subtasks[0].(map[string]any)
	if !ok {
		t.Fatalf("subtask type = %T", first.Judge.Subtasks[0])
	}
	subtask["score"] = float64(0)
	second := reducer.Snapshot()
	subtask, ok = second.Judge.Subtasks[0].(map[string]any)
	if !ok {
		t.Fatalf("subtask type = %T", second.Judge.Subtasks[0])
	}
	if score, _ := subtask["score"].(float64); score != 100 {
		t.Fatalf("internal state was mutated, score = %v", subtask["score"])
	}
}

func TestReducerConcurrentAccess(t *testing.T) {
	reducer := NewRecordReducer()
	base := time.Now()
	var wait sync.WaitGroup
	for i := 0; i < 8; i++ {
		wait.Add(1)
		go func(index int) {
			defer wait.Done()
			for step := 0; step < 50; step++ {
				switch index % 3 {
				case 0:
					_ = reducer.ApplySnapshot(
						terminalRecord("1", base.Add(time.Duration(step)*time.Millisecond)),
					)
				case 1:
					_ = reducer.ApplyUpdate(RecordUpdate{
						RID:        "1",
						ReceivedAt: base.Add(time.Duration(step) * time.Millisecond),
						Fields: map[string]json.RawMessage{
							"score": json.RawMessage("10"),
						},
					})
				default:
					_ = reducer.Snapshot()
				}
			}
		}(i)
	}
	wait.Wait()
	if record := reducer.Snapshot(); record.RID != "1" {
		t.Fatalf("RID = %q", record.RID)
	}
}
