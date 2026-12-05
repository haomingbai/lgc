package judge

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/session"
)

func TestCoverageParseRecordUpdateFields(t *testing.T) {
	patch, err := parseRecordUpdate(RecordUpdate{
		RID: "7",
		Fields: map[string]json.RawMessage{
			"id":       json.RawMessage(`" 7 "`),
			"status":   json.RawMessage(`1`),
			"language": json.RawMessage(`27`),
			"enableO2": json.RawMessage(`true`),
			"detail": json.RawMessage(
				`{"compileResult":{"success":true},` +
					`"judgeResult":{"finishedCaseCount":3,"time":5,"memory":6}}`,
			),
			"compileResult": json.RawMessage(`{"message":"no"}`),
			"judgeResult":   json.RawMessage(`{"score":50,"subtasks":[{"id":1}]}`),
			"ignored":       json.RawMessage(`"x"`),
			"empty":         json.RawMessage(` `),
		},
	})
	if err != nil {
		t.Fatalf("parseRecordUpdate: %v", err)
	}
	if patch.rid != "7" {
		t.Fatalf("rid = %q", patch.rid)
	}
	if patch.status == nil || *patch.status != 1 {
		t.Fatalf("status = %v", patch.status)
	}
	if patch.language == nil || *patch.language != 27 {
		t.Fatalf("language = %v", patch.language)
	}
	if patch.enableO2 == nil || !*patch.enableO2 {
		t.Fatalf("enableO2 = %v", patch.enableO2)
	}
	if patch.compile == nil || patch.compile.success == nil || !*patch.compile.success {
		t.Fatalf("compile = %+v", patch.compile)
	}
	if patch.compile.message == nil || *patch.compile.message != "no" {
		t.Fatalf("compile message = %v", patch.compile.message)
	}
	if patch.judge == nil || patch.judge.score == nil || *patch.judge.score != 50 {
		t.Fatalf("judge = %+v", patch.judge)
	}
	if patch.judge.finishedCaseCount == nil || *patch.judge.finishedCaseCount != 3 {
		t.Fatalf("finished cases = %v", patch.judge.finishedCaseCount)
	}
	if patch.judge.subtasks == nil || len(*patch.judge.subtasks) != 1 {
		t.Fatalf("subtasks = %v", patch.judge.subtasks)
	}
}

func TestCoverageParseRecordUpdateMalformedFields(t *testing.T) {
	tests := []struct {
		name string
		key  string
		raw  string
	}{
		{name: "id", key: "id", raw: `"unterminated`},
		{name: "status", key: "status", raw: `"x"`},
		{name: "language", key: "language", raw: `"x"`},
		{name: "enableO2", key: "enableO2", raw: `1`},
		{name: "detail", key: "detail", raw: `42`},
		{name: "detail judge", key: "detail", raw: `{"judgeResult":{"subtasks":42}}`},
		{name: "compileResult", key: "compileResult", raw: `42`},
		{name: "detail.compileResult", key: "detail.compileResult", raw: `42`},
		{name: "judgeResult", key: "judgeResult", raw: `42`},
		{name: "detail.judgeResult", key: "detail.judgeResult", raw: `42`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := parseRecordUpdate(RecordUpdate{
				RID:    "1",
				Fields: map[string]json.RawMessage{test.key: json.RawMessage(test.raw)},
			}); err == nil {
				t.Fatalf("expected an error for %s", test.raw)
			}
		})
	}
}

func TestCoverageParseRecordUpdateIDMismatch(t *testing.T) {
	_, err := parseRecordUpdate(RecordUpdate{
		RID:    "1",
		Fields: map[string]json.RawMessage{"id": json.RawMessage(`2`)},
	})
	if !errors.Is(err, errRecordIDMismatch) {
		t.Fatalf("error = %v", err)
	}
	if _, err := parseRecordUpdate(RecordUpdate{RID: "  "}); !errors.Is(err, errMissingRID) {
		t.Fatalf("empty rid error = %v", err)
	}
}

func TestCoveragePatchMerging(t *testing.T) {
	success := true
	message := "kept"
	if got := mergeCompilePatch(nil, nil); got != nil {
		t.Fatalf("nil merge = %+v", got)
	}
	destination := &compilePatch{success: &success, message: &message}
	if got := mergeCompilePatch(destination, nil); got != destination {
		t.Fatal("nil source should return destination")
	}
	if got := mergeCompilePatch(nil, destination); got != destination {
		t.Fatal("nil destination should return source")
	}
	override := "new"
	merged := mergeCompilePatch(destination, &compilePatch{message: &override})
	if merged.message == nil || *merged.message != "new" {
		t.Fatalf("message = %v", merged.message)
	}
	if merged.success == nil || !*merged.success {
		t.Fatal("existing success was lost")
	}

	first := 1
	second := 2
	judgeDestination := &judgePatch{score: &first}
	if got := mergeJudgePatch(nil, judgeDestination); got != judgeDestination {
		t.Fatal("nil judge destination should return source")
	}
	if got := mergeJudgePatch(judgeDestination, nil); got != judgeDestination {
		t.Fatal("nil judge source should return destination")
	}
	subtasks := []any{"x"}
	mergedJudge := mergeJudgePatch(judgeDestination, &judgePatch{
		score:             &second,
		finishedCaseCount: &first,
		status:            &first,
		time:              &first,
		memory:            &first,
		subtasks:          &subtasks,
	})
	if *mergedJudge.score != 2 || *mergedJudge.finishedCaseCount != 1 ||
		*mergedJudge.status != 1 || *mergedJudge.time != 1 ||
		*mergedJudge.memory != 1 || mergedJudge.subtasks == nil {
		t.Fatalf("merged judge = %+v", mergedJudge)
	}
}

