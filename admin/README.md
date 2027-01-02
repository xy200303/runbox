# Runbox Admin

Admin is a React and TypeScript app built by Vite. The daemon embeds the build from
`assets/dist` via [embed.go](embed.go) and serves it under `/admin/`. Rebuild Admin before compiling
`runboxd` after a UI change. From the repository root, `make build` does both.

| Start here | Responsibility |
| --- | --- |
| [main.tsx](src/main.tsx) and [app/](src/app/) | React bootstrap, session, login, navigation and page selection |
| [features/access](src/features/access/) | Groups, token grants, rotation and audit |
| [features/files](src/features/files/) | Directory navigation, batch actions, read-only mounts and the editor |
| [features/cluster](src/features/cluster/) | Worker lifecycle and join commands |
| [features/monitoring](src/features/monitoring/) | Overview, insights, workloads, sandboxes and tasks |
| [features/settings](src/features/settings/) | Settings and resource policies |
| [api.ts](src/api.ts), [types.ts](src/types.ts), [ui.tsx](src/ui.tsx) | Shared requests, wire types, session context and UI helpers |
| [theme/](src/theme/) | Shise OKLCH palette presets, CSS token generation and chart colors |
| [components/](src/components/) | Reusable layout and UI components |

Keep code used by one feature next to its page. Use relative imports within a
feature and `@/` for shared modules. Keep the dashboard and Monaco editor lazy-loaded.

## Check a UI change

Run from the repository root with Node.js 24 and npm.

```sh
npm --prefix admin ci
npm --prefix admin run format:check
npm --prefix admin test
npm --prefix admin run build
```

For the [browser tests](../tests/integration/test_admin.py), install Chrome or
set `RUNBOX_CHROME` to a Chromium executable. Docker needs the matching Runbox
image and both database images locally. The tests create temporary services.

```sh
docker pull postgres:17-alpine
docker pull redis:7-alpine
docker build -f deploy/docker/Dockerfile.minimal -t runbox:ci-minimal .
make test-admin TEST_IMAGE=runbox:ci-minimal
```
