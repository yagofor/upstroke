#!/usr/bin/env bash
# Publishes a version from the maintainer's Mac. See docs/release.md.
#   tools/release.sh key        once: makes the signing key and puts it in the Keychain
#   tools/release.sh backup     copies the key to the clipboard, for a password manager
#   tools/release.sh restore    puts a backed-up key into the Keychain of a new Mac
#   tools/release.sh VERSION    1.2.3, or 1.2.3-test.1 for people on the test channel
set -euo pipefail
cd "$(dirname "$0")/.."
service=upstroke-release-key
work=$(mktemp -d); chmod 700 "$work"
trap 'git worktree remove --force "$work/source" >/dev/null 2>&1 || true; rm -rf "$work"' EXIT
stop() { echo "Stopped: $*" >&2; exit 1; }
yes_to() { local a; read -r -p "$1 Type yes to go on: " a; [ "$a" = yes ] || stop "nothing was changed after this question."; }
relsign() { "$work/relsign" "$@"; }
# The key goes through a pipe, because other programs can see the arguments of a command.
# -T "" makes the Keychain ask each time that something wants to read it.
store() { printf 'add-generic-password -a upstroke -s %s -T "" -w "%s"\n' "$service" "$1" | security -i; }
stored() { security find-generic-password -a upstroke -s "$service" >/dev/null 2>&1; }
# relsign is built before the key is read: no other program needs to see it.
load() { [ -x "$work/relsign" ] || stop "relsign is missing."; key=$(security find-generic-password -a upstroke -s "$service" -w) || stop "there is no key in the Keychain. Run: tools/release.sh key"; }

case ${1:-} in key | backup | restore) go build -o "$work/relsign" ./cmd/relsign ;; esac
case ${1:-} in
key)
  ! stored || stop "there is already a key. A second one would lock out everybody who has installed the app."
  grep -q '^var UpdateKeys = \[\]string{}$' internal/brand/brand.go || stop "internal/brand/brand.go already names a key. Use: tools/release.sh restore"
  public=$(relsign keygen "$work/key")
  store "$(cat "$work/key")"
  load; [ "$key" = "$(cat "$work/key")" ] || stop "the Keychain did not keep the key."
  sed -i.bak "s|^var UpdateKeys = \[\]string{}\$|var UpdateKeys = []string{\"$public\"}|" internal/brand/brand.go && rm internal/brand/brand.go.bak
  gofmt -l internal/brand | (! grep .) || stop "internal/brand/brand.go is broken."
  echo "The key is in your Keychain, and the app now knows its public half ($public)."
  echo "Next: tools/release.sh backup, then commit internal/brand/brand.go."
  exit ;;
backup)
  load
  trap 'printf "" | pbcopy; rm -rf "$work"' EXIT # also when this is interrupted
  trap 'exit 1' INT TERM HUP
  printf %s "$key" | pbcopy
  echo "The key is on the clipboard. Paste it into your password manager as \"Upstroke release key\"."
  read -r -p "Press Enter when it is saved. The clipboard is then cleared. "
  exit ;;
restore)
  ! stored || stop "there is already a key."
  read -r -s -p "Paste the key and press Enter (it is not shown): " key; echo
  public=$(RELEASE_KEY=$key relsign public) || stop "that is not a key."
  grep -qF "\"$public\"" internal/brand/brand.go || stop "the app does not know this key."
  store "$key"; echo "The key is back."; exit ;;
esac

version=${1:-}; tag=v$version
[[ $version =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-test\.[1-9][0-9]*)?$ ]] || stop "say a version, such as 1.2.3 or 1.2.3-test.1"
channel=stable; [[ $version == *-* ]] && channel=test
export GH_REPO; GH_REPO=$(sed -n 's/.*RepoOwner = "\(.*\)"/\1/p' internal/brand/brand.go)/$(sed -n 's/.*RepoName  = "\(.*\)"/\1/p' internal/brand/brand.go)
[ -z "$(git status --porcelain)" ] || stop "there are changes that are not committed."
git fetch -q origin main --tags
if git rev-parse -q --verify "refs/tags/$tag" >/dev/null; then
  # An earlier try goes on with the code that it has named, also if main has moved on.
  commit=$(git rev-parse "$tag^{commit}")
  git merge-base --is-ancestor "$commit" origin/main || stop "$tag names code that is not in main. Choose the next number."
  echo "Going on with $tag, which names $(git log -1 --format='%h, %s' "$commit")."
else
  commit=$(git rev-parse HEAD)
  [ "$commit" = "$(git rev-parse origin/main)" ] || stop "this is not the newest main on GitHub."
  [ -f "releases/$version.json" ] || stop "write what is new in releases/$version.json first."
  tools/notes.sh "$version" > "$work/notes.md"
  echo "This will be release $version ($channel):"; cat "$work/notes.md"
  yes_to "GitHub will test it and prepare a draft that nobody else sees."
  git tag "$tag"
