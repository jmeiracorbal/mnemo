#!/usr/bin/env bash
set -euo pipefail
# Public installation examples must follow latest or a user-selected tag,
# never a concrete version that requires a post-release documentation commit.
pattern="MNEMO_VERSION[[:space:]]*=[[:space:]]*['\"]?v?[0-9]+\.[0-9]+\.[0-9]+|github\.com/jmeiracorbal/mnemo/releases/(download|tag)/v[0-9]+\.[0-9]+\.[0-9]+"
if git grep -n -E "$pattern" -- README.md docs/README*.md .wiki/ install.sh docs/maintainers/releases.md; then
  echo 'Installation documentation must not hard-code a release tag.' >&2
  exit 1
else
  status=$?
  [[ "$status" -eq 1 ]] || exit "$status"
fi
