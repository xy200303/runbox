# Group shared directories

## Keep built-in and personal skills in the same folder

This feature requires a server, Workers, runtime image and SDK built with these changes. The published v0.6.10 packages predate this feature.

Suppose your platform maintains `builtin/report/SKILL.md`. Every user should see `skills/report/SKILL.md` and still be able to install a personal skill at `skills/notes`.

1. Open **Admin → Groups & Tokens → Groups → Shared files**. Create `builtin/report`, open it and upload `SKILL.md`. You can also upload a ZIP, select it and extract it into a new folder.
2. Choose **Add mount**, enter `builtin` as the shared folder and `skills` as the workspace path. Choose **Immediate subfolders only** and save. Both paths are relative to their respective roots.
3. Read `skills/report/SKILL.md` with the regular workspace `Client` or run `cat skills/report/SKILL.md`. Run scripts with commands such as `python3 skills/report/scripts/main.py`. Write results to a private location.
4. Edit the shared original to update the skill. Disabling or removing a rule preserves its source. Newly mounted names appear in the shell at the next command launch. Existing processes or open handles can retain earlier content.

| Mode | Visible content | Writable locations |
| --- | --- | --- |
| `directory` | The whole source, including top-level files | Outside the target |
| `children` | Immediate subdirectories and their contents, excluding top-level files | Unmounted siblings |

**Access**. Only a superadmin or a `group_admin` with access to the whole group can publish. Namespace-restricted tokens, viewers and business tokens cannot manage the library. Every namespace in the group sees published content. Keep secrets and personal data out of it. Paths must be relative to Runbox-managed storage. An existing private path causes `409 mount_conflict` and is preserved. Disable the rule before moving the private entry or choosing another target.

**Storage and sync**. The controller keeps the originals. Each node shares a read-only publication per group across its workspaces. Workers receive revision digests on heartbeats and verify changed files before switching. A pending sync can return `503 shared_sync_pending`. Retry after the next heartbeat. Only publication traffic goes through the controller. Normal workspace operations still use the assigned Worker. Linux containers bind the publication at `/runbox/shared` read-only and expose it through protected workspace links. Native execution requires Linux UID isolation. Use Linux containers with Docker Desktop on Windows.

The examples use a backend management token. Connect `AdminClient` to the Admin endpoint and `Client` to the business endpoint.

```python
from runbox import AdminClient
import os

with AdminClient(os.environ["RUNBOX_ADMIN_URL"], os.environ["RUNBOX_ADMIN_TOKEN"]) as admin:
    group = admin.group("uni-agent")
    group.shared.ensure_dir("builtin/report")
    group.shared.write_text("builtin/report/SKILL.md", "# Report")
    group.ensure_mount("builtin", "skills", "children")
    print(group.list_mounts())
```

```go
func publish(ctx context.Context, admin *runbox.AdminClient) error {
    group := admin.Group("uni-agent")
    shared := group.Shared()
    if err := shared.EnsureDir(ctx, "builtin/report"); err != nil {
        return err
    }
    if err := shared.WriteText(ctx, "builtin/report/SKILL.md", "# Report"); err != nil {
        return err
    }
    return group.EnsureMount(ctx, runbox.Mount{
        Source: "builtin", Target: "skills", Mode: runbox.MountChildren,
    })
}
```

```ts
import { AdminClient } from 'runbox-sdk'

const admin = new AdminClient({
  baseUrl: process.env.RUNBOX_ADMIN_URL!,
  token: process.env.RUNBOX_ADMIN_TOKEN!,
})
const group = admin.group('uni-agent')
await group.shared.ensureDir('builtin/report')
await group.shared.writeText('builtin/report/SKILL.md', '# Report')
await group.ensureMount({ source: 'builtin', target: 'skills', mode: 'children' })
```

Append these paths to `/admin/v1/groups/{name}` and send `Authorization: Bearer <admin-token>`.

| Method | Path | Purpose |
| --- | --- | --- |
| GET | `/shared?path=builtin&offset=0` | List a page. Use the returned `next` as the next offset |
| POST | `/shared` | Set `action` to `ensure_dir`, `mkdir`, `create`, `rename`, `move`, `copy`, `delete` or `extract`. Check each `error` in `results` |
| PUT / GET | `/shared/file?path=pack.zip` | Stream bytes. Use `create_only=true` to reject overwrites |
| GET / PUT | `/shared/text?path=readme.md` | View or save existing UTF-8 text up to 1 MiB |
| GET / PUT | `/mounts` | List rules or upsert by target. Only `readonly=true` is supported. Use `disabled` to pause |
| DELETE | `/mounts?target=skills` | Remove the rule and keep the source |

To extract a ZIP, send `{"action":"extract","paths":["pack.zip"],"destination":"builtin/report"}`. The destination must be new. Links, special files and unsafe paths are rejected. Upload and extraction budgets come from the resource gateway. In workspace listings, `readonly` marks read-only content and `mounted` also marks parent folders containing mounts.