func TestCoverageJudgePatchFrom(t *testing.T) {
	patch, err := judgePatchFrom(&judgeUpdate{})
	if err != nil || patch.subtasks != nil {
		t.Fatalf("empty subtasks: %+v, %v", patch, err)
	}
	patch, err = judgePatchFrom(&judgeUpdate{Subtasks: json.RawMessage(`null`)})
	if err != nil || patch.subtasks != nil {
		t.Fatalf("null subtasks: %+v, %v", patch, err)
	}
	patch, err = judgePatchFrom(&judgeUpdate{Subtasks: json.RawMessage(`[]`)})
	if err != nil || patch.subtasks == nil || len(*patch.subtasks) != 0 {
		t.Fatalf("empty array subtasks: %+v, %v", patch, err)
	}
	patch, err = judgePatchFrom(&judgeUpdate{Subtasks: json.RawMessage(`[`)})
	if err == nil || patch != nil {
		t.Fatalf("malformed subtasks: %+v, %v", patch, err)
	}
	patch, err = judgePatchFrom(&judgeUpdate{Subtasks: json.RawMessage(`[{"a":1}]`)})
	if err != nil || patch.subtasks == nil || len(*patch.subtasks) != 1 {
		t.Fatalf("valid subtasks: %+v, %v", patch, err)
	}
}

func TestCoverageApplyRecordPatch(t *testing.T) {
	record := JudgeRecord{
		Status:     domain.RecordStatus{ID: 12, Terminal: true},
		LanguageID: 1,
		Compile:    CompileResult{Success: true, Message: "old", O2: true},
		Judge:      JudgeResult{Score: 100, Time: 1, Memory: 2, FinishedCaseCount: 3, Status: 4},
	}
	status, language, enabled := 1, 27, false
	success, message, o2 := false, "new", false
	score, judgeStatus, judgeTime, memory, cases := 5, 6, 7, 8, 9
	subtasks := []any{map[string]any{"score": float64(1)}}
	applyRecordPatch(&record, recordPatch{
		status:   &status,
		language: &language,
		enableO2: &enabled,
		compile:  &compilePatch{success: &success, message: &message, o2: &o2},
		judge: &judgePatch{
			score: &score, status: &judgeStatus, time: &judgeTime,
			memory: &memory, finishedCaseCount: &cases, subtasks: &subtasks,
		},
	})
	if record.Status.ID != 12 || !record.Status.Terminal {
		t.Fatalf("terminal status was overwritten: %+v", record.Status)
	}
	if record.LanguageID != 27 || record.EnableO2 {
		t.Fatalf("language/enableO2 = %d/%v", record.LanguageID, record.EnableO2)
	}
	if record.Compile.Success || record.Compile.Message != "new" || record.Compile.O2 {
		t.Fatalf("compile = %+v", record.Compile)
	}
	if record.Judge.Score != 5 || record.Judge.Status != 6 || record.Judge.Time != 7 ||
		record.Judge.Memory != 8 || record.Judge.FinishedCaseCount != 9 {
		t.Fatalf("judge = %+v", record.Judge)
	}
	subtasks[0].(map[string]any)["score"] = float64(99)
	if record.Judge.Subtasks[0].(map[string]any)["score"] != float64(1) {
		t.Fatal("subtasks were not cloned")
	}

	// A non-terminal record adopts the patched status.
	pending := JudgeRecord{}
	applyRecordPatch(&pending, recordPatch{status: &status})
	if pending.Status.ID != 1 {
		t.Fatalf("status = %d", pending.Status.ID)
	}
	// The same status is a no-op.
	pending.Status = domain.RecordStatus{ID: 1}
	applyRecordPatch(&pending, recordPatch{status: &status})
	if pending.Status.ID != 1 {
		t.Fatalf("status = %d", pending.Status.ID)
	}
}

