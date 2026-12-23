# Contributing to Kapple Music

Thanks for helping improve Kapple Music. Keep changes small, focused, and easy to review.

## Branch Rule (Read First)

- **Never push directly to `main`.** Direct pushes or commits targeting `main` bypass review and CI, and **will be closed/reverted**.
- Always work on a dedicated branch created from the latest `main` (for example `feat/short-name`, `fix/short-name`, or `docs/short-name`).
- **Do not open pull requests from your fork's `main` branch.** Open the PR from your feature/fix branch instead — PRs opened directly from `main` will be closed.

## Contribution Steps

1. **Fork and clone** the repository:
   ```sh
   git clone https://github.com/<your-username>/Kapple_Music.git
   cd Kapple_Music
   git remote add upstream https://github.com/Kapy2003/Kapple_Music.git
   ```
   Run `git lfs pull` if your change touches `drm/`, `third_party/ffmpeg*`, or installer/packaging builds.

2. **Create a branch** from `upstream/main`:
   ```sh
   git fetch upstream
   git checkout -b feat/short-description upstream/main
   ```

3. **Keep each PR focused on one change.**
   - Split unrelated work (for example packaging vs. playback/buffering changes) into separate PRs.
   - Avoid changing generated files, dependencies, or lockfiles unless your task requires it.

4. **Update `CHANGELOG.md` under `## [Unreleased]`.**
   - Follow Keep a Changelog sections (`Added`, `Changed`, `Fixed`, `Security`).
   - Do **not** add version numbers (such as `## [1.3.2]`) — maintainers cut version headings during releases, and the release workflow reads notes directly from `CHANGELOG.md`.

5. **Keep renderer bundles in sync** (if you changed `electron/src/*`):
   ```sh
   npm --prefix electron run build:engine
   ```
   Commit the regenerated bundle files alongside your source changes.

6. **Run the checks** matching [`.github/workflows/ci.yml`](.github/workflows/ci.yml):
   - **Go engine** (from `engine/`):
     ```sh
     test -z "$(gofmt -s -l $(git ls-files '*.go' | xargs grep -L '^// Code generated .* DO NOT EDIT\.$') | tee /dev/stderr)"
     go vet ./...
     go run honnef.co/go/tools/cmd/staticcheck@latest ./...
     go test ./...
     ```
   - **Electron app** (from `electron/`):
     ```sh
     npm ci --ignore-scripts
     npm run lint
     npm run build:engine && git diff --exit-code -- . ':!dist'
     node --test test/*.test.mjs test/engine/*.test.mjs
     ```
   - **C formatting and shell syntax** (from repo root):
     ```sh
     make -C drm format-check
     for f in scripts/*.sh electron/build.sh; do
       case "$(head -1 "$f")" in *bash*) bash -n "$f" ;; *) sh -n "$f" ;; esac
     done
     ```
   Add a minimal test for non-trivial logic, and only report checks you actually ran.

7. **Prebuilt binaries and third-party sources.**
   - For any added or updated binary (for example `.so` libraries or FFmpeg builds), document the exact upstream source, pinned commit/tag, build flags/environment, and SHA-256 checksums.
   - Do not commit unverified opaque binaries without provenance.

8. **Open a pull request** from your feature branch:
   - Summarize the **problem**, the **fix**, and the **exact testing** performed.
   - Use a draft PR or prefix the title with `[WIP]` while work is still in progress (CI skips drafts/`[WIP]`).
   - For first-time contributors, CI waits for a maintainer to click **Approve workflows to run**.

## Pull Requests That Will Be Closed

- Direct pushes to `main`, or PRs opened from a fork's `main` branch.
- Large PRs mixing unrelated features/fixes after being asked to split them.
- Unexplained prebuilt binaries or unpinned third-party downloads.
- Stale renderer bundles or failing CI checks with no follow-up.
- Custom release/version headings added to `CHANGELOG.md` (use `## [Unreleased]` only).
