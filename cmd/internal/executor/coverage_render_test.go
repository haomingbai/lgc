package executor

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func covExecutorRender(data any) string {
	var output bytes.Buffer
	executor := NewExecutorWithStreams(&output, nil, nil)
	executor.writeText(data)
	return output.String()
}

func TestCoverageWriteTextLoginAndLogout(t *testing.T) {
	text := covExecutorRender(loginData{Account: "alice", Profile: "default"})
	if !strings.Contains(text, "Logged in as alice (profile default).") {
		t.Fatalf("login text = %q", text)
	}
	if strings.Contains(text, "locked") {
		t.Fatalf("unlocked account printed a lock notice: %q", text)
	}

	text = covExecutorRender(loginData{Account: "alice", Profile: "default", Locked: true})
	if !strings.Contains(text, "The account is locked upstream.") {
		t.Fatalf("locked login text = %q", text)
	}

	text = covExecutorRender(logoutData{Profile: "work"})
	if !strings.Contains(text, "Removed the saved session for profile work.") {
		t.Fatalf("logout text = %q", text)
	}
}

func TestCoverageWriteTextConfigPathAndVersion(t *testing.T) {
	if text := covExecutorRender(configInitData{Path: "/tmp/config.json"}); text !=
		"Wrote the default configuration to /tmp/config.json\n" {
		t.Fatalf("config init text = %q", text)
	}
	if text := covExecutorRender(configPathData{Path: "/tmp/config.json"}); text !=
		"/tmp/config.json\n" {
		t.Fatalf("config path text = %q", text)
	}
	if text := covExecutorRender(versionData{Version: "9.9.9"}); text != "lgc 9.9.9\n" {
		t.Fatalf("version text = %q", text)
	}
}

func TestCoverageWriteTextHelpTrailingNewline(t *testing.T) {
	if text := covExecutorRender(helpData{Text: "no newline"}); text != "no newline\n" {
		t.Fatalf("help text without newline = %q", text)
	}
	if text := covExecutorRender(helpData{Text: "with newline\n"}); text != "with newline\n" {
		t.Fatalf("help text with newline = %q", text)
	}
}

func TestCoverageWriteTextRawMessageAndUnknown(t *testing.T) {
	text := covExecutorRender(json.RawMessage("  {\"key\": true}\n "))
	if text != "{\"key\": true}\n" {
		t.Fatalf("raw message text = %q", text)
	}
	if text := covExecutorRender(struct{ Unknown string }{"x"}); text != "" {
		t.Fatalf("unknown value produced text = %q", text)
	}
}

func TestCoverageWriteTextSubmitAndProblemCases(t *testing.T) {
	text := covExecutorRender(submitData{ProblemID: "P1000", RID: "7", Status: 12})
	if !strings.Contains(text, "Submitted P1000: RID 7") {
		t.Fatalf("submit case text = %q", text)
	}
	text = covExecutorRender(problemData{ID: "P1000", Name: "A+B"})
	if !strings.Contains(text, "P1000: A+B") {
		t.Fatalf("problem case text = %q", text)
	}
}

func TestCoverageRenderSubmitBranches(t *testing.T) {
	var output bytes.Buffer
	renderSubmit(&output, submitData{
		ProblemID: "P1",
		Waiting:   true,
	})
	text := output.String()
	if !strings.Contains(text, "Submission accepted for P1.") {
		t.Fatalf("waiting output = %q", text)
	}
	if !strings.Contains(text, "Judging is still pending") {
		t.Fatalf("waiting output = %q", text)
	}
	if strings.Contains(text, "Verdict") || strings.Contains(text, "Terminal") {
		t.Fatalf("waiting output should return early: %q", text)
	}

	output.Reset()
	renderSubmit(&output, submitData{
		ProblemID: "P2",
		RID:       "42",
		Status:    1,
	})
	text = output.String()
	if !strings.Contains(text, "Submitted P2: RID 42") {
		t.Fatalf("minimal output = %q", text)
	}
	if !strings.Contains(text, "Status: 1") {
		t.Fatalf("minimal output = %q", text)
	}
	if !strings.Contains(text, "Terminal: no") {
		t.Fatalf("minimal output = %q", text)
	}
	if strings.Contains(text, "Compile:") || strings.Contains(text, "Score:") ||
		strings.Contains(text, "Time:") || strings.Contains(text, "Memory:") ||
		strings.Contains(text, "Finished cases:") {
		t.Fatalf("zero values were rendered: %q", text)
	}

	output.Reset()
	renderSubmit(&output, submitData{
		ProblemID:         "P3",
		RID:               "43",
		Verdict:           "Accepted",
		Status:            12,
		Terminal:          true,
		CompileSuccess:    true,
		Score:             100,
		TimeMS:            5,
		MemoryKB:          10,
		FinishedCaseCount: 3,
	})
	text = output.String()
	for _, expected := range []string{
		"Submitted P3: RID 43",
		"Verdict: Accepted (status 12)",
		"Terminal: yes",
		"Compile: success",
		"Score: 100",
		"Time: 5 ms",
		"Memory: 10 KB",
		"Finished cases: 3",
	} {
		if !strings.Contains(text, expected) {
			t.Fatalf("full output misses %q: %q", expected, text)
		}
	}
}

