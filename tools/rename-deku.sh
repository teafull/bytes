#!/usr/bin/env bash
# Stage 1 pure mechanical rename script: github.com/teafull/bytes -> github.com/teafull/deku
# Replayable on origin/main (commit 973644c).
# Usage: bash tools/rename-deku.sh

set -euo pipefail

python3 - <<'PY'
import pathlib
import re

root = pathlib.Path(".")

# 1. go.mod
go_mod = root / "go.mod"
text = go_mod.read_text(encoding="utf-8")
new_text = re.sub(
    r"^module github\.com/teafull/bytes$",
    "module github.com/teafull/deku",
    text,
    flags=re.MULTILINE,
)
if new_text != text:
    go_mod.write_text(new_text, encoding="utf-8")

# 2. All .go files (excluding testdata/)
for path in sorted(root.rglob("*.go")):
    if "testdata" in path.parts:
        continue
    text = path.read_text(encoding="utf-8")
    new_text = text
    # package clause
    new_text = re.sub(r"^package bytes$", "package deku", new_text, flags=re.MULTILINE)
    # import paths
    new_text = new_text.replace('"github.com/teafull/bytes', '"github.com/teafull/deku')
    # error prefix string literals ("bytes: ...)
    new_text = new_text.replace('"bytes: ', '"deku: ')
    # doc comment reference to *bytes.ConfigError
    new_text = new_text.replace("*bytes.ConfigError", "*deku.ConfigError")
    # demo/main.go qualified calls
    if path == pathlib.Path("demo/main.go"):
        new_text = new_text.replace("bytes.Marshal(", "deku.Marshal(")
        new_text = new_text.replace("bytes.Unmarshal(", "deku.Unmarshal(")
    if new_text != text:
        path.write_text(new_text, encoding="utf-8")

# 3. Markdown docs: package/import references only
for path in sorted(root.glob("*.md")):
    text = path.read_text(encoding="utf-8")
    new_text = text
    new_text = new_text.replace("github.com/teafull/bytes", "github.com/teafull/deku")
    new_text = new_text.replace("bytes.Marshal(", "deku.Marshal(")
    new_text = new_text.replace("bytes.Unmarshal(", "deku.Unmarshal(")
    if new_text != text:
        path.write_text(new_text, encoding="utf-8")
PY
