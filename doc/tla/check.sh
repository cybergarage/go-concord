#!/bin/bash
# Checks every configuration with TLC and compares the result with the expected one.
# Usage: TLA2TOOLS=/path/to/tla2tools.jar ./check.sh
set -u
cd "$(dirname "$0")" || exit 1
: "${TLA2TOOLS:?set TLA2TOOLS to the path of tla2tools.jar}"

metadir=$(mktemp -d)
trap 'rm -rf "$metadir"' EXIT

status=0
while read -r config expected; do
	output=$(java -XX:+UseParallelGC -cp "$TLA2TOOLS" tlc2.TLC -workers auto \
		-metadir "$metadir/$config" -config "$config.cfg" Mailbox.tla 2>&1)
	case "$output" in
	*"No error has been found"*) actual=pass ;;
	*"Invariant NoOverwrite is violated"*) actual=NoOverwrite ;;
	*"Invariant NoSkip is violated"*) actual=NoSkip ;;
	*) actual=error ;;
	esac
	states=$(grep -Eo '[0-9,]+ distinct states' <<<"$output" | tail -1)
	result=ok
	if [ "$actual" != "$expected" ]; then
		result=UNEXPECTED
		status=1
		echo "$output"
	fi
	printf '%-36s %-12s %-26s %s\n' "$config" "$actual" "$states" "$result"
done <<'CONFIGS'
current-lww-overwrite NoOverwrite
current-serial-overwrite pass
current-conflict-overwrite pass
current-serial-samehost-overwrite NoOverwrite
current-conflict-samehost-overwrite NoOverwrite
current-serial-skip NoSkip
fixed-lww NoOverwrite
fixed-serial pass
fixed-conflict pass
fixed-conflict-3nodes pass
CONFIGS
exit $status
