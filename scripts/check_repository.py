#!/usr/bin/env python3
"""Check required repository files, Go version pins, and local Markdown links."""
import argparse
import json
from pathlib import Path
import re
import sys
from urllib.parse import unquote

ROOT = Path(__file__).resolve().parents[1]
LINK = re.compile(r"(?<!!)\[[^\]]+\]\((?:<([^>]+)>|([^\s)]+))\)")


def validate(root=ROOT):
    root = root.resolve()
    spec = json.loads((root / "dev/environment-spec.json").read_text())
    required = spec["required_files"]
    if len(required) != len(set(required)):
        raise ValueError("Duplicate required file")
    for path in required:
        item = root / path
        if not item.is_file() or item.is_symlink() or not item.resolve().is_relative_to(root):
            raise ValueError("Required file missing or unsafe: " + path)
    version = spec["go"]["version"]
    if (root / ".go-version").read_text().strip() != version:
        raise ValueError("Go SDK pin mismatch")
    if not re.search(r"^go " + re.escape(version) + "$", (root / "go.mod").read_text(), re.MULTILINE):
        raise ValueError("go.mod version mismatch")
    for path in required:
        if not path.endswith(".md"):
            continue
        for match in LINK.finditer((root / path).read_text()):
            target = (match.group(1) or match.group(2)).split("#", 1)[0]
            if not target or re.match(r"[a-zA-Z][a-zA-Z0-9+.-]*:", target):
                continue
            destination = ((root / path).parent / unquote(target)).resolve()
            if not destination.is_relative_to(root) or not destination.exists():
                raise ValueError(f"Broken or escaping Markdown link: {path} -> {target}")

    return "PASS: required files, Go version pins, and local Markdown links"


def main():
    argparse.ArgumentParser(description=__doc__).parse_args()
    try:
        print(validate())
    except (OSError, ValueError, KeyError) as error:
        print(f"FAIL: {error}", file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
