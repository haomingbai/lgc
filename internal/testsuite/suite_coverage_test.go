package testsuite

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

const (
	suiteHelperEnv     = "LGC_TESTSUITE_HELPER"
	suiteHelperModeEnv = "LGC_TESTSUITE_HELPER_MODE"
)

func TestCoverageSuiteRunPassing(t *testing.T) {
	var names []string
	Run(t, Suite{
		Name: "outer",
		Cases: []Case{
			{Name: "first", Run: func(t *testing.T) {
				names = append(names, t.Name())
			}},
			{Name: "", Run: func(t *testing.T) {
				names = append(names, t.Name())
			}},
			{Name: "last", Run: func(t *testing.T) {
				names = append(names, t.Name())
			}},
		},
	})

	if len(names) != 3 {
		t.Fatalf("executed %d cases, want 3: %v", len(names), names)
	}
	wantSuffixes := []string{"outer/first", "outer/case_1", "outer/last"}
	for index, want := range wantSuffixes {
		if !strings.HasSuffix(names[index], "/"+want) {
			t.Fatalf("case %d name = %q, want suffix %q", index, names[index], want)
		}
	}
}

func TestCoverageSuiteRunFailing(t *testing.T) {
	output, err := cmdCovRunHelper(t, "failing")
	if err == nil {
		t.Fatalf("failing suite helper exited successfully: %s", output)
	}
	if !strings.Contains(output, "intentional suite failure") {
		t.Fatalf("helper output does not contain the failure: %s", output)
	}
}

func TestCoverageSuiteMissingBody(t *testing.T) {
	output, err := cmdCovRunHelper(t, "nil")
	if err == nil {
		t.Fatalf("nil-body suite helper exited successfully: %s", output)
	}
	if !strings.Contains(output, "test case has no body") {
		t.Fatalf("helper output does not contain the body diagnostic: %s", output)
	}
}

func TestCoverageSuiteHelperProcess(t *testing.T) {
	if os.Getenv(suiteHelperEnv) != "1" {
		t.Skip("helper process for suite behavior")
	}
	switch os.Getenv(suiteHelperModeEnv) {
	case "passing":
		Run(t, Suite{Name: "helper", Cases: []Case{
			{Name: "named", Run: func(*testing.T) {}},
			{Name: "", Run: func(*testing.T) {}},
		}})
	case "failing":
		Run(t, Suite{Name: "helper", Cases: []Case{
			{Name: "broken", Run: func(t *testing.T) {
				t.Fatal("intentional suite failure")
			}},
		}})
	case "nil":
		Run(t, Suite{Name: "helper", Cases: []Case{
			{Name: "missing", Run: nil},
		}})
	default:
		t.Fatalf("unknown helper mode %q", os.Getenv(suiteHelperModeEnv))
	}
}

func cmdCovRunHelper(t *testing.T, mode string) (string, error) {
	t.Helper()
	command := exec.Command(
		os.Args[0],
		"-test.run=^TestCoverageSuiteHelperProcess$",
		"-test.count=1",
	)
	command.Env = append(
		os.Environ(),
		suiteHelperEnv+"=1",
		suiteHelperModeEnv+"="+mode,
	)
	output, err := command.CombinedOutput()
	return string(output), err
}
