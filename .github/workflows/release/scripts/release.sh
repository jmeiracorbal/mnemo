#!/usr/bin/env bash
# Release workflow only: validate the package contract and publish an
# independently verified draft. No public release exists until the final PATCH.
set -euo pipefail

fail() {
  printf 'release: %s\n' "$*" >&2
  exit 1
}

payloads=(
  mnemo-darwin-amd64
  mnemo-darwin-arm64
  mnemo-linux-amd64
  mnemo-linux-arm64
  mnemo-scripts.tar.gz
)
assets=()
for payload in "${payloads[@]}"; do
  assets+=("$payload" "$payload.sha256")
done

validate_assets() {
  shopt -s dotglob nullglob
  local entries=(*)
  shopt -u dotglob nullglob
  [[ "${#entries[@]}" -eq "${#assets[@]}" ]] ||
    fail "expected exactly ${#assets[@]} release assets"
  local asset
  for asset in "${assets[@]}"; do
    [[ -f "$asset" && ! -L "$asset" && -s "$asset" ]] ||
      fail "missing, empty or invalid asset: $asset"
  done
  local payload
  for payload in "${payloads[@]}"; do
    # Compare against a canonical single-file checksum, never execute a
    # supplied checksum manifest that could name an unrelated file.
    cmp -s "$payload.sha256" <(sha256sum "$payload") ||
      fail "checksum mismatch: $payload"
  done
  tar -tzf mnemo-scripts.tar.gz >/dev/null ||
    fail "invalid scripts archive"
}

publish_release() {
  local tag="$1"
  [[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]] ||
    fail "invalid release tag: $tag"
  local repository="${GITHUB_REPOSITORY:?GITHUB_REPOSITORY is required}"
  local prerelease=false latest=legacy
  local flags=()
  if [[ "$tag" == *-* ]]; then
    prerelease=true
    latest=false
    flags+=(--prerelease)
  fi

  # Enumerate drafts and published releases explicitly; a failed lookup is
  # an error, never permission to create a competing release for the tag.
  local existing
  existing=$(gh api --paginate "repos/$repository/releases?per_page=100" --jq '.[] | .tag_name')
  if grep -Fxq -- "$tag" <<< "$existing"; then
    fail "release already exists for $tag; inspect its state before retrying"
  fi

  # A failed upload or verification leaves a draft for explicit inspection.
  gh release create "$tag" --repo "$repository" --verify-tag --draft \
    --title "$tag" --generate-notes "${flags[@]}" "${assets[@]}"

  local release release_id remote asset checksum size
  release=$(gh release view "$tag" --repo "$repository" \
    --json databaseId,isDraft,isPrerelease,tagName)
  release_id=$(jq -er --arg tag "$tag" --argjson prerelease "$prerelease" \
    'select(.tagName == $tag and .isDraft == true and .isPrerelease == $prerelease)
     | .databaseId | select(type == "number" and . > 0)' <<< "$release") ||
    fail "release is not the expected draft"

  remote=$(gh api "repos/$repository/releases/$release_id/assets?per_page=100")
  jq -e --argjson count "${#assets[@]}" \
    'type == "array" and length == $count' <<< "$remote" >/dev/null ||
    fail "remote release asset count differs from the verified package"
  for asset in "${assets[@]}"; do
    checksum=$(sha256sum "$asset")
    checksum="${checksum%% *}"
    size=$(stat -c '%s' -- "$asset")
    jq -e --arg name "$asset" --arg digest "sha256:$checksum" --argjson size "$size" \
      '[.[] | select(.name == $name and .state == "uploaded"
          and .digest == $digest and .size == $size)] | length == 1' \
      <<< "$remote" >/dev/null ||
      fail "remote asset failed verification: $asset"
  done

  # Address the exact verified draft by its immutable release ID, not by a
  # mutable tag lookup. Publication is the sole public visibility transition.
  gh api --method PATCH "repos/$repository/releases/$release_id" \
    -F draft=false -f make_latest="$latest" --jq .html_url
}

[[ $# -ge 2 ]] || fail "usage: release.sh validate DIR | publish DIR TAG"
operation="$1"
directory="$2"
case "$operation" in
  validate) [[ $# -eq 2 ]] || fail "validate requires an asset directory" ;;
  publish) [[ $# -eq 3 ]] || fail "publish requires an asset directory and a tag" ;;
  *) fail "unknown operation: $operation" ;;
esac
cd -- "$directory"
validate_assets
if [[ "$operation" == publish ]]; then
  publish_release "$3"
fi
