# Runbox Engineering Guidelines

These instructions apply throughout the repository. Start with the sections
relevant to the change. See [CONTRIBUTING.md](CONTRIBUTING.md) for setup and
[docs/README.md](docs/README.md) for detailed engineering references.

## 1. Product Philosophy

- Design for agents running real development tasks. Preserve upstream command
  names, flags, exit codes and output so existing scripts work unchanged.
- Use standard tools such as `rg`, `grep`, `diff` and `patch` through command
  execution. Avoid adding a separate API or custom CLI for file search.
- Keep single-host deployment simple. An embedded database and local state
  should suffice for a basic installation. Keep cluster dependencies optional.
- Separate control and data traffic. The server resolves placement. The SDK
  sends commands and file streams directly to the assigned Worker by default.

## 2. Architecture and Domain Boundaries

- Keep entrypoints in `cmd/` thin. Host operations belong in `internal/cli`,
  orchestration in `internal/daemon` and sandbox execution in `internal/executor`.
  Keep Docker management, database drivers and the Admin UI out of the executor.
- Follow the existing domain boundaries in [daemon modules](internal/daemon/module/).
  Within each domain, controllers parse requests, services implement business
  rules, models own persistence and DTOs define transport data. Add only the
  layers the domain needs.
- Cross domain boundaries through the owning module's `contract` package.
  Never query another domain's tables directly. Keep shared packages independent
  of domain implementations and the public Go SDK independent of `internal/`.
- Check changes to imports or package layout against
  [the architecture tests](internal/arch_test.go) with
  `go test ./internal -run TestArchitectureBoundaries`.

## 3. Code Quality and Simplicity

- Trace the existing request path before adding abstractions. Reuse established
  configuration, validation, authorization and error handling patterns.
- Keep one source of truth for defaults. Use the same configuration constructors
  in production and tests. Document externally visible changes to defaults.
- Fix the cause of a defect and remove obsolete branches, stale comments and
  redundant helpers in the affected code. Keep unrelated refactors separate.
- Prefer explicit ownership and small interfaces. Introduce an abstraction
  when it removes real duplication or isolates a dependency.

## 4. Dependency Management

- Check the standard library and existing dependencies first. Prefer maintained
  libraries for complex formats and protocols. Review licensing, maintenance,
  security history, transitive dependencies and runtime cost before adoption.
- Preserve pure-Go builds for the three binaries. Check cross-platform support
  before introducing native dependencies or architecture-specific packages.
- Update manifests and lockfiles together. Keep dependency churn scoped to the
  task. Use `npm ci` for reproducible installs and install the pinned Python
  checks from [scripts/requirements-dev.txt](scripts/requirements-dev.txt).

## 5. Security and Isolation

- Resolve workspaces by Group, Namespace and Identity. Tokens authorize access.
  Rotation must preserve the workspace. Apply both Group and Namespace filters
  before aggregating or paginating cluster results.
- Validate relative paths at the filesystem boundary and operate with the
  workspace user's permissions. Cover uploads, downloads, archive extraction,
  edits and output collection. Test traversal and symlink escapes.
- Keep service credentials out of command environments, logs and URLs in
  diagnostics. Give browsers a single-use signed URL scoped to one operation
  and path. Keep service tokens and Worker JWTs on the backend.
- Enforce timeouts by terminating the running command and cleaning up its
  children. Test cancellation and denied operations under Linux isolation.
  See the [security model](docs/security.md).

## 6. Performance and Concurrency

- Centralize resource limits in the [admission layer](internal/shared/admission/).
  Account for memory, CPU, processes and network policy. Avoid full workspace
  scans on routine requests and file-count limits as a proxy for resource use.
- Allow independent commands and transfers to overlap. Callers coordinate
  conflicting writes. Avoid mandatory file versions and per-identity locks
  around ordinary I/O. Protect lifecycle transitions with narrow critical sections.
- Stream uploads and downloads with bounded buffers. Propagate cancellation,
  close streams and avoid unnecessary temporary files or repeated serialization.
- During relocation, verify the staged copy, commit ownership and audit changes
  atomically, then activate the target before deleting the source. Test retries
  after interruption. Defer eviction when activity is unknown and recheck it
  immediately before removal.
