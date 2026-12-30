#!/usr/bin/env bash
# Prints the text of a GitHub release from releases/VERSION.json.
set -euo pipefail
cd "$(dirname "$0")/.."
python3 -I - "releases/${1:?version}.json" <<'P'
import json, sys
notes = json.load(open(sys.argv[1], encoding="utf-8"))
assert set(notes) == {"en", "tr"}, "the notes need en and tr"
for lang in ("en", "tr"):
    assert notes[lang] and all(isinstance(x, str) and x.strip() for x in notes[lang]), "empty notes"
print("\n".join("- " + x for x in notes["en"]))
print("\n**Türkçe**\n")
print("\n".join("- " + x for x in notes["tr"]))
P
