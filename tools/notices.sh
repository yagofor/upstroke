#!/usr/bin/env bash
# Writes THIRD_PARTY_NOTICES.txt: the licences of everything inside the Windows program.
# Run in the folder with go.mod after changing dependencies. If a licence is missing, the
# file stays as it was.
set -euo pipefail
new=$(mktemp THIRD_PARTY_NOTICES.XXXXXX); trap 'rm -f "$new"' EXIT
modules=$(GOOS=windows go list -deps -f '{{with .Module}}{{if .Version}}{{.Path}} {{.Version}}|{{.Dir}}/LICENSE{{end}}{{end}}' ./cmd/... | sort -u)
[ -n "$modules" ]
{
  echo "This program contains the following software of others."
  while IFS='|' read -r name file; do
    [ -n "$name" ] || continue
    [ -s "$file" ] || { echo "$name has no licence at $file" >&2; exit 1; }
    printf '\n\n======== %s ========\n\n' "$name"
    tr -d '\r' < "$file"
  done <<< "Geist typeface|ui/geist-license.txt
Go standard library|$(go env GOROOT)/LICENSE
$modules"
} > "$new"
chmod 644 "$new"
mv "$new" THIRD_PARTY_NOTICES.txt
