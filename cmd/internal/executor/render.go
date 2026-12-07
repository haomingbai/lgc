package executor

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// writeText renders one command result for human readers. Source text, cookies,
// CSRF values, CAPTCHA answers, and passwords are never present in the result
// values, so they cannot be printed here.
func (e *Executor) writeText(data any) {
	out := e.output
	switch value := data.(type) {
	case loginData:
		fmt.Fprintf(out, "Logged in as %s (profile %s).\n", value.Account, value.Profile)
		if value.Locked {
			fmt.Fprintln(out, "The account is locked upstream.")
		}
	case logoutData:
		fmt.Fprintf(out, "Removed the saved session for profile %s.\n", value.Profile)
	case submitData:
		renderSubmit(out, value)
	case problemData:
		renderProblem(out, value)
	case configInitData:
		fmt.Fprintf(out, "Wrote the default configuration to %s\n", value.Path)
	case configPathData:
		fmt.Fprintln(out, value.Path)
	case helpData:
		text := value.Text
		if !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		fmt.Fprint(out, text)
	case versionData:
		fmt.Fprintf(out, "lgc %s\n", value.Version)
	case json.RawMessage:
		trimmed := bytes.TrimSpace(value)
		fmt.Fprintf(out, "%s\n", trimmed)
	default:
		// Unknown result values produce no text output.
	}
}

func renderSubmit(out io.Writer, value submitData) {
	if value.RID != "" {
		fmt.Fprintf(out, "Submitted %s: RID %s\n", value.ProblemID, value.RID)
	} else {
		fmt.Fprintf(out, "Submission accepted for %s.\n", value.ProblemID)
	}
	fmt.Fprintf(
		out,
		"Language: %d, O2 requested: %t, O2 effective: %t\n",
		value.LanguageID,
		value.O2Requested,
		value.O2Effective,
	)
	if value.Waiting {
		fmt.Fprintln(out, "Judging is still pending; the result was not awaited.")
		return
	}
	if value.Verdict != "" {
		fmt.Fprintf(out, "Verdict: %s (status %d)\n", value.Verdict, value.Status)
	} else {
		fmt.Fprintf(out, "Status: %d\n", value.Status)
	}
	if value.Terminal {
		fmt.Fprintln(out, "Terminal: yes")
	} else {
		fmt.Fprintln(out, "Terminal: no")
	}
	compileMessage := strings.TrimSpace(value.CompileMessage)
	if value.CompileSuccess {
		fmt.Fprintln(out, "Compile: success")
	} else if value.Status == 2 || compileMessage != "" {
		fmt.Fprintln(out, "Compile: failed")
		if compileMessage != "" {
			fmt.Fprintf(out, "Compile message:\n%s\n", compileMessage)
		}
	}
	if value.Score != 0 || value.Terminal {
		fmt.Fprintf(out, "Score: %d\n", value.Score)
	}
	if value.TimeMS != 0 || (value.Terminal && value.CompileSuccess) {
		fmt.Fprintf(out, "Time: %d ms\n", value.TimeMS)
	}
	if value.MemoryKB != 0 {
		fmt.Fprintf(out, "Memory: %d KB\n", value.MemoryKB)
	}
	if value.FinishedCaseCount != 0 {
		fmt.Fprintf(out, "Finished cases: %d\n", value.FinishedCaseCount)
	}
}

func renderProblem(out io.Writer, value problemData) {
	if value.Name == "" {
		fmt.Fprintln(out, value.ID)
	} else {
		fmt.Fprintf(out, "%s: %s\n", value.ID, value.Name)
	}
	if value.Difficulty != 0 {
		fmt.Fprintf(out, "Difficulty: %d\n", value.Difficulty)
	}
	if len(value.Tags) != 0 {
		fmt.Fprintf(out, "Tags: %s\n", joinIntegers(value.Tags))
	}
	if value.TotalSubmit != 0 || value.TotalAccepted != 0 {
		fmt.Fprintf(
			out,
			"Submissions: %d, accepted: %d\n",
			value.TotalSubmit,
			value.TotalAccepted,
		)
	}
	if value.Limits != nil {
		if len(value.Limits.TimeMS) != 0 {
			fmt.Fprintf(out, "Time limits (ms): %s\n", joinIntegers(value.Limits.TimeMS))
		}
		if len(value.Limits.MemoryKB) != 0 {
			fmt.Fprintf(out, "Memory limits (KB): %s\n", joinIntegers(value.Limits.MemoryKB))
		}
	}
	if len(value.AcceptLanguages) != 0 {
		fmt.Fprintf(
			out,
			"Accepted languages: %s\n",
			joinIntegers(value.AcceptLanguages),
		)
	}
	for index, sample := range value.Samples {
		fmt.Fprintf(out, "\nSample %d input:\n%s\n", index+1, sample.Input)
		fmt.Fprintf(out, "Sample %d output:\n%s\n", index+1, sample.Output)
	}
	if content := value.Content; content != nil {
		renderProblemSection(out, "Background", content.Background)
		renderProblemSection(out, "Description", content.Description)
		renderProblemSection(out, "Input format", content.InputFormat)
		renderProblemSection(out, "Output format", content.OutputFormat)
		renderProblemSection(out, "Hint", content.Hint)
	}
}

func renderProblemSection(out io.Writer, title, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	fmt.Fprintf(out, "\n%s:\n%s\n", title, text)
}

func joinIntegers(values []int) string {
	parts := make([]string, 0, len(values))
	for _, value := range values {
		parts = append(parts, strconv.Itoa(value))
	}
	return strings.Join(parts, ", ")
}
