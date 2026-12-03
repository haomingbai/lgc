package problem

import (
	"strings"
	"testing"

	"github.com/haomingbai/lgc/lib/domain"
)

func TestRenderMarkdownFullProblem(t *testing.T) {
	value := domain.Problem{
		ID:         "P1",
		Name:       "Sample Problem",
		Difficulty: 3,
		Tags:       []int{1, 101},
		Content: &domain.ProblemContent{
			Background:   "Background text.",
			Description:  "Description text.",
			InputFormat:  "Input text.",
			OutputFormat: "Output text.",
			Hint:         "Hint text.",
		},
		Samples: []domain.ProblemSample{
			{Input: "1 2\n", Output: "3\n"},
		},
		Limits: domain.ProblemLimits{
			TimeMS:   []int{1000},
			MemoryKB: []int{262144},
		},
		AcceptLanguages: []domain.LanguageID{27, 7},
		TotalSubmit:     10,
		TotalAccepted:   8,
	}

	rendered := RenderMarkdown(value)
	expected := []string{
		"# P1 Sample Problem",
		"- Difficulty: 3",
		"- Tags: 1, 101",
		"- Submissions: 10, Accepted: 8",
		"- Accepted languages: 27, 7",
		"- Time limit: 1000 ms",
		"- Memory limit: 256 MB",
		"## Background",
		"Background text.",
		"## Description",
		"Description text.",
		"## Input Format",
		"Input text.",
		"## Output Format",
		"Output text.",
		"## Samples",
		"### Sample 1",
		"```text\n1 2\n```",
		"```text\n3\n```",
		"## Hint",
		"Hint text.",
	}
	for _, fragment := range expected {
		if !strings.Contains(rendered, fragment) {
			t.Fatalf("rendered output missing %q:\n%s", fragment, rendered)
		}
	}
	if !strings.HasSuffix(rendered, "\n") || strings.HasSuffix(rendered, "\n\n") {
		t.Fatalf("rendered output must end with exactly one newline: %q", rendered)
	}
}

func TestRenderMarkdownEmptyProblem(t *testing.T) {
	rendered := RenderMarkdown(domain.Problem{})
	if !strings.HasPrefix(rendered, "# Untitled Problem\n") {
		t.Fatalf("unexpected empty rendering: %q", rendered)
	}
	if strings.Contains(rendered, "## ") {
		t.Fatalf("empty problem rendered sections: %q", rendered)
	}
	if !strings.HasSuffix(rendered, "\n") {
		t.Fatalf("rendered output must end with a newline: %q", rendered)
	}
}

func TestRenderMarkdownSkipsEmptySections(t *testing.T) {
	rendered := RenderMarkdown(domain.Problem{
		ID:      "P2",
		Name:    "Only Name",
		Content: &domain.ProblemContent{Description: "Body."},
	})
	if strings.Contains(rendered, "## Background") || strings.Contains(rendered, "## Hint") {
		t.Fatalf("empty sections were rendered: %s", rendered)
	}
	if !strings.Contains(rendered, "## Description\n\nBody.") {
		t.Fatalf("description missing: %s", rendered)
	}
}