- Support performance claims with comparable measurements. Record the workload,
  platform, image, concurrency and cache state. Distinguish cold and warm runs.
  Use the [Sandbox Bench and Harbor adapters](evaluations/README.md) for new
  measurements. Keep [historical reports](docs/benchmarks/README.md) versioned.

## 7. API and SDK Design

- Use `Client` for sandbox operations and `AdminClient` for management. Use
  **Admin** consistently in new interfaces, documentation and UI text.
- Keep Go, Python and Node.js behavior aligned across HTTP, WebSocket and MCP
  where supported. Preserve automatic cluster discovery and explicit proxy mode.
- Reuse only routes that are safe to share. Avoid replaying a command or
  consumed upload stream after an ambiguous network failure.
- Change the server, SDKs, [routing fixtures](sdk/testdata/routes.json), tests
  and examples together when contracts change. Document breaking changes and
  migration steps. Avoid maintaining parallel legacy interfaces.

## 8. Error Handling and Observability

- Preserve the underlying cause when wrapping errors. Map failures to stable
  public error codes and status codes at the boundary. Use the existing
  [HTTP helpers](internal/shared/httpx/) for consistent responses.
- Propagate failures from writes, flushes, subprocesses and service restarts.
  Define who releases resources on success, cancellation and partial failure.
- Use structured logs with request IDs, route templates, status, bytes and
  duration where relevant. Redact credentials, signed query strings and
  sensitive command or file contents. Keep metric labels bounded.

## 9. Cross-Platform Compatibility

- Test Linux UID isolation in a Linux container. Native Windows and macOS
  development runs cannot verify it. Cross-compilation checks buildability.
  Exercise platform-specific behavior on the target OS when possible.
- Keep platform-specific process, socket, permission and service handling in
  platform adapters. Test paths with spaces and non-ASCII characters.

### Windows installation and upgrades

- Preserve the ASCII source and Unicode message table in
  [install.ps1](deploy/install.ps1). Windows PowerShell 5.1 can misread
  BOM-less UTF-8 on localized systems. Test both a downloaded script and the
  inline installer. Handle missing values before calling methods on them.
- Check for updates before requesting elevation. Keep per-user installs
  unelevated. Preserve system configuration ACLs and pass tokens through the
  restricted pipe. Verify package checksums and propagate write or restart
  failures. A failed service start must not launch a second daemon.

## 10. Testing and Verification

Add a regression test for the failure you fixed. Start with focused tests,
then use the relevant [Makefile](Makefile) targets. Install the prerequisites
listed in [CONTRIBUTING.md](CONTRIBUTING.md) and build the required test image.

| Change | Checks |
| --- | --- |
| Go service or SDK | `make check` covers both Go modules. Root-level `go test ./...` skips `sdk/go`. |
| SDK or wire contract | `make sdk-test` and `make test-sdk-integration` |
| Routing and relocation | `make test-cluster` with multiple Workers |
| Storage or resource policy | `make test-storage` or `make test-policy` |
| Windows CLI or installer | `go test ./internal/cli/...` on Windows, PowerShell 5.1 and PowerShell 7 |
| Admin UI | `make test-admin` with a matching image and installed Admin dependencies |
| Website | `make website-build` |
| Release scripts | `make check-project` |

- Check failure paths such as denied access, interrupted transfers, stale routes
  and partial writes. Never weaken assertions to make a failing test pass.
- Report what ran, what failed and what remains unverified. Distinguish mocked
  elevation tests from a real UAC prompt and skipped tests from passed tests.

## 11. Docker and Runtime Images

- Edit [Dockerfile.full](deploy/docker/Dockerfile.full) first. After changing
  shared stages or the footer, run `python scripts/check_project.py --write-dockerfiles`
  and review the generated variants. Keep TeX, office tools and publication
  fonts in the full stage. Run `python scripts/check_project.py` to check drift.
- Use upstream CLI names and flags. Report installed tools through
  `GET /v1/capabilities`. Test them through the sandbox as a workspace user.
- Pass the matching `TEST_VARIANT`. Omitting it skips inventory checks and the
  full image's [LaTeX regression test](tests/integration/test_runbox.py).

```sh
docker build -f deploy/docker/Dockerfile.full -t runbox:ci-full .
make test-integration TEST_IMAGE=runbox:ci-full TEST_VARIANT=full
```

