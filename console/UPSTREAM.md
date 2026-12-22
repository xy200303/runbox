# Runbox console

Based on [satnaing/shadcn-admin 2.2.1](https://github.com/satnaing/shadcn-admin/tree/de00d9aecf83d50a2aba9770fdf25c4811b39281) under the [MIT license](public/SHADCN-ADMIN-LICENSE.txt).

The layout, header, main content, sidebar primitives, responsive navigation, theme, table, cards and related UI utilities come from this revision. Runbox supplies the navigation, session handling, permission checks, live data, configuration forms and Worker join flow. The product logo is from the Runbox website.

Build with npm ci and npm run build in this directory before compiling the Go server, or run make build at the repository root. The management listener serves the embedded assets at its root. Enable HTTPS and log in with a management token.
