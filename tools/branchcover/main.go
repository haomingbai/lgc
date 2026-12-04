// Command branchcover reports control-flow branch coverage from a Go
// coverage profile.
//
// Go's testing package instruments statements and basic blocks, not branch
// outcomes. This tool maps the executed blocks back onto the syntax tree and
// reports how many branch outcomes (if/else arms, switch clauses, loop bodies,
// and select clauses) were executed at least once.
//
// Short-circuit operands of && and || are not separate coverage points, and a
// loop's zero-iteration path cannot be distinguished from its body in a block
// profile. The report therefore measures branch-body coverage, not full
// condition coverage.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var profileLinePattern = regexp.MustCompile(
	`^(.+):(\d+)\.(\d+),(\d+)\.(\d+) (\d+) (\d+)$`,
)

func main() {
	var (
		profilePath = flag.String("profile", "coverage.out", "coverage profile produced by go test -coverprofile")
		root        = flag.String("root", ".", "module root containing go.mod")
		minimum     = flag.Float64("min", 0, "fail when branch coverage is below this percentage")
		list        = flag.Bool("list", false, "list uncovered branch outcomes")
		perFile     = flag.Bool("files", true, "print a per-file summary")
		exclude     = flag.String("exclude", "tools/", "comma-separated path prefixes to skip")
	)
	flag.Parse()

	if err := run(*profilePath, *root, *minimum, *list, *perFile, *exclude); err != nil {
		fmt.Fprintf(os.Stderr, "branchcover: %v\n", err)
		os.Exit(1)
	}
}

func run(profilePath, root string, minimum float64, list, perFile bool, exclude string) error {
	blocksByFile, err := readProfile(profilePath)
	if err != nil {
		return err
	}
	modulePath, err := readModulePath(root)
	if err != nil {
		return err
	}
	excluded := splitPrefixes(exclude)

	var all []branch
	files := make([]string, 0, len(blocksByFile))
	for file := range blocksByFile {
		files = append(files, file)
	}
	sort.Strings(files)

	for _, profileFile := range files {
		relative, ok := localPath(profileFile, modulePath)
		if !ok || excludedBy(relative, excluded) {
			continue
		}
		if strings.HasSuffix(relative, "_test.go") {
			continue
		}
		path := filepath.Join(root, filepath.FromSlash(relative))
		if _, statErr := os.Stat(path); statErr != nil {
			continue
		}
		branches, err := measureFile(path, relative, blocksByFile[profileFile])
		if err != nil {
			return fmt.Errorf("measure %s: %w", relative, err)
		}
		all = append(all, branches...)
	}
	if len(all) == 0 {
		return fmt.Errorf("no branches found; is the profile from this module?")
	}

	covered := 0
	for _, item := range all {
		if item.covered {
			covered++
		}
	}
	percent := 100 * float64(covered) / float64(len(all))

	if perFile {
		printPerFile(all)
	}
	fmt.Printf("branch coverage: %.1f%% (%d/%d)\n", percent, covered, len(all))
	if list {
		printUncovered(all)
	}
	if minimum > 0 && percent+1e-9 < minimum {
		return fmt.Errorf("branch coverage %.1f%% is below the %.1f%% minimum", percent, minimum)
	}
	return nil
}

func readProfile(path string) (map[string][]block, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open profile: %w", err)
	}
	defer func() { _ = file.Close() }()

	blocks := make(map[string][]block)
	// One profile produced by "go test ./..." contains one block section per
	// test binary. Identical blocks must be merged; summing their counts keeps
	// the aggregate execution count, and any non-zero copy marks the block as
	// executed.
	merged := make(map[string]map[[4]int]*block)
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "mode:") {
			continue
		}
		match := profileLinePattern.FindStringSubmatch(line)
		if match == nil {
			return nil, fmt.Errorf("unrecognized profile line %q", line)
		}
		startLine, _ := strconv.Atoi(match[2])
		startCol, _ := strconv.Atoi(match[3])
		endLine, _ := strconv.Atoi(match[4])
		endCol, _ := strconv.Atoi(match[5])
		count, _ := strconv.ParseInt(match[7], 10, 64)
		key := [4]int{startLine, startCol, endLine, endCol}
		byFile, ok := merged[match[1]]
		if !ok {
			byFile = make(map[[4]int]*block)
			merged[match[1]] = byFile
		}
		item, ok := byFile[key]
		if !ok {
			item = &block{
				start: position{line: startLine, col: startCol},
				end:   position{line: endLine, col: endCol},
			}
			byFile[key] = item
		}
		item.count += count
	}
	for name, byFile := range merged {
		for _, item := range byFile {
			blocks[name] = append(blocks[name], *item)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read profile: %w", err)
	}
	return blocks, nil
}

func readModulePath(root string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", fmt.Errorf("read go.mod: %w", err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "module" {
			return fields[1], nil
		}
	}
	return "", fmt.Errorf("go.mod has no module directive")
}

// localPath converts a profile filename (module path plus file) into a
// module-relative slash path.
func localPath(profileFile, modulePath string) (string, bool) {
	name := strings.TrimPrefix(profileFile, "./")
	if modulePath != "" {
		if name == modulePath {
			return "", false
		}
		if strings.HasPrefix(name, modulePath+"/") {
			return strings.TrimPrefix(name, modulePath+"/"), true
		}
	}
	if !strings.Contains(name, "/") {
		return name, true
	}
	// An import path that does not belong to this module (a dependency
	// instrumented through -coverpkg) is not measured.
	return "", false
}

func splitPrefixes(value string) []string {
	var prefixes []string
	for _, item := range strings.Split(value, ",") {
		item = strings.TrimSpace(item)
		if item != "" {
			prefixes = append(prefixes, item)
		}
	}
	return prefixes
}

func excludedBy(path string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}
