# Contributing

Pick a small change you can verify locally. Start with the [source map](docs/architecture.md#source-map)
to find the package responsible for the behavior. For a first look at the user
experience, try the [workspace examples](examples/README.md).

## Development

Use Go 1.26, Python 3.11+, Node.js 24 with npm, Git and GNU Make. Make recipes
use a POSIX shell. Linux container checks also need Docker. Install only the
dependencies for the area you are touching.

```bash
make help
python -m pip install -r scripts/requirements-dev.txt
make check-project
make test
```

`make test` covers both Go modules. Running `go test ./...` from the root skips
the separate `sdk/go` module. The [Admin build guide](admin/README.md) explains
how changes to the embedded UI reach `runboxd`.

To start a local development server, run `make run`. It builds Admin and the
binaries, listens on `127.0.0.1:8099` with anonymous access and keeps data under
`.runbox/`. Keep this instance private and use only trusted inputs. `make clean`
removes generated builds and coverage files while preserving local workspaces.
Native Windows and macOS tests cannot verify Linux UID isolation.

For performance measurements and task verification, follow the
[Sandbox Bench and Harbor guide](evaluations/README.md). Keep these optional
runs separate from release checks and security regression tests.

## Before opening a pull request

Add a regression test for a bug fix. Include the commands you ran, their
results and any checks you skipped in your pull request. Workflows run on demand.

| Change | Local checks |
| --- | --- |
| Server, CLI or Go client | `make check` for formatting, project consistency, vet and race tests in both modules |
| Go package layout | `go test ./internal -run TestArchitectureBoundaries` |
| SDK or API | `make sdk-test` and `make test-sdk-integration` |
| Admin | [Unit, build and browser checks](admin/README.md) |
| Placement, routing or migration | `make test-cluster` with PostgreSQL and Redis images available locally |
| Storage or admission | `make test-storage` or `make test-policy` |
| Website | `make website-build` and the [bilingual site checklist](website/README.md) |
| Release metadata | `make check-project` and `python scripts/verify_release.py --tag vX.Y.Z` |

For SDK and Linux integration checks, run from the repository root.

```bash
python -m pip install './sdk/python[mcp]'
make sdk-test
docker build -f deploy/docker/Dockerfile.minimal -t runbox:ci .
make test-integration TEST_IMAGE=runbox:ci TEST_VARIANT=minimal
make test-sdk-integration TEST_IMAGE=runbox:ci
```

`make test-sdk-integration` also runs the workspace examples. On Windows, set
`RUNBOX_TEST_BASH` to Git Bash's `bash.exe` to include the curl example.
For cluster checks, pull `postgres:17-alpine` and `redis:7-alpine` first.
Pass the same `TEST_IMAGE` to each Docker target. For other image variants,
match `TEST_VARIANT` to the image so the inventory checks run.

On Windows, test changes to `deploy/install.ps1` with both PowerShell hosts.
The installer tests mock WSL lifecycle and logon registration. For a live test,
use a clean Windows account and the [WSL2 installation steps](docs/deployment.md#optional-windows-installation-in-wsl2).
Verify that a workspace file survives an installer rerun and a new login.

```powershell
powershell.exe -NoProfile -File tests/windows/install_wsl.ps1
pwsh.exe -NoProfile -File tests/windows/install_wsl.ps1
```

For isolation changes, exercise the affected paths on Linux. Cover denied
operations, path traversal, symlinks, process cancellation and workspace
ownership where applicable. See the [security model](docs/security.md) and
[private reporting instructions](SECURITY.md).

## Design constraints

- The public SDK (`sdk/go/`) must not import `internal/`.
- Keep HTTP parsing in `internal/daemon/module/*/controller`. Use a module's
  `contract` package for calls from other domains.
- Define execution settings in `config.Runner` and their defaults in
  `config.Defaults()`. Use the same configuration in production and tests.
- Never let a symlink escape the workspace when serving, archiving or
  collecting files.
- Commands run with a minimal environment. Keep tokens, database credentials and
  other service settings out of the command environment.
- Timeouts must actually terminate the command; deployments grant `CAP_KILL`.
- Do not add backward-compatibility shims. Break the contract cleanly, update
  the client and server together, and document breaking changes.

## Commit messages

Write commit messages in English using Conventional Commits, for example `feat(scope):`, `fix(scope):`, `docs:`, `build:`,
`ci:`, `refactor:`, `test:` or `chore:`. Keep the subject imperative and add a
body explaining the why when the change is not obvious.

## Running Actions on demand

Open [Actions](https://github.com/xy200303/runbox/actions), select a workflow, then choose **Run workflow** and the desired ref. Pushing commits or tags and opening or updating a PR do not start these workflows. Dependabot still checks for updates weekly.

| Workflow | What runs |
| --- | --- |
| [ci](.github/workflows/ci.yml) | Go, Python, Node and website checks. Select `full` to include artifact uploads, Linux kernel tests, all three images, the Admin UI and multi-node integration. |
| [security](.github/workflows/security.yml) | Dependency and image checks on demand. There is no scheduled scan. |
| [pages](.github/workflows/pages.yml) | Build and deploy the documentation from `main`. Run this separately when the site needs updating. |
| [docker](.github/workflows/docker.yml) | Publish the selected image or all three. Branches publish `edge` tags. Version tags also update the corresponding `latest` tags. |
| [sdk-publish](.github/workflows/sdk-publish.yml) | Publish to npm, PyPI or both for maintenance. |
| [release](.github/workflows/release.yml) | Verify an existing version tag, run full CI, publish all images and SDKs, then create the GitHub Release. |

For example, to run the default checks or request full verification on a branch, choose one of these commands.

```bash
gh workflow run ci.yml --ref main
gh workflow run ci.yml --ref my-branch -f full=true
```

## Releases

1. Update the Go module requirement, SDKs, Admin, website, installers and image tags in both READMEs together. Add the version section to `CHANGELOG.md`. Run `python scripts/verify_release.py --tag vX.Y.Z` with Python 3.11 or newer.
2. Configure `DOCKERHUB_USERNAME`, `DOCKERHUB_TOKEN` and `PYPI_API_TOKEN` as repository secrets. Configure npm trusted publishing or `NPM_TOKEN`.
3. After approval, push the `vX.Y.Z` tag. Go consumers use the separate module tag `sdk/go/vX.Y.Z` at the same commit. Start the release with `gh workflow run release.yml --ref vX.Y.Z`. From the web UI, select the branch pointing at the tagged commit and enter `vX.Y.Z` in the `tag` field. The workflow checks the version and commit before starting the full test suite.
4. Review the results, including Chinese LaTeX compilation in the full image. The GitHub Release includes the changelog, PDF and report sources. If a registry needs approval or fails, check which artifacts already exist, approve pending packages where applicable and rerun the failed jobs.
5. With `GITEE_TOKEN` configured, the separate `gitee` job mirrors the Runbox version tag and updates `main` for the installer URLs. Its release attachments are limited to the eight host packages, both installers and `SHA256SUMS`. Reports stay on GitHub, images on Docker Hub, and the Go SDK tag on GitHub. If the mirror fails, resolve the reported error and rerun only that job. It skips existing files of the expected size and never removes older attachments.
   If you plan to sync from a local machine, dispatch the release with `-f sync_gitee=false`. After publication, push the matching main commit and version tag to Gitee, download the installation files from GitHub Release, and run `python scripts/sync_gitee.py vX.Y.Z dist/packages` with `GITEE_TOKEN`, `GITEE_REPO`, `GITHUB_REPOSITORY` and `GITHUB_SHA` set.
6. When the documentation is ready, run `gh workflow run pages.yml --ref main`.

## Shared checks

Edit shared image stages in `deploy/docker/Dockerfile.full`. Run
`python scripts/check_project.py --write-dockerfiles` to regenerate the
minimal and toolbox entry points. Commit the resulting Dockerfiles together.
The default check also validates relative links in Markdown and MDX.

Run `make check` with Go, Python 3.11+ and Ruff installed. It checks both Go
modules, image stages, documentation links, Python lint and release versions.
The three SDK suites read `sdk/testdata/routes.json` directly from the checkout.
Use `make sdk-test` after installing the Python and Node SDK dependencies.
Run `make coverage` for a fresh cross-package report. It writes two profiles
to `output/` and counts each source block once, even if several packages
exercise the same function. Do not combine cached profiles across revisions.
The CI workflow is started manually.
