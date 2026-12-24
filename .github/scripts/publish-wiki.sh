#!/usr/bin/env bash
set -euo pipefail

: "${GITHUB_REPOSITORY:?}"
: "${GH_TOKEN:?}"
source_dir="$(pwd)/.wiki"
test -f "$source_dir/Home.md"
test -f "$source_dir/_Sidebar.md"

workspace="$(mktemp -d)"
trap 'rm -rf "$workspace"' EXIT
wiki_dir="$workspace/wiki"

# Keep the token out of remote URLs and persist no credentials on disk.
auth="$(printf 'x-access-token:%s' "$GH_TOKEN" | base64 -w0)"
printf '::add-mask::%s\n' "$auth"
export GIT_CONFIG_COUNT=1
export GIT_CONFIG_KEY_0=http.https://github.com/.extraheader
export GIT_CONFIG_VALUE_0="AUTHORIZATION: basic $auth"

git clone --quiet "https://github.com/${GITHUB_REPOSITORY}.wiki.git" "$wiki_dir"

# Refuse to discard existing pages or assets that have not been migrated.
git -C "$wiki_dir" ls-files -z > "$workspace/tracked"
while IFS= read -r -d '' path; do
    if [[ ! -f "$source_dir/$path" ]]; then
        printf 'Unmigrated wiki file: %s\n' "$path" >&2
        exit 1
    fi
done < "$workspace/tracked"

rsync -a --exclude='/.git' --delete "$source_dir/" "$wiki_dir/"
git -C "$wiki_dir" add -A
if git -C "$wiki_dir" diff --cached --quiet; then
    echo "Wiki is already current."
    exit 0
fi

git -C "$wiki_dir" -c user.name='github-actions[bot]' \
    -c user.email='41898282+github-actions[bot]@users.noreply.github.com' \
    commit -m "docs: publish wiki from $(git rev-parse --short HEAD)"
git -C "$wiki_dir" push
