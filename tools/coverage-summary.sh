#!/bin/sh
# Generate the coverage report used by CI.
#
# Statement coverage comes from Go's cover profile; branch coverage comes from
# tools/gobco-coverage.sh. The combined Markdown report is written to
# coverage/coverage-summary.md and printed to stdout.
#
# Usage: tools/coverage-summary.sh [-min PERCENT] [-o DIRECTORY]
set -eu

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
MINIMUM=0
OUTPUT_DIR="$ROOT/coverage"

while [ $# -gt 0 ]; do
	case "$1" in
	-min)
		[ $# -ge 2 ] || { echo "coverage-summary: -min requires a value" >&2; exit 2; }
		MINIMUM=$2
		shift 2
		;;
	-o)
		[ $# -ge 2 ] || { echo "coverage-summary: -o requires a value" >&2; exit 2; }
		OUTPUT_DIR=$2
		shift 2
		;;
	-h|--help)
		sed -n '2,8p' "$0" | sed 's/^# \{0,1\}//'
		exit 0
		;;
	*)
		echo "coverage-summary: unknown argument $1" >&2
		exit 2
		;;
	esac
done

STAGE=$(mktemp -d "${TMPDIR:-/tmp}/lgc-coverage.XXXXXX")
trap 'rm -rf "$STAGE"' EXIT HUP INT TERM

mkdir -p "$OUTPUT_DIR"
PROFILE="$ROOT/coverage.out"
STATEMENT_CSV="$STAGE/statements.csv"
BRANCH_CSV="$STAGE/branches.csv"
COMBINED_CSV="$STAGE/packages.csv"
REPORT="$OUTPUT_DIR/coverage-summary.md"

COVER_PACKAGES=$(CDPATH= cd -- "$ROOT" && go list ./... | grep -Ev '/tools(/|$)' | paste -sd, -)

echo "coverage-summary: running statement coverage" >&2
(
	cd "$ROOT" &&
		go test ./... \
			-coverpkg="$COVER_PACKAGES" \
			-covermode=count \
			-coverprofile="$PROFILE"
)

# Aggregate statement counts per package. Profile lines have the form
# path/file.go:start,end numStatements count. With -coverpkg, every test binary
# writes the blocks of every instrumented package, so the same block appears
# once per binary. Deduplicate on the block range and keep the largest count.
tail -n +2 "$PROFILE" | awk '
{
	block = $1
	statements = $2 + 0
	count = $3 + 0
	if (!(block in block_total)) {
		block_total[block] = statements
		file = block
		sub(/:[0-9]+.*$/, "", file)
		package = file
		sub(/\/[^\/]*$/, "", package)
		block_package[block] = package
	}
	if (count > block_count[block]) {
		block_count[block] = count
	}
}
END {
	for (block in block_total) {
		package = block_package[block]
		total[package] += block_total[block]
		if (block_count[block] > 0) {
			covered[package] += block_total[block]
		}
	}
	for (package in total) {
		printf "%s|%d|%d\n", package, covered[package], total[package]
	}
}' | LC_ALL=C sort > "$STATEMENT_CSV"

# Keep the per-package lines in the log, and make a gate failure fail the
# script while still producing the report.
BRANCH_STATUS=0
echo "coverage-summary: running branch coverage" >&2
if ! "$ROOT/tools/gobco-coverage.sh" -min "$MINIMUM" -csv "$BRANCH_CSV" > "$STAGE/branch.log" 2>&1; then
	BRANCH_STATUS=1
fi
cat "$STAGE/branch.log"

# Join statement and branch coverage on the package import path.
awk -F'|' '
FNR == NR {
	coverage[$1] = $2
	total[$1] = $3
	seen[$1] = 1
	next
}
{
	branch_coverage[$1] = $2
	branch_total[$1] = $3
	seen[$1] = 1
}
END {
	for (package in seen) {
		printf "%s|%d|%d|%d|%d\n", package,
			coverage[package], total[package],
			branch_coverage[package], branch_total[package]
	}
}' "$STATEMENT_CSV" "$BRANCH_CSV" | LC_ALL=C sort > "$COMBINED_CSV"

TOTALS=$(awk -F'|' '
{
	statement_covered += $2
	statement_total += $3
	branch_covered += $4
	branch_total += $5
}
END {
	printf "%d %d %d %d\n", statement_covered, statement_total, branch_covered, branch_total
}' "$COMBINED_CSV")
set -- $TOTALS
STATEMENT_COVERED=$1
STATEMENT_TOTAL=$2
BRANCH_COVERED=$3
BRANCH_TOTAL=$4

percentage() {
	awk -v covered="$1" -v total="$2" 'BEGIN {
		if (total == 0) {
			printf "n/a"
		} else {
			printf "%.1f%%", 100 * covered / total
		}
	}'
}

GATE=""
if [ "$MINIMUM" != "0" ]; then
	if [ "$BRANCH_STATUS" -eq 0 ]; then
		GATE="Branch gate: **passed** (minimum ${MINIMUM}%)."
	else
		GATE="Branch gate: **failed** (minimum ${MINIMUM}%)."
	fi
fi

{
	echo "## Coverage report"
	echo
	echo "| Metric | Covered | Total | Coverage |"
	echo "| --- | ---: | ---: | ---: |"
	printf '| Statements | %d | %d | %s |\n' \
		"$STATEMENT_COVERED" "$STATEMENT_TOTAL" \
		"$(percentage "$STATEMENT_COVERED" "$STATEMENT_TOTAL")"
	printf '| Branches | %d | %d | %s |\n' \
		"$BRANCH_COVERED" "$BRANCH_TOTAL" \
		"$(percentage "$BRANCH_COVERED" "$BRANCH_TOTAL")"
	echo
	if [ -n "$GATE" ]; then
		echo "$GATE"
		echo
	fi
	echo "<details>"
	echo "<summary>Per-package coverage</summary>"
	echo
	echo "| Package | Statements | Branches |"
	echo "| --- | ---: | ---: |"
	awk -F'|' '
	function cell(covered, total) {
		if (total == 0) {
			return "—"
		}
		return sprintf("%.1f%% (%d/%d)", 100 * covered / total, covered, total)
	}
	{
		printf "| `%s` | %s | %s |\n", $1, cell($2, $3), cell($4, $5)
	}' "$COMBINED_CSV"
	echo
	echo "</details>"
} > "$REPORT"

cat "$REPORT"
echo "coverage-summary: wrote $REPORT" >&2

if [ "$BRANCH_STATUS" -ne 0 ]; then
	exit 1
fi
