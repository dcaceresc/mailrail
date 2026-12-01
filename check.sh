#!/usr/bin/env bash
set -euo pipefail

scratch=$(mktemp -d)
trap 'rm -r "$scratch"' EXIT
go build -o "$scratch/mailrail.exe" .

printf '%s\n' 'Usage: mailrail [--help]' \
  '       mailrail google <login|inbox|logout> --client <path>' '' \
  "With no arguments, open Gmail setup using the build's OAuth configuration." \
  '  --help, -h  Show this help.' > "$scratch/expected"
for flag in --help -h; do
  "$scratch/mailrail.exe" "$flag" > "$scratch/out" 2> "$scratch/err"
  test ! -s "$scratch/err"
  diff -u "$scratch/expected" "$scratch/out"
done

printf '%s\n' 'Unexpected arguments. Run mailrail --help.' > "$scratch/expected"
for arg in --tui --web inbox; do
  code=0
  "$scratch/mailrail.exe" "$arg" > "$scratch/out" 2> "$scratch/err" || code=$?
  test "$code" -eq 2
  test ! -s "$scratch/out"
  diff -u "$scratch/expected" "$scratch/err"
done

printf '%s\n' 'Usage: mailrail google <login|inbox|logout> --client <path>' > "$scratch/expected"
"$scratch/mailrail.exe" google --help > "$scratch/out" 2> "$scratch/err"
test ! -s "$scratch/err"
diff -u "$scratch/expected" "$scratch/out"

code=0
"$scratch/mailrail.exe" google login --client > "$scratch/out" 2> "$scratch/err" || code=$?
test "$code" -eq 2
test ! -s "$scratch/out"
diff -u "$scratch/expected" "$scratch/err"

printf '%s\n' 'could not open Google Desktop app OAuth client file' > "$scratch/expected"
for action in login inbox logout; do
  code=0
  "$scratch/mailrail.exe" google "$action" --client "$scratch/missing.json" > "$scratch/out" 2> "$scratch/err" || code=$?
  test "$code" -eq 1
  test ! -s "$scratch/out"
  diff -u "$scratch/expected" "$scratch/err"
done
