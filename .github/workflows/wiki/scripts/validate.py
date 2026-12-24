#!/usr/bin/env python3
"""Check wiki navigation, local links and Markdown fence balance."""
import re
import sys
from pathlib import Path


def main():
    root = Path(sys.argv[1])
    pages = {path.stem: path for path in root.glob("*.md")}
    errors = []

    for required in ("Home", "_Sidebar", "_Footer"):
        if required not in pages:
            errors.append(f"Missing {required}.md")
    if errors:
        raise SystemExit("\n".join(errors))

    local_link = re.compile(r"\]\(([A-Za-z0-9_-]+)(?:#[A-Za-z0-9_-]+)?\)")
    private_reference = re.compile(
        r"docs\.google\.com|drive\.google\.com|ADR-\d{4}", re.I
    )
    indexed = set(local_link.findall(pages["_Sidebar"].read_text(encoding="utf-8")))
    for name in sorted(pages.keys() - {"_Sidebar", "_Footer"}):
        if name not in indexed:
            errors.append(f"{name}.md is missing from the sidebar")

    for name, path in sorted(pages.items()):
        text = path.read_text(encoding="utf-8")
        if private_reference.search(text):
            errors.append(f"{path}: private documentation reference")
        if len(re.findall(r"^\x60{3}", text, flags=re.M)) % 2:
            errors.append(f"{path}: unbalanced fenced code block")
        for destination in local_link.findall(text):
            if destination not in pages:
                errors.append(f"{path}: missing wiki page {destination}")

    if errors:
        raise SystemExit("\n".join(errors))
    print(f"Validated {len(pages)} Markdown files.")


if __name__ == "__main__":
    main()
