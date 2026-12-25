---
icon: UserRound
title: Workspace identity
description: Select a persistent Linux workspace with identity and optional namespace. Understand token rotation, UID permissions and cleanup.
---

## Reopen a workspace

After authenticating the user, your backend sets a stable business ID. Two authorized tokens for the same namespace and identity on a deployment reach the same directory. Rotating credentials leaves files in place.

```http
Authorization: Bearer <token>
X-Runbox-Identity: alice
X-Runbox-Namespace: acme
```

Omit `X-Runbox-Namespace` for an unscoped identity. Unscoped Alice, Alice at Acme and Alice at Beta have three distinct directories. Include a project ID in the identity if a person needs separate projects.

The case-sensitive identity contains 1–256 visible ASCII characters excluding spaces. A namespace accepts 1–128 ASCII letters, digits, dots, underscores and hyphens except `.` and `..`. Empty values, duplicate headers and the old Principal header are rejected.

## Directory names

The directory name is a lowercase SHA-256 digest. The SDKs hash the exact identity bytes, adding the namespace and one zero byte only for scoped identities.

```python
from hashlib import sha256

def workspace_key(identity, namespace=None):
    data = identity if namespace is None else namespace + "\0" + identity
    return sha256(data.encode("utf-8")).hexdigest()
```

## Isolation boundary

Commands and bare-disk file operations run as the workspace UID/GID on Linux under `0711` `workspaces/` and `0700` per-identity roots. Back up the volume marker, UID registry and workspace together; cleanup skips active identities. Host container pools offer three tiers per policy or request: `shared` warm containers (UID + `0700` isolation), `dedicated` per-identity containers (idle reaping + Wake-on-Traffic), and one-shot `ephemeral` `--network=none` containers with optional gVisor (`runsc`) for untrusted code. See [deployment](/en/guide/deploy) and [operations](/en/guide/operations).
