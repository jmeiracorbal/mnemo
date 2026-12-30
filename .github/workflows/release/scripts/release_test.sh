#!/usr/bin/env bash
# Execute the production release script against isolated artifact fixtures
# and a strict fake gh CLI. Nothing can be uploaded by these tests.
set -euo pipefail
root=$(cd "$(dirname "$0")/../../../.." && pwd)
release="$root/.github/workflows/release/scripts/release.sh"
fixture=$(mktemp -d)
trap 'rm -rf "$fixture"' EXIT
mkdir -p "$fixture/assets" "$fixture/scripts" "$fixture/bin"
printf 'fixture\n' > "$fixture/scripts/hook.sh"
for platform in darwin-amd64 darwin-arm64 linux-amd64 linux-arm64; do
  printf 'binary for %s\n' "$platform" > "$fixture/assets/mnemo-$platform"
done
tar -czf "$fixture/assets/mnemo-scripts.tar.gz" -C "$fixture" scripts/
(
  cd "$fixture/assets"
  for file in *; do
    sha256sum "$file" > "$file.sha256"
  done
  for file in *; do
    checksum=$(sha256sum "$file")
    jq -cn --arg name "$file" --arg digest "sha256:${checksum%% *}" \
      --argjson size "$(stat -c '%s' "$file")" \
      '{name:$name,digest:$digest,size:$size,state:"uploaded"}'
  done | jq -s '.' > "$fixture/remote.json"
)
export GITHUB_REPOSITORY=example/mnemo
export MOCK_REMOTE="$fixture/remote.json" MOCK_LOG="$fixture/gh.log"
export MOCK_TAG=v9.9.9 MOCK_PRERELEASE=false MOCK_MODE=ok
export PATH="$fixture/bin:$PATH"

cat > "$fixture/bin/gh" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
case "$1 $2" in
  'api --paginate')
    [[ "$3" == 'repos/example/mnemo/releases?per_page=100' ]]
    echo list >> "$MOCK_LOG"
    case "$MOCK_MODE" in
      existing) printf '%s\n' "$MOCK_TAG" ;;
      list-failed) exit 1 ;;
      *) printf 'v9.9.8\n' ;;
    esac
    ;;
  'release create')
    [[ "$3" == "$MOCK_TAG" ]]
    [[ "$*" == *" --verify-tag --draft "* ]]
    [[ "$*" == *" --repo example/mnemo "* ]]
    [[ "$*" == *" --generate-notes "* ]]
    if [[ "$MOCK_PRERELEASE" == true ]]; then
      [[ "$*" == *" --prerelease "* ]]
    else
      [[ "$*" != *" --prerelease "* ]]
    fi
    for name in mnemo-{darwin,linux}-{amd64,arm64} mnemo-scripts.tar.gz; do
      [[ "$*" == *" $name $name.sha256"* ]]
    done
    echo create >> "$MOCK_LOG"
    [[ "$MOCK_MODE" != upload-failed ]]
    ;;
  'release view')
    [[ "$3" == "$MOCK_TAG" ]]
    echo view >> "$MOCK_LOG"
    draft=true
    [[ "$MOCK_MODE" != not-draft ]] || draft=false
    jq -cn --arg tag "$MOCK_TAG" --argjson draft "$draft" \
      --argjson pre "$MOCK_PRERELEASE" \
      '{databaseId:42,tagName:$tag,isDraft:$draft,isPrerelease:$pre}'
    ;;
  'api repos/example/mnemo/releases/42/assets?per_page=100')
    echo assets >> "$MOCK_LOG"
    case "$MOCK_MODE" in
      missing) jq '.[0:-1]' "$MOCK_REMOTE" ;;
      digest) jq '.[0].digest = "sha256:wrong"' "$MOCK_REMOTE" ;;
      size) jq '.[0].size += 1' "$MOCK_REMOTE" ;;
      incomplete) jq '.[0].state = "starter"' "$MOCK_REMOTE" ;;
      *) cat "$MOCK_REMOTE" ;;
    esac
    ;;
  'api --method')
    [[ "$3" == PATCH && "$4" == repos/example/mnemo/releases/42 ]]
    [[ "$5" == -F && "$6" == draft=false && "$7" == -f ]]
    if [[ "$MOCK_PRERELEASE" == true ]]; then
      [[ "$8" == make_latest=false ]]
    else
      [[ "$8" == make_latest=legacy ]]
    fi
    echo publish >> "$MOCK_LOG"
    ;;
  *) echo "unexpected gh arguments: $*" >&2; exit 1 ;;
esac
MOCK
chmod +x "$fixture/bin/gh"

expect_failure() {
  if bash "$release" "$@" > "$fixture/failure.log" 2>&1; then
    printf 'unexpected success: %s\n' "$*" >&2
    exit 1
  fi
}
assert_not_published() {
  if grep -qx publish "$MOCK_LOG"; then
    echo 'invalid release was published' >&2
    exit 1
  fi
}
bash "$release" validate "$fixture/assets"
cp "$fixture/assets/mnemo-linux-amd64" "$fixture/original"
printf 'corrupt\n' >> "$fixture/assets/mnemo-linux-amd64"
: > "$MOCK_LOG"
expect_failure publish "$fixture/assets" "$MOCK_TAG"
[[ ! -s "$MOCK_LOG" ]]
mv "$fixture/original" "$fixture/assets/mnemo-linux-amd64"
mv "$fixture/assets/mnemo-linux-amd64.sha256" "$fixture/missing"
expect_failure publish "$fixture/assets" "$MOCK_TAG"
[[ ! -s "$MOCK_LOG" ]]
mv "$fixture/missing" "$fixture/assets/mnemo-linux-amd64.sha256"
touch "$fixture/assets/.unexpected"
expect_failure publish "$fixture/assets" "$MOCK_TAG"
[[ ! -s "$MOCK_LOG" ]]
rm "$fixture/assets/.unexpected"
for mode in existing list-failed; do
  export MOCK_MODE="$mode"
  : > "$MOCK_LOG"
  expect_failure publish "$fixture/assets" "$MOCK_TAG"
  diff -u <(printf 'list\n') "$MOCK_LOG"
done
for mode in upload-failed not-draft missing digest size incomplete; do
  export MOCK_MODE="$mode"
  : > "$MOCK_LOG"
  expect_failure publish "$fixture/assets" "$MOCK_TAG"
  assert_not_published
  grep -qx create "$MOCK_LOG"
done
export MOCK_MODE=ok
for tag in v9.9.9 v9.9.9-rc.1; do
  export MOCK_TAG="$tag"
  export MOCK_PRERELEASE=false
  [[ "$tag" != *-* ]] || export MOCK_PRERELEASE=true
  : > "$MOCK_LOG"
  bash "$release" publish "$fixture/assets" "$tag"
  diff -u <(printf 'list\ncreate\nview\nassets\npublish\n') "$MOCK_LOG"
done
printf 'release validation and publication ordering passed\n'
