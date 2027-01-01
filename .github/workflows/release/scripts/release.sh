#!/usr/bin/env bash
# Release workflow only: validate the package and attach it to the release
# already published by its maintainer. Never create a tag or release.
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

verify_release() {
  local repository="$1" tag="$2" id="$3" release
  release=$(gh api "repos/$repository/releases/$id")
  jq -e --arg tag "$tag" --argjson id "$id" \
    '.id == $id and .tag_name == $tag and .draft == false and .published_at != null' \
    <<< "$release" >/dev/null || fail "not the selected published release"
}

verify_remote_asset() {
  local remote="$1" asset="$2" checksum size
  checksum=$(sha256sum "$asset")
  checksum="${checksum%% *}"
  size=$(stat -c '%s' -- "$asset")
  jq -e --arg name "$asset" --arg digest "sha256:$checksum" --argjson size "$size" \
    '[.[] | select(.name == $name and .state == "uploaded"
        and .digest == $digest and .size == $size)] | length == 1' \
    <<< "$remote" >/dev/null || fail "remote asset failed verification: $asset"
}

attach_release() {
  local tag="$1" id="$2"
  [[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]] ||
    fail "invalid release tag: $tag"
  [[ "$id" =~ ^[1-9][0-9]*$ ]] || fail "invalid release ID"
  local repository="${GITHUB_REPOSITORY:?GITHUB_REPOSITORY is required}"
  verify_release "$repository" "$tag" "$id"

  local remote asset name count
  remote=$(gh api --paginate "repos/$repository/releases/$id/assets?per_page=100" --slurp | jq -ce 'add // []')
  jq -e 'type == "array" and (map(.name) | length == (unique | length))' <<< "$remote" >/dev/null ||
    fail "ambiguous release assets"
  # Check every existing asset before writing anything. A partially uploaded
  # release can be completed only if its existing files match this package.
  while IFS= read -r name; do
    [[ -n "$name" ]] || fail "empty remote asset name"
    local known=false
    for asset in "${assets[@]}"; do
      if [[ "$asset" == "$name" ]]; then known=true; break; fi
    done
    [[ "$known" == true ]] || fail "unexpected remote asset: $name"
    verify_remote_asset "$remote" "$name"
  done < <(jq -r '.[].name' <<< "$remote")

  for asset in "${assets[@]}"; do
    count=$(jq -r --arg name "$asset" '[.[] | select(.name == $name)] | length' <<< "$remote")
    if [[ "$count" == 0 ]]; then
      # Address the exact release by ID. No overwrite, delete or release PATCH.
      gh api --method POST "https://uploads.github.com/repos/$repository/releases/$id/assets?name=$asset" \
        -H 'Content-Type: application/octet-stream' --input "$asset" >/dev/null
    fi
  done

  verify_release "$repository" "$tag" "$id"
  remote=$(gh api --paginate "repos/$repository/releases/$id/assets?per_page=100" --slurp | jq -ce 'add // []')
  jq -e --argjson count "${#assets[@]}" 'type == "array" and length == $count' \
    <<< "$remote" >/dev/null || fail "remote release asset count differs from the verified package"
  for asset in "${assets[@]}"; do
    verify_remote_asset "$remote" "$asset"
  done
}

[[ $# -ge 2 ]] || fail "usage: release.sh validate DIR | attach DIR TAG RELEASE_ID"
operation="$1"
directory="$2"
case "$operation" in
  validate) [[ $# -eq 2 ]] || fail "validate requires an asset directory" ;;
  attach) [[ $# -eq 4 ]] || fail "attach requires an asset directory, tag and release ID" ;;
  *) fail "unknown operation: $operation" ;;
esac
cd -- "$directory"
validate_assets
if [[ "$operation" == attach ]]; then
  attach_release "$3" "$4"
fi
