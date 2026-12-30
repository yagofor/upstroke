#!/usr/bin/env bash
# Writes THIRD_PARTY_NOTICES.txt: the licences of everything inside the Windows program.
# Run in the folder with go.mod after changing dependencies. If anything is missing,
# the old file stays.
set -euo pipefail
new=$(mktemp THIRD_PARTY_NOTICES.XXXXXX)
trap 'rm -f "$new"' EXIT

list=$(GOOS=windows GOARCH=amd64 go list -deps -f '{{with .Module}}{{if .Version}}{{.Path}} {{.Version}}|{{.Dir}}/LICENSE{{end}}{{end}}' ./cmd/...)
list=$(sort -u <<<"$list" | sed '/^$/d')
go_licence="$(go env GOROOT)/LICENSE"
test -n "$list"

echo "Upstroke MCP contains the following software of others." >"$new"
while IFS='|' read -r name file; do
  if ! test -s "$file"; then
    echo "no licence for $name" >&2
    exit 1
  fi
  { printf '\n\n======== %s ========\n\n' "$name"; tr -d '\r' <"$file"; } >>"$new"
done <<<"Go standard library|$go_licence
$list"
chmod 644 "$new"
mv "$new" THIRD_PARTY_NOTICES.txt