func TestCoverageDecodeIdentifierAndInt(t *testing.T) {
	tests := []struct {
		raw   string
		want  string
		error bool
	}{
		{raw: ``, want: ""},
		{raw: `null`, want: ""},
		{raw: `"  42 "`, want: "42"},
		{raw: `42`, want: "42"},
		{raw: `"unterminated`, error: true},
		{raw: `not-a-number`, error: true},
	}
	for _, test := range tests {
		got, err := decodeIdentifier(json.RawMessage(test.raw))
		if test.error {
			if err == nil {
				t.Fatalf("%s: expected an error", test.raw)
			}
			continue
		}
		if err != nil || got != test.want {
			t.Fatalf("%s: got %q, %v", test.raw, got, err)
		}
	}
	if _, err := decodeInt([]byte(`"x"`)); err == nil {
		t.Fatal("decodeInt should reject a string")
	}
}

func TestCoverageParseRecordDetailVariants(t *testing.T) {
	body := `{"status":200,"data":{"record":{"id":null,"status":0,` +
		`"detail":{"compileResult":{"success":true,"message":"m","opt2":true}}}}}`
	record, err := parseRecord([]byte(body), "1")
	if err != nil {
		t.Fatalf("parseRecord: %v", err)
	}
	if !record.Compile.Success || record.Compile.Message != "m" || !record.Compile.O2 {
		t.Fatalf("compile = %+v", record.Compile)
	}

	body = `{"status":200,"data":{"record":{"status":0,"detail":{"judgeResult":` +
		`{"subtasks":"bad"}}}}}`
	if _, err := parseRecord([]byte(body), "1"); err == nil {
		t.Fatal("expected malformed subtasks error")
	}

	body = `{"status":200,"data":{"record":{"status":0,` +
		`"detail":{"judgeResult":{"time":0,"memory":0,"score":0}}}}}`
	record, err = parseRecord([]byte(body), "1")
	if err != nil {
		t.Fatalf("parseRecord: %v", err)
	}
	if record.Judge.Time != 0 || record.Judge.Memory != 0 || record.Judge.Score != 0 {
		t.Fatalf("judge = %+v", record.Judge)
	}
}

func TestCoverageRouteAndBackoffHelpers(t *testing.T) {
	if validRequestPath("") || validRequestPath("relative") ||
		validRequestPath("//host/path") || validRequestPath("/a\\b") ||
		validRequestPath("/a\r\nb") || validRequestPath("https://example.com/x") {
		t.Fatal("validRequestPath accepted an invalid path")
	}
	if !validRequestPath("/record/1?x=1") {
		t.Fatal("validRequestPath rejected a valid path")
	}
	if siteReferer("") != "" || siteReferer(" https://example.com/ ") != "https://example.com/" {
		t.Fatal("siteReferer mismatch")
	}
	if jitterDuration(0) != 0 || jitterDuration(-time.Second) != 0 {
		t.Fatal("zero/negative jitter should be zero")
	}
	if got := jitterDuration(time.Nanosecond); got != time.Nanosecond {
		t.Fatalf("tiny jitter = %v", got)
	}
	if nextDelay(0, time.Second) != time.Second {
		t.Fatal("zero delay should clamp to maximum")
	}
	observer := &JudgeObserver{}
	if observer.initialDelay() != 10*time.Millisecond {
		t.Fatalf("initialDelay = %v", observer.initialDelay())
	}
	if got := observer.maxDelay(10 * time.Millisecond); got != 80*time.Millisecond {
		t.Fatalf("maxDelay = %v", got)
	}
	observer.policy.MaxPollDelay = time.Millisecond
	if got := observer.maxDelay(time.Second); got != time.Second {
		t.Fatalf("maxDelay below initial = %v", got)
	}
}

func TestCoverageObserverValidation(t *testing.T) {
	var nilObserver *JudgeObserver
	if _, err := nilObserver.Observe(context.Background(), "1"); !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("nil observer error = %v", err)
	}
	observer := &JudgeObserver{}
	if _, err := observer.Observe(context.Background(), "1"); !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("nil session error = %v", err)
	}
	var typedNil *session.LuoguSession
	observer.session = typedNil
	if _, err := observer.Observe(context.Background(), "1"); !errors.Is(err, domain.ErrUnauthenticated) {
		t.Fatalf("typed nil session error = %v", err)
	}
	instance, err := session.NewSession(session.SessionOptions{BaseURL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	t.Cleanup(func() { _ = instance.Close() })
	observer.session = instance
	observer.catalog = nil
	if _, err := observer.Observe(context.Background(), "1"); !errors.Is(err, domain.ErrMalformedUpstream) {
		t.Fatalf("nil catalog error = %v", err)
	}
	if _, err := observer.Observe(context.Background(), "  "); !errors.Is(err, domain.ErrMalformedUpstream) {
		t.Fatalf("empty rid error = %v", err)
	}
}

func TestCoverageCompletionResult(t *testing.T) {
	reducer := NewRecordReducer()
	record, err := completionResult(context.Background(), reducer, "9")
	if !errors.Is(err, domain.ErrJudgeTimeout) || record.RID != "9" {
		t.Fatalf("timeout result = %+v, %v", record, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	record, err = completionResult(ctx, reducer, "9")
	if !errors.Is(err, context.Canceled) || record.RID != "9" {
		t.Fatalf("canceled result = %+v, %v", record, err)
	}
}
