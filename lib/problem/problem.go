// Package problem contains the data-only problem model.
package problem

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/haomingbai/lgc/lib/domain"
)

// Problem is a problem identity with optional content.
type Problem = domain.Problem

// RenderMarkdown renders a problem and its optional statement as Markdown.
//
// The statement sections are emitted in upstream order. Fields that are absent
// are omitted instead of rendered as empty sections. The result always ends
// with exactly one newline.
func RenderMarkdown(problem domain.Problem) string {
	var builder strings.Builder

	title := strings.TrimSpace(problem.Name)
	switch {
	case problem.ID != "" && title != "":
		title = problem.ID + " " + title
	case problem.ID != "":
		title = problem.ID
	case title == "":
		title = "Untitled Problem"
	}
	fmt.Fprintf(&builder, "# %s\n", title)

	var metadata []string
	metadata = append(metadata, fmt.Sprintf("- Difficulty: %d", problem.Difficulty))
	if len(problem.Tags) > 0 {
		metadata = append(metadata, "- Tags: "+joinInts(problem.Tags))
	}
	if problem.TotalSubmit > 0 || problem.TotalAccepted > 0 {
		metadata = append(metadata, fmt.Sprintf(
			"- Submissions: %d, Accepted: %d",
			problem.TotalSubmit,
			problem.TotalAccepted,
		))
	}
	if len(problem.AcceptLanguages) > 0 {
		ids := make([]int, 0, len(problem.AcceptLanguages))
		for _, id := range problem.AcceptLanguages {
			ids = append(ids, int(id))
		}
		metadata = append(metadata, "- Accepted languages: "+joinInts(ids))
	}
	if len(problem.Limits.TimeMS) > 0 {
		label := "Time limit"
		if len(problem.Limits.TimeMS) > 1 {
			label = "Time limits"
		}
		values := make([]string, 0, len(problem.Limits.TimeMS))
		for _, milliseconds := range problem.Limits.TimeMS {
			values = append(values, strconv.Itoa(milliseconds)+" ms")
		}
		metadata = append(metadata, fmt.Sprintf("- %s: %s", label, strings.Join(values, ", ")))
	}
	if len(problem.Limits.MemoryKB) > 0 {
		label := "Memory limit"
		if len(problem.Limits.MemoryKB) > 1 {
			label = "Memory limits"
		}
		values := make([]string, 0, len(problem.Limits.MemoryKB))
		for _, kilobytes := range problem.Limits.MemoryKB {
			values = append(values, formatMemory(kilobytes))
		}
		metadata = append(metadata, fmt.Sprintf("- %s: %s", label, strings.Join(values, ", ")))
	}
	if len(metadata) > 0 {
		builder.WriteString("\n")
		for _, line := range metadata {
			builder.WriteString(line)
			builder.WriteString("\n")
		}
	}

	if content := problem.Content; content != nil {
		writeSection(&builder, "Background", content.Background)
		writeSection(&builder, "Description", content.Description)
		writeSection(&builder, "Input Format", content.InputFormat)
		writeSection(&builder, "Output Format", content.OutputFormat)
	}

	if len(problem.Samples) > 0 {
		builder.WriteString("\n## Samples\n")
		for index, sample := range problem.Samples {
			fmt.Fprintf(&builder, "\n### Sample %d\n\nInput:\n\n", index+1)
			writeCodeBlock(&builder, sample.Input)
			builder.WriteString("\nOutput:\n\n")
			writeCodeBlock(&builder, sample.Output)
		}
	}

	if problem.Content != nil {
		writeSection(&builder, "Hint", problem.Content.Hint)
	}

	rendered := strings.TrimRight(builder.String(), "\n")
	return rendered + "\n"
}

func writeSection(builder *strings.Builder, heading string, body string) {
	body = strings.TrimSpace(body)
	if body == "" {
		return
	}
	fmt.Fprintf(builder, "\n## %s\n\n%s\n", heading, body)
}

func writeCodeBlock(builder *strings.Builder, content string) {
	builder.WriteString("```text\n")
	if content != "" {
		builder.WriteString(content)
		if !strings.HasSuffix(content, "\n") {
			builder.WriteString("\n")
		}
	}
	builder.WriteString("```\n")
}

func joinInts(values []int) string {
	parts := make([]string, 0, len(values))
	for _, value := range values {
		parts = append(parts, strconv.Itoa(value))
	}
	return strings.Join(parts, ", ")
}

func formatMemory(kilobytes int) string {
	if kilobytes > 0 && kilobytes%1024 == 0 {
		return fmt.Sprintf("%d MB", kilobytes/1024)
	}
	return fmt.Sprintf("%d KB", kilobytes)
}
