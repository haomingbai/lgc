package main

import (
	"fmt"
	"sort"
)

func printPerFile(branches []branch) {
	type counter struct{ covered, total int }
	counts := make(map[string]*counter)
	var files []string
	for _, item := range branches {
		value, ok := counts[item.file]
		if !ok {
			value = &counter{}
			counts[item.file] = value
			files = append(files, item.file)
		}
		value.total++
		if item.covered {
			value.covered++
		}
	}
	sort.Strings(files)
	for _, file := range files {
		value := counts[file]
		fmt.Printf("  %-50s %5.1f%% (%d/%d)\n",
			file,
			100*float64(value.covered)/float64(value.total),
			value.covered,
			value.total,
		)
	}
}

func printUncovered(branches []branch) {
	fmt.Println("uncovered branches:")
	printed := 0
	for _, item := range branches {
		if item.covered {
			continue
		}
		printed++
		fmt.Printf("  %s\n", item)
	}
	if printed == 0 {
		fmt.Println("  none")
	}
}
