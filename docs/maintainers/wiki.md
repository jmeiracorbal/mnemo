# Wiki maintenance

The source of the public GitHub wiki is the normal `.wiki/` directory, not a submodule. Keep English user guides, examples, navigation and Mermaid diagrams there. Retain maintainer procedures in `docs/maintainers/` and link to them instead of copying them.

## Edit and review

- Update pages in the same pull request as the behavior they describe.
- Use Markdown filenames matching the wiki page slug (for example `Public-Protocol.md`) and links such as `[Public protocol](Public-Protocol)`.
- Index every user page in `_Sidebar.md`; keep `Home.md` and `_Footer.md`.
- Run `python3 .github/workflows/wiki/scripts/validate.py .wiki` locally. It checks page references, the index and fenced code blocks; it does not render diagrams.
- Keep the three README versions concise and free of duplicated user guides.

## Publication

Wiki-only changes (including its workflow and auxiliary scripts) do not trigger the general CI. Changes to application code or the general CI configuration still trigger it. Release verification through `workflow_call` is unchanged.

Workflow-specific scripts live in `.github/workflows/wiki/scripts/`. The YAML entry point remains directly in `.github/workflows/` as required by GitHub Actions. The validator accepts a wiki source directory and can be invoked from other workflows without duplicating it.

The Wiki workflow validates pull requests without write credentials. After a push to main affecting the wiki source or publication tooling, it checks out main, clones the wiki with the repository's built-in token and publishes only a changed tree. It can also be run manually from main. It never force-pushes or writes on a pull request.

The wiki must already exist and the workflow must be allowed to write with `contents: write`. Any remote file absent from `.wiki/` blocks publication. Import that page or asset into the reviewed source, or explicitly reconcile its retirement in the existing wiki before retrying. This prevents a migration from silently dropping an old page. Git history preserves the prior published revision.

Publication is one-way; the wiki is not a second editing surface. Do not store private decision records, local configuration or credentials in `.wiki/`. A failed publish must be investigated, not worked around with a second synchronizer or a force push.
