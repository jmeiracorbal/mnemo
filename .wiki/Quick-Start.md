# Quick start

## 1. Install


```bash
curl -sSf https://raw.githubusercontent.com/jmeiracorbal/mnemo/main/install.sh | bash
```


## 2. Activate a project


```bash
cd your-project
mnemo init --agent=all
mnemo doctor --agent=all --path=.
```


Mnemo creates or reads the project's `.mnemo` marker. The marker is excluded from Git by default; do not generate a new identity simply because the project moves.

## 3. Use memory

In a supported agent, ask it to save a meaningful decision using `mem_save`. In another session, ask it to recall that decision using `mem_search` or `mem_context`. Pi exposes equivalent native tools.


```bash
mnemo search "SQLite" --project="$(mnemo json id < .mnemo)"
mnemo memories list --project "$(mnemo json id < .mnemo)"
```


A text search ranks matching memories; structured listing enumerates records with filters and pagination. See [CLI reference](CLI-Reference).

## 4. Diagnose


```bash
mnemo controller status
mnemo doctor --agent=all --path=.
```


The doctor reports setup and controller reachability. Repair a reported setup problem with `mnemo doctor --fix`; do not manually start a second controller.