For font changes, compile real documents with XeLaTeX, LuaLaTeX and pdfLaTeX.
Keep conflicting pseudocode packages in separate samples. Check package paths
with `kpsewhich`, actual family and weight with `fc-match`, embedding with
`pdffonts` and extracted text with `pdftotext`. A CJK collection can report the
first face's PostScript name even when the correct regional glyphs render.
Compare rendered glyphs if the name is ambiguous. Warm shared LuaTeX caches
at image build time and verify a fresh workspace can use them.

## 12. Documentation Standards

- Keep [README.md](README.md) and [README.zh-CN.md](README.zh-CN.md) aligned.
  Use runnable examples with placeholders for credentials. Explain the expected
  result and identify commands that run on the host or inside the sandbox.
- Follow the [website guide](website/README.md). Keep Chinese and English pages,
  navigation files, architecture diagrams and Markdown exports in sync. Update
  source files and regenerate the static site. Check search and metadata.
- Preserve the table of contents, figures, data tables and reproduction steps
  in benchmark reports. Label historical measurements with the tested version.
  Never present an older report as evidence for a newer build.

## 13. Git and Commit Conventions

- Write every new commit message in clear, idiomatic English. This includes
  subjects, bodies, explanatory footers, release commits and squash commits.
  Apply this rule regardless of the conversation language or earlier commits.
- Follow [Conventional Commits](CONTRIBUTING.md#commit-messages). Use
  `<type>(<scope>): <summary>` or `<type>: <summary>` when the scope is unnecessary.
  Start the summary with an imperative verb and omit the trailing period.
  Explain the reason in the body when the change is not obvious.
- Review `git status --short` before staging. Stage only the intended paths and
  inspect `git diff --cached` and `git diff --cached --check` before committing.
  Keep local credentials, environment files such as `tmp.env`, and backups out of Git.

### Examples

- `feat(image): add Chinese LuaLaTeX support and professional fonts`
- `fix(cli): request elevation for Windows system upgrades`
- `chore(release): release Runbox v0.6.8`

## 14. Release and Distribution

1. Run workflows on demand. Check for an existing run before dispatching
   another. For a full-image preview, run [docker.yml](.github/workflows/docker.yml)
   from `main` with `variant=full`. A branch build embeds the branch name in the
   binary, so a stable release needs a versioned build.
2. For a formal release, update the versions checked by
   [verify_release.py](scripts/verify_release.py), the changelog, image references
   and bilingual docs. Remove obsolete preview-only claims. Run
   `python scripts/verify_release.py --tag vX.Y.Z` with the intended tag.
3. Confirm the remote tag resolves to the intended commit. Dispatch
   [release.yml](.github/workflows/release.yml) on that tag once. It runs full CI,
   builds images and publishes SDKs and host packages. Deploy the website
   separately with [pages.yml](.github/workflows/pages.yml) from `main`.
4. Verify the public downloads. For each image variant check Linux amd64 and
   arm64 and compare the versioned and rolling tag digests. Check the Go SDK
   tag, npm tarball, PyPI distributions and GitHub assets. Registry visibility
   can lag a successful job. Retry reads before attempting another publish.
5. Mirror only host packages, installers and checksums to Gitee. Check quota
   first. Before deleting old attachments, obtain approval for the exact
   versions and verify backups by checksum. Same-named GitHub and Gitee files
   can differ. Preserve the originals when they do, plus the tags and release
   records. If mirroring locally, set `sync_gitee=false` on the release run
   to avoid duplicate uploads. After upload, download the files and compare
   SHA-256 digests.

The [Gitee mirror](scripts/sync_gitee.py) handles both HTTP 404 and a successful
JSON `null` response for a missing release. Preserve this distinction from
authentication and server errors. Test retries with
`python -m unittest scripts.test_sync_gitee` so a partial upload can resume.

## 15. AI Agent Working Rules

- Inspect the current branch, working tree and relevant tests before editing.
  Preserve user changes and follow the closest applicable repository guidance.
- Keep work scoped to the request. Resolve temporary workarounds before
  delivery and remove only the temporary files and containers you created.
- For a commit, push, release or deployment, follow the user's authorization
  and requested scope. A documentation edit alone does not authorize a release.
  Never rewrite published history or delete user data without explicit approval.
- Summarize the outcome, verification and remaining risks. Include the commit
  hash when committed and links to published artifacts when released.
