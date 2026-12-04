#!/bin/sh
# Measure Go branch coverage with gobco.
#
# gobco v1.3.4 parses every .go file in a package directory without honouring
# build constraints. A package with platform variants such as process_unix.go
# and process_other.go therefore panics with a redeclaration error. This script
# stages a copy of the module, removes the files that the current GOOS/GOARCH
# would not build, and then runs gobco package by package. The staged copy is
# deleted on exit.
#
# gobco counts each condition's true and false outcome as one branch point. It
# does not instrument select statements, and it only sees conditions; unused
# functions without conditions are reported by go test -cover instead.
#
# Usage: tools/gobco-coverage.sh [-min PERCENT] [-list] [-csv PATH]
set -eu

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
MINIMUM=0
LIST=0
CSV=

while [ $# -gt 0 ]; do
	case "$1" in
	-min)
		[ $# -ge 2 ] || { echo "gobco-coverage: -min requires a value" >&2; exit 2; }
		MINIMUM=$2
		shift 2
		;;
	-list)
		LIST=1
		shift
		;;
	-csv)
		[ $# -ge 2 ] || { echo "gobco-coverage: -csv requires a value" >&2; exit 2; }
		CSV=$2
		shift 2
		;;
	-h|--help)
		sed -n '2,15p' "$0" | sed 's/^# \{0,1\}//'
		exit 0
		;;
	*)
		echo "gobco-coverage: unknown argument $1" >&2
		exit 2
		;;
	esac
done

STAGE=$(mktemp -d "${TMPDIR:-/tmp}/lgc-gobco.XXXXXX")
trap 'rm -rf "$STAGE"' EXIT HUP INT TERM

# Stage the tracked source tree without local artifacts. A tar pipeline avoids
# copying .git and is portable across Linux and macOS.
(
	cd "$ROOT"
	tar -cf - \
		--exclude=.git \
		--exclude=.artifacts \
		--exclude=coverage.out \
		--exclude=lgc \
		--exclude=lgc.exe \
		. | tar -xf - -C "$STAGE"
)

PACKAGES="$STAGE/.packages"
(cd "$STAGE" && go list -f '{{.ImportPath}}|{{.Dir}}' ./... > "$PACKAGES")

# Build the pinned gobco once; running it through "go run" for every package
# would re-check the tool package on each iteration.
GOBCO="$STAGE/.gobco"
(cd "$ROOT" && go build -o "$GOBCO" github.com/rillig/gobco)

# Drop every .go file that the Go command would not build for this platform.
# This is the workaround for gobco's missing build-constraint support.
while IFS='|' read -r _import directory; do
	case "$_import" in
	*/tools|*/tools/*) continue ;;
	esac
	[ -d "$directory" ] || continue
	buildable="$STAGE/.buildable"
	(
		cd "$directory" &&
			go list -f '{{join .GoFiles "\n"}}{{"\n"}}{{join .CgoFiles "\n"}}{{"\n"}}{{join .TestGoFiles "\n"}}{{"\n"}}{{join .XTestGoFiles "\n"}}' |
			sed '/^$/d'
	) > "$buildable"
	for file in "$directory"/*.go; do
		[ -e "$file" ] || continue
		name=$(basename "$file")
		if ! grep -Fqx "$name" "$buildable"; then
			rm -f "$file"
		fi
	done
	rm -f "$buildable"
done < "$PACKAGES"

COVERED=0
TOTAL=0
FAILURES=0
PACKAGE_COUNT=0

# The CSV form feeds tools/coverage-summary.sh. Each line is
# import-path|covered-branches|total-branches.
if [ -n "$CSV" ]; then
	: > "$CSV"
fi

while IFS='|' read -r import_path directory; do
	case "$import_path" in
	*/tools|*/tools/*) continue ;;
	esac
	[ -d "$directory" ] || continue
	PACKAGE_COUNT=$((PACKAGE_COUNT + 1))
	if ! output=$(cd "$directory" && "$GOBCO" -branch . 2>&1); then
		printf '  %-60s FAILED\n' "$import_path"
		printf '%s\n' "$output" | tail -5
		FAILURES=$((FAILURES + 1))
		continue
	fi
	line=$(printf '%s\n' "$output" | sed -n 's/^Branch coverage: \([0-9][0-9]*\)\/\([0-9][0-9]*\)$/\1 \2/p' | tail -1)
	if [ -z "$line" ]; then
		printf '  %-60s no branches reported\n' "$import_path"
		continue
	fi
	set -- $line
	package_covered=$1
	package_total=$2
	if [ -n "$CSV" ]; then
		printf '%s|%s|%s\n' "$import_path" "$package_covered" "$package_total" >> "$CSV"
	fi
	if [ "$LIST" -eq 1 ]; then
		printf '%s\n' "$output" |
			awk -v prefix="  $import_path: " \
				'/^[^ ]+\.go:[0-9]+:[0-9]+: condition / { print prefix $0 }'
	fi
	COVERED=$((COVERED + package_covered))
	TOTAL=$((TOTAL + package_total))
	if [ "$package_total" -gt 0 ]; then
		percent=$(awk -v c="$package_covered" -v t="$package_total" 'BEGIN { printf "%.1f", 100*c/t }')
	else
		percent=100.0
	fi
	printf '  %-60s %5s%% (%d/%d)\n' "$import_path" "$percent" "$package_covered" "$package_total"
done < "$PACKAGES"

if [ "$FAILURES" -ne 0 ]; then
	echo "gobco-coverage: $FAILURES package(s) failed" >&2
	exit 1
fi
if [ "$PACKAGE_COUNT" -eq 0 ]; then
	echo "gobco-coverage: no packages found" >&2
	exit 1
fi

if [ "$TOTAL" -eq 0 ]; then
	echo "gobco-coverage: no branch conditions found" >&2
	exit 1
fi
PERCENT=$(awk -v c="$COVERED" -v t="$TOTAL" 'BEGIN { printf "%.1f", 100*c/t }')
echo "gobco branch coverage: ${PERCENT}% ($COVERED/$TOTAL)"
if [ "$MINIMUM" != "0" ]; then
	if awk -v p="$PERCENT" -v m="$MINIMUM" 'BEGIN { exit !(p + 0e0 < m + 0e0) }'; then
		echo "gobco-coverage: branch coverage ${PERCENT}% is below the ${MINIMUM}% minimum" >&2
		exit 1
	fi
fi
