# Releases and version metadata

Read this guide before changing version references, installer/update behavior,
or preparing a release.

## Version boundary

The binary version is injected with build flags. The MCP server must advertise
that same binary version and must not use an independent constant.

README installation commands follow the latest published stable release.
Detailed guidance belongs in .wiki/Installation.md. To pin an installation,
select an existing tag from the releases page with MNEMO_VERSION. Do not
hard-code a concrete installation tag in current documentation or the
installer comment. CI enforces this rule; historical release notes remain
unchanged.

## Publication contract

The release workflow verifies the tagged candidate with reusable CI and
builds the four supported binaries and the scripts archive. Each payload has
one SHA-256 sidecar. Build jobs upload only workflow artifacts, not public
release assets. The validation job requires exactly the ten expected files,
checks their content hashes and verifies the archive format. Pull requests
that change release automation rehearse the same package assembly without
release write permissions.

The maintainer publishes the GitHub release and its tag manually. The Release
workflow reacts to the published release, verifies the exact tagged commit
belongs to main and attaches the complete validated package to the existing
release ID. It never creates or publishes a release or tag, changes release
metadata, or overwrites assets. It verifies remote names, sizes, uploaded
state and SHA-256 digests. A manual run on main with an existing published
tag uses the same verified attachment path; it can complete a partial
package only if every existing asset already matches. A release is visible
as soon as the maintainer publishes it; the package is complete only after
the workflow succeeds.

## Post-merge release workflow

Only after an approved PR is merged into main:

1. Check out current main and fast-forward it with tags.
2. Run verification and merge release-ready changes into main.
3. Manually publish the GitHub release with a tag for the exact verified
   main commit. The release workflow attaches the complete package only
   after all checks pass.
4. Confirm the published tag and all ten assets. No post-release update to a
   pinned installation example is needed.
5. Run the remote installer in an isolated HOME and MNEMO_INSTALL_DIR.
   Verify the downloaded binary version, warning-free global setup, fresh
   project init/doctor and one affected command end to end.

Never tag from a feature branch or stale main. A local checkout build is not
a substitute for isolated remote-install verification.
