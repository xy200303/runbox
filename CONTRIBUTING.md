# Contributing

The HTTP server uses Gin. The Go SDK shares the official MCP SDK and
coder/websocket with the server. Keep the public SDK independent of
`internal/` and use the same wire types on both sides.

## Development

```bash
go run ./cmd/runboxd          # anonymous mode is off by default
RUNBOX_ALLOW_ANONYMOUS=1 RUNBOX_ROOT=./.runbox go run ./cmd/runboxd
```

On Windows and macOS the runner cannot switch UIDs. It still runs commands as
the current user for development and tests; use the Docker image for any
security-relevant check.

The [website](website/README.md) uses Fumapress with Waku and Node.js 24 in CI.
Keep each Chinese page and its English sibling (e.g. `architecture.mdx` and
`architecture.en.mdx`) under `website/src/content/docs/` in sync. The
[engineering references](docs/README.md) live in `docs/`.

## Before opening a pull request

```bash
python -m pip install -r scripts/requirements-dev.txt
make check
python -m pip install './sdk/python[mcp]'
npm --prefix sdk/node ci
make sdk-test
make website-build
docker build -f deploy/docker/Dockerfile.minimal -t runbox:ci .
make test-integration
make test-sdk-integration
```

`make check` runs a gofmt check, `go vet ./...` and `go test -race ./...`.
`sdk-test` runs the Python and Node suites; `website-build` builds the site.

On Windows, test changes to `deploy/install.ps1` with both PowerShell hosts.
The installer tests mock WSL lifecycle and logon registration. For a live test,
use a clean Windows account and the [WSL2 installation steps](docs/deployment.md#optional-windows-installation-in-wsl2).
Verify that a workspace file survives an installer rerun and a new login.

```powershell
powershell.exe -NoProfile -File tests/windows/install_wsl.ps1
pwsh.exe -NoProfile -File tests/windows/install_wsl.ps1
```

Security-sensitive paths have tests; please add one when you change:

- `sdk/go/runbox/types.go` — path normalization and file-name sanitization;
- `internal/shared/workspace/` — symlink and traversal handling;
- `internal/executor/` — process credentials, environment, output caps and timeouts;
- `internal/daemon/module/auth/service/identity.go` — allocation, persistence and recycling of UIDs;
- `internal/executor/service/` — cross-package lifecycle, locking and concurrency;
- `internal/daemon/router/` — authentication, identity and body limits.

## Design constraints

- The public SDK (`sdk/go/`) must not import `internal/`.
- Keep HTTP parsing in `internal/daemon/module/*/controller`. The runner coordinates identity,
  workspace and executor operations. These three packages should remain
  independent of each other.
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

Use Conventional Commits: `feat(scope):`, `fix(scope):`, `docs:`, `build:`,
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

1. Set the Go, Python, Node, Admin and website versions together. Add the version section to `CHANGELOG.md`. Run `python scripts/verify_release.py --tag vX.Y.Z` with Python 3.11 or newer.
2. Configure `DOCKERHUB_USERNAME`, `DOCKERHUB_TOKEN` and `PYPI_API_TOKEN` as repository secrets. Configure npm trusted publishing or `NPM_TOKEN`.
3. After approval, push the `vX.Y.Z` tag. Go consumers use this repository tag directly. Start the release with `gh workflow run release.yml --ref vX.Y.Z`. From the web UI, select the branch pointing at the tagged commit and enter `vX.Y.Z` in the `tag` field. The workflow checks the version and commit before starting the full test suite.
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
