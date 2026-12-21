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
- Commands run with a minimal environment. Never pass the server's environment
  through: it contains the API key.
- Timeouts must actually terminate the command; deployments grant `CAP_KILL`.
- Do not add backward-compatibility shims. Break the contract cleanly, update
  the client and server together, and document breaking changes.

## Commit messages

Use Conventional Commits: `feat(scope):`, `fix(scope):`, `docs:`, `build:`,
`ci:`, `refactor:`, `test:` or `chore:`. Keep the subject imperative and add a
body explaining the why when the change is not obvious.

## Releases

1. Update `CHANGELOG.md`.
2. Tag the release (`vX.Y.Z`) and push the tag.
3. `docker.yml` publishes multi-arch images to Docker Hub, `release.yml`
   creates the GitHub release, and the Python/npm jobs publish when
   `PYPI_API_TOKEN` and `NPM_TOKEN` are configured. Docker Hub publishing needs
   `DOCKERHUB_USERNAME` and `DOCKERHUB_TOKEN` repository secrets; the token is a
   Docker Hub access token with read/write scope.
4. The website deploys from `main` through `pages.yml`.
5. To publish the Python/npm packages independently, add `PYPI_API_TOKEN` and
   `NPM_TOKEN` repository secrets and run the `sdk-publish` workflow.
