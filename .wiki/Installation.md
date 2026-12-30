# Installation

Mnemo publishes macOS and Linux binaries for amd64 and arm64. The installer downloads the selected release, verifies the checksum and configures the installation-wide controller and agent integrations.

## Install


```bash
curl -sSf https://raw.githubusercontent.com/jmeiracorbal/mnemo/main/install.sh | bash
```


The unpinned installer selects the latest published stable release. To pin a version, set MNEMO_VERSION to an existing tag with release assets. Choose a tag on the [releases page](https://github.com/jmeiracorbal/mnemo/releases). A release is published only after all supported binary and checksum assets have been verified.


```bash
curl -sSf https://raw.githubusercontent.com/jmeiracorbal/mnemo/main/install.sh | bash -s -- --agent=codex
mnemo --version
```


By default the executable is installed under `~/.local/bin`; ensure this directory is on PATH. Set `MNEMO_INSTALL_DIR` before invoking the installer to select another executable directory. Agent selection accepts supported agent names or `all`.

## Activate and verify


```bash
mnemo init --agent=all
mnemo doctor --agent=all --path=.
mnemo controller status
```


Run init from the project directory. Global integrations are installed once; project activation is explicit. See [Project isolation](Project-Isolation).

## Update


```bash
mnemo update --check
mnemo update
```


Use `--prerelease` only when intentionally opting into prereleases. The updater checks durable transport integrity, coordinates the controller and SQLite recovery, and resumes retained deliveries after the release transaction. See [Recovery and lifecycle](Recovery-and-Lifecycle). A failed preflight is not a request to discard queued work.

## Build from source


```bash
git clone https://github.com/jmeiracorbal/mnemo.git
cd mnemo
go build -o ~/.local/bin/mnemo ./cmd/mnemo/
mnemo setup refresh --agent=all
```


Use the Go version declared in [go.mod](https://github.com/jmeiracorbal/mnemo/blob/main/go.mod).

## Remove integration

`mnemo setup uninstall --agent=all` removes managed global integration files and the local managed service. It is not a memory purge. Export or back up memory before removing the installation data directory. See [Storage and migrations](Storage-and-Migrations).