func TestCoverageRenderSubmitCompileErrorAndZeroMetrics(t *testing.T) {
	var output bytes.Buffer
	renderSubmit(&output, submitData{
		ProblemID:      "P4",
		RID:            "44",
		Verdict:        "Compile Error",
		Status:         2,
		Terminal:       true,
		CompileSuccess: false,
		CompileMessage: "  main.cpp:1:1: error: expected ';'\n  ",
		Score:          0,
	})
	text := output.String()
	for _, expected := range []string{
		"Submitted P4: RID 44",
		"Verdict: Compile Error (status 2)",
		"Terminal: yes",
		"Compile: failed",
		"Compile message:\nmain.cpp:1:1: error: expected ';'\n",
		"Score: 0",
	} {
		if !strings.Contains(text, expected) {
			t.Fatalf("compile error output misses %q: %q", expected, text)
		}
	}
	for _, unexpected := range []string{"Compile: success", "Time:", "Memory:", "Finished cases:"} {
		if strings.Contains(text, unexpected) {
			t.Fatalf("compile error output unexpectedly contains %q: %q", unexpected, text)
		}
	}

	output.Reset()
	renderSubmit(&output, submitData{
		ProblemID:         "P5",
		RID:               "45",
		Verdict:           "Wrong Answer",
		Status:            6,
		Terminal:          true,
		CompileSuccess:    true,
		Score:             0,
		TimeMS:            0,
		MemoryKB:          512,
		FinishedCaseCount: 3,
	})
	text = output.String()
	for _, expected := range []string{
		"Verdict: Wrong Answer (status 6)",
		"Terminal: yes",
		"Compile: success",
		"Score: 0",
		"Time: 0 ms",
		"Memory: 512 KB",
		"Finished cases: 3",
	} {
		if !strings.Contains(text, expected) {
			t.Fatalf("wrong answer output misses %q: %q", expected, text)
		}
	}
	if strings.Contains(text, "Compile: failed") || strings.Contains(text, "Compile message:") {
		t.Fatalf("wrong answer output unexpectedly contains compile failure: %q", text)
	}
}

func TestCoverageSubmitDataMarshalJSONZeroMetrics(t *testing.T) {
	ceBytes, err := json.Marshal(submitData{
		ProblemID:      "P4",
		RID:            "44",
		SubmitAccepted: true,
		Status:         2,
		Verdict:        "Compile Error",
		Terminal:       true,
		CompileSuccess: false,
		CompileMessage: "syntax error",
		Score:          0,
	})
	if err != nil {
		t.Fatalf("marshal compile error: %v", err)
	}
	var ceMap map[string]any
	if err := json.Unmarshal(ceBytes, &ceMap); err != nil {
		t.Fatalf("unmarshal compile error: %v", err)
	}
	for _, key := range []string{"compile_success", "compile_message", "score", "time_ms", "memory_kb", "finished_case_count"} {
		if _, ok := ceMap[key]; !ok {
			t.Fatalf("terminal compile error JSON missing %q: %s", key, ceBytes)
		}
	}
	if ceMap["compile_success"] != false || ceMap["compile_message"] != "syntax error" || ceMap["score"] != float64(0) {
		t.Fatalf("unexpected compile error JSON fields: %s", ceBytes)
	}

	pendingBytes, err := json.Marshal(submitData{
		ProblemID:      "P2",
		RID:            "42",
		SubmitAccepted: true,
		Status:         1,
		Terminal:       false,
	})
	if err != nil {
		t.Fatalf("marshal pending: %v", err)
	}
	var pendingMap map[string]any
	if err := json.Unmarshal(pendingBytes, &pendingMap); err != nil {
		t.Fatalf("unmarshal pending: %v", err)
	}
	for _, key := range []string{"compile_success", "compile_message", "score", "time_ms", "memory_kb", "finished_case_count"} {
		if _, ok := pendingMap[key]; ok {
			t.Fatalf("non-terminal JSON unexpectedly contains %q: %s", key, pendingBytes)
		}
	}

	waitingBytes, err := json.Marshal(submitData{
		ProblemID:      "P1",
		RID:            "41",
		SubmitAccepted: true,
		Waiting:        true,
	})
	if err != nil {
		t.Fatalf("marshal waiting: %v", err)
	}
	var waitingMap map[string]any
	if err := json.Unmarshal(waitingBytes, &waitingMap); err != nil {
		t.Fatalf("unmarshal waiting: %v", err)
	}
	for _, key := range []string{"compile_success", "compile_message", "score", "time_ms", "memory_kb", "finished_case_count"} {
		if _, ok := waitingMap[key]; ok {
			t.Fatalf("waiting JSON unexpectedly contains %q: %s", key, waitingBytes)
		}
	}
}

