package executor

import (
	"encoding/json"
	"strings"

	"github.com/haomingbai/lgc/lib/domain"
	"github.com/haomingbai/lgc/lib/judge"
)

// loginData is the safe result of a successful login.
type loginData struct {
	Account string `json:"account"`
	Profile string `json:"profile"`
	Locked  bool   `json:"locked,omitempty"`
}

// logoutData is the safe result of deleting a saved session snapshot.
type logoutData struct {
	Profile string `json:"profile"`
	Deleted bool   `json:"deleted"`
}

// submitData is the safe result of a submission and optional observation.
type submitData struct {
	ProblemID         string `json:"problem_id"`
	RID               string `json:"rid,omitempty"`
	SubmitAccepted    bool   `json:"submit_accepted"`
	LanguageID        int    `json:"language_id,omitempty"`
	O2Requested       bool   `json:"o2_requested"`
	O2Effective       bool   `json:"o2_effective"`
	Status            int    `json:"status"`
	Verdict           string `json:"verdict,omitempty"`
	Terminal          bool   `json:"terminal"`
	Waiting           bool   `json:"waiting,omitempty"`
	CompileSuccess    bool   `json:"compile_success,omitempty"`
	CompileMessage    string `json:"compile_message,omitempty"`
	Score             int    `json:"score,omitempty"`
	TimeMS            int    `json:"time_ms,omitempty"`
	MemoryKB          int    `json:"memory_kb,omitempty"`
	FinishedCaseCount int    `json:"finished_case_count,omitempty"`
}

// MarshalJSON emits terminal verdict metrics even when zero-valued while
// omitting unset zero values on pending or non-awaited results.
func (s submitData) MarshalJSON() ([]byte, error) {
	if !s.Terminal || s.Waiting {
		type submitDataAlias submitData
		return json.Marshal(submitDataAlias(s))
	}
	return json.Marshal(struct {
		ProblemID         string `json:"problem_id"`
		RID               string `json:"rid,omitempty"`
		SubmitAccepted    bool   `json:"submit_accepted"`
		LanguageID        int    `json:"language_id,omitempty"`
		O2Requested       bool   `json:"o2_requested"`
		O2Effective       bool   `json:"o2_effective"`
		Status            int    `json:"status"`
		Verdict           string `json:"verdict,omitempty"`
		Terminal          bool   `json:"terminal"`
		Waiting           bool   `json:"waiting,omitempty"`
		CompileSuccess    bool   `json:"compile_success"`
		CompileMessage    string `json:"compile_message,omitempty"`
		Score             int    `json:"score"`
		TimeMS            int    `json:"time_ms"`
		MemoryKB          int    `json:"memory_kb"`
		FinishedCaseCount int    `json:"finished_case_count"`
	}{
		ProblemID:         s.ProblemID,
		RID:               s.RID,
		SubmitAccepted:    s.SubmitAccepted,
		LanguageID:        s.LanguageID,
		O2Requested:       s.O2Requested,
		O2Effective:       s.O2Effective,
		Status:            s.Status,
		Verdict:           s.Verdict,
		Terminal:          s.Terminal,
		Waiting:           s.Waiting,
		CompileSuccess:    s.CompileSuccess,
		CompileMessage:    s.CompileMessage,
		Score:             s.Score,
		TimeMS:            s.TimeMS,
		MemoryKB:          s.MemoryKB,
		FinishedCaseCount: s.FinishedCaseCount,
	})
}

// problemContentData is the safe problem statement representation.
type problemContentData struct {
	Background   string `json:"background,omitempty"`
	Description  string `json:"description,omitempty"`
	InputFormat  string `json:"input_format,omitempty"`
	OutputFormat string `json:"output_format,omitempty"`
	Hint         string `json:"hint,omitempty"`
}

// problemSampleData is one problem sample pair.
type problemSampleData struct {
	Input  string `json:"input"`
	Output string `json:"output"`
}

// problemLimitsData contains the per-test time and memory bounds.
type problemLimitsData struct {
	TimeMS   []int `json:"time_ms,omitempty"`
	MemoryKB []int `json:"memory_kb,omitempty"`
}

// problemData is the safe problem result representation.
type problemData struct {
	ID              string              `json:"id"`
	Name            string              `json:"name,omitempty"`
	Difficulty      int                 `json:"difficulty,omitempty"`
	Tags            []int               `json:"tags,omitempty"`
	Content         *problemContentData `json:"content,omitempty"`
	Samples         []problemSampleData `json:"samples,omitempty"`
	Limits          *problemLimitsData  `json:"limits,omitempty"`
	AcceptLanguages []int               `json:"accept_languages,omitempty"`
	TotalSubmit     int                 `json:"total_submit,omitempty"`
	TotalAccepted   int                 `json:"total_accepted,omitempty"`
}

// configInitData is the result of writing the default configuration.
type configInitData struct {
	Path    string `json:"path"`
	Created bool   `json:"created"`
}

// configPathData is the resolved configuration path.
type configPathData struct {
	Path string `json:"path"`
}

// helpData is the help text result.
type helpData struct {
	Topic string `json:"topic,omitempty"`
	Text  string `json:"text"`
}

// versionData is the version result.
type versionData struct {
	Version string `json:"version"`
}

func applyRecord(data *submitData, record judge.JudgeRecord) {
	if record.RID != "" && data.RID == "" {
		data.RID = record.RID
	}
	if record.LanguageID != 0 {
		data.LanguageID = int(record.LanguageID)
	}
	data.O2Effective = record.EnableO2
	data.Status = record.Status.ID
	data.Verdict = record.Status.Name
	if data.Verdict == "" {
		data.Verdict = record.Status.Short
	}
	data.Terminal = record.Status.Terminal
	data.CompileSuccess = record.Compile.Success
	data.CompileMessage = strings.TrimSpace(record.Compile.Message)
	data.Score = record.Judge.Score
	data.TimeMS = record.Judge.Time
	data.MemoryKB = record.Judge.Memory
	data.FinishedCaseCount = record.Judge.FinishedCaseCount
}

func problemDataFrom(value domain.Problem) problemData {
	data := problemData{
		ID:            value.ID,
		Name:          value.Name,
		Difficulty:    value.Difficulty,
		Tags:          append([]int(nil), value.Tags...),
		TotalSubmit:   value.TotalSubmit,
		TotalAccepted: value.TotalAccepted,
	}
	if value.Content != nil {
		data.Content = &problemContentData{
			Background:   value.Content.Background,
			Description:  value.Content.Description,
			InputFormat:  value.Content.InputFormat,
			OutputFormat: value.Content.OutputFormat,
			Hint:         value.Content.Hint,
		}
	}
	for _, sample := range value.Samples {
		data.Samples = append(data.Samples, problemSampleData{
			Input:  sample.Input,
			Output: sample.Output,
		})
	}
	if len(value.Limits.TimeMS) > 0 || len(value.Limits.MemoryKB) > 0 {
		data.Limits = &problemLimitsData{
			TimeMS:   append([]int(nil), value.Limits.TimeMS...),
			MemoryKB: append([]int(nil), value.Limits.MemoryKB...),
		}
	}
	for _, languageID := range value.AcceptLanguages {
		data.AcceptLanguages = append(data.AcceptLanguages, int(languageID))
	}
	return data
}
