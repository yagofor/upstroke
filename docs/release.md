# Making a release

An installed copy accepts an update only if it is signed with the release key. The key never goes to
GitHub, so somebody who takes over the GitHub account still cannot send code to people's computers.

## Once

On a Mac with [Go](https://go.dev/dl/) and the [GitHub CLI](https://cli.github.com) (`gh auth login`):

1. `tools/release.sh key` makes the key, puts it in the Mac's Keychain and writes its public half
   into `internal/brand/brand.go`.
2. `tools/release.sh backup` copies the key to the clipboard. Save it in a password manager.
   **If the key is lost, installed copies can never be updated again.** Never put it in a file in
   this folder, a chat or a mail.
3. Commit `internal/brand/brand.go` and push it.

## Every time

1. Write what is new in `releases/VERSION.json`, in short lines for people who make music:
   `{"en": ["…"], "tr": ["…"]}`. Commit and push to `main`.
2. `tools/release.sh VERSION`

The script asks before it starts and again before it publishes. In between:

- it tags the version, and [release.yml](../.github/workflows/release.yml) tests it on Windows and
  prepares a draft that only maintainers see;
- it builds the same code on this computer and compares every byte with GitHub's files;
- it signs `release.json`, which holds the version, the size and the SHA-256 of the package.

If it stops, fix the reason and run it again; it goes on where it was. That also works for a test
version that is published while the release `test` still names the one before: what has been signed
and published is used again, never signed anew.

`1.2.3` goes to everybody. `1.2.3-test.1` goes only to people who turned on test versions in
Settings. The installed app reads `release.json` of stable versions from the latest release, and of
test versions from the release with the fixed tag `test`. The package itself always comes from the
numbered release, so an offer stays good while a newer version appears. The release `test` gets new
files each time, so leave GitHub's "immutable releases" off.

## Taking a version back

Installed copies never go to a lower number. Publish the previous code again with a higher number.
People can also press "Go back to the previous version" in Settings.

## Replacing the key

`brand.UpdateKeys` has room for two. Ship a version that knows the old and the new key, signed with
the old one. Sign with the new one only after people have had time to update. If the key was
stolen, do the same at once and tell people: whoever has the key and the GitHub account can send
an update.

## Settings of the repository

- Two-factor sign-in for every maintainer.
- Actions: read-only token by default; approval for runs by all outside contributors.
- Security: private vulnerability reporting, secret scanning with push protection, Dependabot alerts.
- Rules: `main` and tags `v*` cannot be force-pushed or deleted.