func TestCoverageRenderProblemEmpty(t *testing.T) {
	var output bytes.Buffer
	renderProblem(&output, problemData{ID: "P1000"})
	text := output.String()
	if text != "P1000\n" {
		t.Fatalf("empty problem text = %q", text)
	}
}

func TestCoverageRenderProblemFull(t *testing.T) {
	var output bytes.Buffer
	renderProblem(&output, problemData{
		ID:              "P1001",
		Name:            "A+B Problem",
		Difficulty:      3,
		Tags:            []int{1, 2},
		TotalSubmit:     100,
		TotalAccepted:   40,
		AcceptLanguages: []int{1, 2},
		Limits: &problemLimitsData{
			TimeMS:   []int{1000, 2000},
			MemoryKB: []int{128, 256},
		},
		Samples: []problemSampleData{
			{Input: "1 2", Output: "3"},
			{Input: "4 5", Output: "9"},
		},
		Content: &problemContentData{
			Background:   "background",
			Description:  "description",
			InputFormat:  "input",
			OutputFormat: "output",
			Hint:         "  ",
		},
	})
	text := output.String()
	for _, expected := range []string{
		"P1001: A+B Problem",
		"Difficulty: 3",
		"Tags: 1, 2",
		"Submissions: 100, accepted: 40",
		"Time limits (ms): 1000, 2000",
		"Memory limits (KB): 128, 256",
		"Accepted languages: 1, 2",
		"Sample 1 input:",
		"Sample 2 output:",
		"Background:",
		"Description:",
		"Input format:",
		"Output format:",
	} {
		if !strings.Contains(text, expected) {
			t.Fatalf("full problem output misses %q: %q", expected, text)
		}
	}
	if strings.Contains(text, "Hint:") {
		t.Fatalf("whitespace-only hint was rendered: %q", text)
	}
}

func TestCoverageRenderProblemPartialLimits(t *testing.T) {
	var output bytes.Buffer
	renderProblem(&output, problemData{
		ID:      "P1",
		Limits:  &problemLimitsData{TimeMS: []int{10}},
		Samples: nil,
	})
	text := output.String()
	if !strings.Contains(text, "Time limits (ms): 10") {
		t.Fatalf("time limit missing: %q", text)
	}
	if strings.Contains(text, "Memory limits") {
		t.Fatalf("empty memory limits rendered: %q", text)
	}

	output.Reset()
	renderProblem(&output, problemData{
		ID:     "P2",
		Limits: &problemLimitsData{MemoryKB: []int{20}},
	})
	text = output.String()
	if !strings.Contains(text, "Memory limits (KB): 20") {
		t.Fatalf("memory limit missing: %q", text)
	}
	if strings.Contains(text, "Time limits") {
		t.Fatalf("empty time limits rendered: %q", text)
	}

	output.Reset()
	renderProblem(&output, problemData{
		ID:     "P3",
		Limits: &problemLimitsData{},
	})
	if text = output.String(); text != "P3\n" {
		t.Fatalf("empty limits output = %q", text)
	}
}

func TestCoverageJoinIntegers(t *testing.T) {
	if got := joinIntegers(nil); got != "" {
		t.Fatalf("joinIntegers(nil) = %q", got)
	}
	if got := joinIntegers([]int{4, 5, 6}); got != "4, 5, 6" {
		t.Fatalf("joinIntegers = %q", got)
	}
}
