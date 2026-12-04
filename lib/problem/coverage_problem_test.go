package problem

import (
	"strings"
	"testing"

	"github.com/haomingbai/lgc/lib/domain"
)

func TestCoverageRenderMarkdownTitleVariants(t *testing.T) {
	cases := map[string]struct {
		id          string
		problemName string
		wantPrefix  string
	}{
		"id only":             {id: "P1001", wantPrefix: "# P1001\n"},
		"id with blank name":  {id: "P1001", problemName: "   ", wantPrefix: "# P1001\n"},
		"name without id":     {problemName: "  Hello  ", wantPrefix: "# Hello\n"},
		"neither id nor name": {problemName: " \t\n ", wantPrefix: "# Untitled Problem\n"},
		"both id and name":    {id: "P1", problemName: "Name", wantPrefix: "# P1 Name\n"},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			rendered := RenderMarkdown(domain.Problem{
				ID:   testCase.id,
				Name: testCase.problemName,
			})
			if !strings.HasPrefix(rendered, testCase.wantPrefix) {
				t.Fatalf("rendered = %q, want prefix %q", rendered, testCase.wantPrefix)
			}
		})
	}
}

func TestCoverageRenderMarkdownPluralLimits(t *testing.T) {
	rendered := RenderMarkdown(domain.Problem{
		Limits: domain.ProblemLimits{
			TimeMS:   []int{1000, 2000},
			MemoryKB: []int{512, 1024},
		},
	})
	for _, want := range []string{
		"- Time limits: 1000 ms, 2000 ms",
		"- Memory limits: 512 KB, 1 MB",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("rendered output missing %q:\n%s", want, rendered)
		}
	}
}

func TestCoverageRenderMarkdownSingleLimits(t *testing.T) {
	rendered := RenderMarkdown(domain.Problem{
		Limits: domain.ProblemLimits{
			TimeMS:   []int{1500},
			MemoryKB: []int{65536},
		},
	})
	for _, want := range []string{
		"- Time limit: 1500 ms",
		"- Memory limit: 64 MB",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("rendered output missing %q:\n%s", want, rendered)
		}
	}
}

func TestCoverageFormatMemory(t *testing.T) {
	cases := map[int]string{
		1024:   "1 MB",
		2048:   "2 MB",
		262144: "256 MB",
		512:    "512 KB",
		0:      "0 KB",
		1000:   "1000 KB",
		-1024:  "-1024 KB",
		1:      "1 KB",
	}
	for kilobytes, want := range cases {
		if got := formatMemory(kilobytes); got != want {
			t.Fatalf("formatMemory(%d) = %q, want %q", kilobytes, got, want)
		}
	}
}

func TestCoverageRenderMarkdownSampleCodeBlocks(t *testing.T) {
	rendered := RenderMarkdown(domain.Problem{
		Samples: []domain.ProblemSample{
			{Input: "", Output: "3"},
			{Input: "1 2", Output: "3\n"},
		},
	})
	for _, want := range []string{
		"### Sample 1\n\nInput:\n\n```text\n```",
		"### Sample 2",
		"Input:\n\n```text\n1 2\n```",
		"Output:\n\n```text\n3\n```",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("rendered output missing %q:\n%s", want, rendered)
		}
	}
	if strings.Contains(rendered, "```text\n3\n\n```") {
		t.Fatalf("trailing newline was doubled:\n%s", rendered)
	}
}

func TestCoverageRenderMarkdownEmptySampleOutput(t *testing.T) {
	rendered := RenderMarkdown(domain.Problem{
		Samples: []domain.ProblemSample{{Input: "1 2\n", Output: ""}},
	})
	if !strings.Contains(rendered, "Output:\n\n```text\n```") {
		t.Fatalf("empty sample output was not rendered as an empty block:\n%s", rendered)
	}
}

func TestCoverageRenderMarkdownOptionalContent(t *testing.T) {
	hintOnly := RenderMarkdown(domain.Problem{
		ID: "P1",
		Content: &domain.ProblemContent{
			Hint: "  Hint body.  ",
		},
	})
	if !strings.Contains(hintOnly, "## Hint\n\nHint body.") {
		t.Fatalf("hint missing or not trimmed:\n%s", hintOnly)
	}
	for _, heading := range []string{
		"## Background",
		"## Description",
		"## Input Format",
		"## Output Format",
		"## Samples",
	} {
		if strings.Contains(hintOnly, heading) {
			t.Fatalf("unexpected %q section:\n%s", heading, hintOnly)
		}
	}

	contentless := RenderMarkdown(domain.Problem{
		Samples: []domain.ProblemSample{{Input: "1", Output: "2"}},
	})
	if strings.Contains(contentless, "## Hint") {
		t.Fatalf("nil content rendered a hint section:\n%s", contentless)
	}

	whitespaceOnly := RenderMarkdown(domain.Problem{
		Content: &domain.ProblemContent{
			Description: " \n\t ",
			InputFormat: "\r\n",
		},
	})
	for _, heading := range []string{"## Description", "## Input Format"} {
		if strings.Contains(whitespaceOnly, heading) {
			t.Fatalf("whitespace-only %q section was rendered:\n%s", heading, whitespaceOnly)
		}
	}
}

func TestCoverageRenderMarkdownMetadataOmissions(t *testing.T) {
	rendered := RenderMarkdown(domain.Problem{TotalAccepted: 5})
	if !strings.Contains(rendered, "- Difficulty: 0") {
		t.Fatalf("difficulty metadata missing:\n%s", rendered)
	}
	if !strings.Contains(rendered, "- Submissions: 0, Accepted: 5") {
		t.Fatalf("accepted-only metadata missing:\n%s", rendered)
	}
	for _, unwanted := range []string{
		"- Tags:",
		"- Accepted languages:",
		"- Time limit",
		"- Memory limit",
	} {
		if strings.Contains(rendered, unwanted) {
			t.Fatalf("unexpected metadata %q:\n%s", unwanted, rendered)
		}
	}

	submitOnly := RenderMarkdown(domain.Problem{TotalSubmit: 7})
	if !strings.Contains(submitOnly, "- Submissions: 7, Accepted: 0") {
		t.Fatalf("submit-only metadata missing:\n%s", submitOnly)
	}
}

func TestCoverageRenderMarkdownEndsWithSingleNewline(t *testing.T) {
	cases := map[string]domain.Problem{
		"empty": {},
		"sample without newline": {
			Samples: []domain.ProblemSample{{Input: "a", Output: "b"}},
		},
		"content": {
			Content: &domain.ProblemContent{Description: "Body."},
		},
		"full": {
			ID:              "P1",
			Name:            "Name",
			Tags:            []int{1, 2},
			AcceptLanguages: []domain.LanguageID{27},
			Limits:          domain.ProblemLimits{TimeMS: []int{1}, MemoryKB: []int{1024}},
			Samples:         []domain.ProblemSample{{Input: "x\n", Output: "y"}},
			Content:         &domain.ProblemContent{Hint: "hint"},
		},
	}
	for name, value := range cases {
		t.Run(name, func(t *testing.T) {
			rendered := RenderMarkdown(value)
			if !strings.HasSuffix(rendered, "\n") {
				t.Fatalf("rendered does not end with a newline: %q", rendered)
			}
			if strings.HasSuffix(rendered, "\n\n") {
				t.Fatalf("rendered ends with more than one newline: %q", rendered)
			}
		})
	}
}
