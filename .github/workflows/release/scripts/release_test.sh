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
export MOCK_REMOTE="$fixture/remote.json" MOCK_LOG="$fixture/gh.log" MOCK_STATE="$fixture/state.json"
export MOCK_TAG=v9.9.9 MOCK_MODE=ok
export PATH="$fixture/bin:$PATH"

cat > "$fixture/bin/gh" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
case "$1 $2" in
  'api repos/example/mnemo/releases/42')
    echo view >> "$MOCK_LOG"
    [[ "$MOCK_MODE" != lookup-failed ]]
    draft=false
    [[ "$MOCK_MODE" != draft ]] || draft=true
    tag="$MOCK_TAG"
    [[ "$MOCK_MODE" != wrong-tag ]] || tag=v9.9.8
    jq -cn --arg tag "$tag" --argjson draft "$draft" '{id:42,tag_name:$tag,draft:$draft,published_at:"synthetic"}'
    ;;
  'api --paginate')
    [[ "$3" == 'repos/example/mnemo/releases/42/assets?per_page=100' && "$4" == --slurp ]]
    echo assets >> "$MOCK_LOG"
    [[ "$MOCK_MODE" != assets-failed ]]
    jq -c '[.]' "$MOCK_STATE"
    ;;
  'api --method')
    [[ "$3" == POST && "$4" == https://uploads.github.com/repos/example/mnemo/releases/42/assets?name=* ]]
    [[ "$5" == -H && "$6" == 'Content-Type: application/octet-stream' && "$7" == --input ]]
    name="$8"
    [[ "$4" == "https://uploads.github.com/repos/example/mnemo/releases/42/assets?name=$name" ]]
    echo "upload $name" >> "$MOCK_LOG"
    [[ "$MOCK_MODE" != upload-failed ]]
    jq -e --arg name "$name" '[.[] | select(.name == $name)] | length == 0' "$MOCK_STATE" >/dev/null
    jq --slurpfile all "$MOCK_REMOTE" --arg name "$name" '. + [$all[0][] | select(.name == $name)]' "$MOCK_STATE" > "$MOCK_STATE.next"
    mv "$MOCK_STATE.next" "$MOCK_STATE"
    if [[ "$MOCK_MODE" == bad-upload ]]; then
      jq '.[-1].digest = "sha256:wrong"' "$MOCK_STATE" > "$MOCK_STATE.next"
      mv "$MOCK_STATE.next" "$MOCK_STATE"
    fi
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
assert_no_upload() {
  if grep -q '^upload ' "$MOCK_LOG"; then
    echo 'invalid release received assets' >&2
    exit 1
  fi
}
reset() {
  : > "$MOCK_LOG"
  printf '[]\n' > "$MOCK_STATE"
  export MOCK_MODE=ok
}
bash "$release" validate "$fixture/assets"
reset
cp "$fixture/assets/mnemo-linux-amd64" "$fixture/original"
printf 'corrupt\n' >> "$fixture/assets/mnemo-linux-amd64"
expect_failure attach "$fixture/assets" "$MOCK_TAG" 42
[[ ! -s "$MOCK_LOG" ]]
mv "$fixture/original" "$fixture/assets/mnemo-linux-amd64"
mv "$fixture/assets/mnemo-linux-amd64.sha256" "$fixture/missing"
expect_failure attach "$fixture/assets" "$MOCK_TAG" 42
[[ ! -s "$MOCK_LOG" ]]
mv "$fixture/missing" "$fixture/assets/mnemo-linux-amd64.sha256"
touch "$fixture/assets/.unexpected"
expect_failure attach "$fixture/assets" "$MOCK_TAG" 42
[[ ! -s "$MOCK_LOG" ]]
rm "$fixture/assets/.unexpected"
for mode in lookup-failed draft wrong-tag assets-failed; do
  reset
  export MOCK_MODE="$mode"
  expect_failure attach "$fixture/assets" "$MOCK_TAG" 42
  assert_no_upload
done
for filter in '.[0:1] | .[0].digest = "wrong"' '.[0:1] | .[0].size += 1' '.[0:1] | .[0].state = "starter"' '.[0:1] | .[0].name = "unexpected"' '[.[0], .[0]]'; do
  reset
  jq "$filter" "$MOCK_REMOTE" > "$MOCK_STATE"
  expect_failure attach "$fixture/assets" "$MOCK_TAG" 42
  assert_no_upload
done
for mode in upload-failed bad-upload; do
  reset
  export MOCK_MODE="$mode"
  expect_failure attach "$fixture/assets" "$MOCK_TAG" 42
  grep -q '^upload ' "$MOCK_LOG"
done
for tag in v9.9.9 v9.9.9-rc.1; do
  reset
  export MOCK_TAG="$tag"
  bash "$release" attach "$fixture/assets" "$tag" 42
  [[ "$(grep -c '^upload ' "$MOCK_LOG")" == 10 ]]
  : > "$MOCK_LOG"
  bash "$release" attach "$fixture/assets" "$tag" 42
  assert_no_upload
  reset
  jq '.[0:2]' "$MOCK_REMOTE" > "$MOCK_STATE"
  bash "$release" attach "$fixture/assets" "$tag" 42
  [[ "$(grep -c '^upload ' "$MOCK_LOG")" == 8 ]]
done
printf 'release validation and attachment contract passed\n'
