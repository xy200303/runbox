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
Keep each Chinese page and its English sibling (e.g. `guide/api.md` and
`guide/api.en.md`) under `website/src/content/docs/` in sync. The
[engineering references](docs/README.md) live in `docs/`.

## Before opening a pull request

```bash
make check
python -m pip install './sdk/python[mcp]'
npm --prefix sdk/node ci
make sdk-test
make website-build
docker build -f deploy/Dockerfile.minimal -t runbox:ci .
make test-integration
make test-sdk-integration
```

`make check` runs a gofmt check, `go vet ./...` and `go test -race ./...`.
`sdk-test` runs the Python and Node suites; `website-build` builds the site.

Security-sensitive paths have tests; please add one when you change:

- `sdk/go/paths.go` — path normalization and file-name sanitization;
- `internal/workspace/paths.go` — symlink and traversal handling;
- `internal/executor/` — process credentials, environment, output caps and timeouts;
- `internal/identity/` — allocation, persistence and recycling of UIDs;
- `internal/runner/` — cross-package lifecycle, locking and concurrency;
- `internal/server/` — authentication, identity and body limits.

## Design constraints

- The public SDK (`sdk/go/`) must not import `internal/`.
- Keep HTTP parsing in `internal/server`. The runner coordinates identity,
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

## Releases

1. Set the Go, Python, Node, console and website versions together. Add the version section to `CHANGELOG.md`. Run `python validation/verify_release.py --tag vX.Y.Z` with Python 3.11 or newer.
2. Push a verification branch first. Branch CI builds the three Linux images, checks each binary version and runs the matching inventory. The full image must compile a Chinese LaTeX document. Review the isolated kernel test and two-Worker checks as well.
3. Publish a `vX.Y.Z` tag only after approval. The tag workflow validates the version and runs CI on that commit. After CI passes it calls `docker.yml` for the three multi-architecture images, then `sdk-publish.yml` for Python and Node. The final GitHub Release includes the changelog, PDF and report sources. Go consumers use the repository tag directly.
4. Configure `DOCKERHUB_USERNAME`, `DOCKERHUB_TOKEN` and `PYPI_API_TOKEN` as repository secrets. Configure npm trusted publishing or `NPM_TOKEN`. If a registry needs approval or fails, check which artifacts already exist, approve pending packages where applicable and rerun failed jobs. Registries publish independently and cannot roll back together.
5. The website deploys from `main` through `pages.yml`. Coordinate the main branch update with the release. A verification branch does not deploy the site. Manual Docker and SDK workflows remain available for maintenance.
