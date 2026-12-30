#!/usr/bin/env bash
# Builds the Windows package and the setup file. Works on any system with Go.
#   ./build.sh VERSION [OUT_DIR]
# MCP_SERVER can name another server program, for tests.
set -euo pipefail
cd "$(dirname "$0")"
version=${1:?version}; out=${2:-dist}
mkdir -p "$out"; out=$(cd "$out" && pwd) # the MCP server is built from another folder
id=$(sed -n 's/^\tID = "\(.*\)"$/\1/p' internal/brand/brand.go)
module=$(sed -n 's/^module //p' go.mod)
stage="$out/stage-$version"
trap 'rm -rf "$stage" cmd/app/rsrc_windows_amd64.syso' EXIT # also after a failure
rm -rf "$stage"; mkdir -p "$stage"
if [ -n "${MCP_SERVER:-}" ]; then
  cp "$MCP_SERVER" "$stage/$id-mcp.exe"
else
  CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -C mcp -trimpath -buildvcs=false -ldflags "-s -w" -o "$stage/$id-mcp.exe" ./cmd/upstroke-mcp
fi
sum=$( (sha256sum "$stage/$id-mcp.exe" 2>/dev/null || shasum -a 256 "$stage/$id-mcp.exe") | cut -c1-64)
[[ $sum =~ ^[0-9a-f]{64}$ ]] # the app starts only this file as administrator
go run ./cmd/relsign resources cmd/app "$version"
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -buildvcs=false -o "$stage/$id.exe" \
  -ldflags "-s -w -H windowsgui -X $module/internal/brand.Version=$version -X $module/internal/install.serverSum=$sum" ./cmd/app
test -s "$stage/$id.exe"; test -s "$stage/$id-mcp.exe"
cp LICENSE "$stage/"
cat THIRD_PARTY_NOTICES.txt mcp/THIRD_PARTY_NOTICES.txt > "$stage/THIRD_PARTY_NOTICES.txt"
go run ./cmd/relsign pack "$out/$id-$version-windows-amd64.zip" "$stage"/*
go run ./cmd/relsign setup "$stage/$id.exe" "$out/$id-$version-windows-amd64.zip" "$out/$id-setup-$version.exe"
ls -l "$out"