fi
# An earlier try may have made the tag here without reaching GitHub.
there=$(git ls-remote origin "refs/tags/$tag" | cut -f1)
if [ -z "$there" ]; then
  git push -q origin "refs/tags/$tag"
elif [ "$there" != "$(git rev-parse "refs/tags/$tag")" ]; then
  stop "GitHub's $tag names other code. Choose the next number."
fi

echo "Waiting for the tests on GitHub (about 15 minutes)..."
for _ in $(seq 30); do
  run=$(gh run list --workflow release.yml --commit "$commit" --event push --json databaseId,headBranch --jq "map(select(.headBranch==\"$tag\"))[0].databaseId // empty")
  [ -n "$run" ] && break; sleep 5
done
[ -n "${run:-}" ] || stop "GitHub did not start. Look at the Actions page, then run this again."
gh run watch "$run" --exit-status >/dev/null || stop "the tests failed: https://github.com/$GH_REPO/actions/runs/$run"
draft=$(gh release view "$tag" --json isDraft --jq .isDraft) || stop "there is no draft of $tag on GitHub."
# A test version can be published while the fixed tag still names the one before: then only that is left to do.
[ "$draft" = true ] || [ "$channel" = test ] || stop "$tag is already published."

echo "Building the same version here, to be sure that GitHub built this code and nothing else..."
git worktree add -q --detach "$work/source" "$commit"
(cd "$work/source" && ./build.sh "$version" "$work/here" >/dev/null)
gh release download "$tag" --dir "$work/there"
mkdir "$work/signed"
for f in release.json release.json.sig; do [ ! -f "$work/there/$f" ] || mv "$work/there/$f" "$work/signed/"; done
package=upstroke-$version-windows-amd64.zip; setup=upstroke-setup-$version.exe
[ "$(ls "$work/there" | sort | tr '\n' ' ')" = "$(printf '%s\n' SHA256SUMS "$package" "$setup" | sort | tr '\n' ' ')" ] || stop "the draft holds other files than expected."
(cd "$work/here" && shasum -a 256 "$setup" "$package") > "$work/sums"
diff <(sort "$work/sums") <(sort "$work/there/SHA256SUMS") >/dev/null || stop "the list of checksums differs from the build on this computer."
for f in "$package" "$setup"; do cmp "$work/here/$f" "$work/there/$f" || stop "$f differs from the build on this computer. Do not publish."; done
echo "They are identical."

yes_to "This publishes $version for everybody on the $channel channel."
(cd "$work/source" && go build -o "$work/relsign" ./cmd/relsign)
if [ "$draft" = true ]; then
  load
  public=$(RELEASE_KEY=$key relsign public)
  # The source that is being released has to know the key, or nobody could update.
  grep -qF "\"$public\"" "$work/source/internal/brand/brand.go" || stop "the app does not know the key in the Keychain."
  RELEASE_KEY=$key relsign sign -version "$version" -channel "$channel" -notes "$work/source/releases/$version.json" "$work/signed" "windows-amd64=$work/here/$package"
  unset key
fi # else it is published already, and what people can see does not change any more
relsign verify "$work/signed" "$version" "$channel" "$work/here/$package" || stop "the signed release.json of $tag is not right."
[ "$draft" = false ] || gh release upload "$tag" "$work/signed/release.json" "$work/signed/release.json.sig" --clobber
if [ "$channel" = stable ]; then
  gh release edit "$tag" --draft=false --latest >/dev/null
else
  [ "$draft" = false ] || gh release edit "$tag" --draft=false --prerelease >/dev/null
  # Installed copies on the test channel look at one fixed tag, which names the numbered release.
  gh release view test >/dev/null 2>&1 || gh release create test --prerelease --target "$commit" --title "Test channel" --notes "The newest test version, for the app itself. People should take a numbered release." >/dev/null
  # Two tries can cross: the tag never goes back to an older version.
  last=$(gh release download test --pattern release.json --output - 2>/dev/null | sed -n 's/.*"version": *"\([^"]*\)".*/\1/p' | head -1) || last=
  if [ -n "$last" ] && [ "$last" != "$version" ] && [ "$(printf '%s\n' "$last" "$version" | sort -V | tail -1)" = "$last" ]; then
    echo "The test channel already names $last, which is newer."; exit
  fi
  gh release upload test "$work/signed/release.json" "$work/signed/release.json.sig" --clobber
fi
echo "Published: https://github.com/$GH_REPO/releases/tag/$tag"
