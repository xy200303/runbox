"""Management API client. It never attaches a workspace identity."""

from __future__ import annotations

import re
import urllib.parse
from typing import Any, BinaryIO, Dict, Iterable, Iterator, List, Optional, Sequence, Union

import urllib3

from .client import Client, _error
from .errors import RunboxError


def _complete(result: Dict[str, Any], name: str) -> List[Dict[str, Any]]:
    if result.get("partial"):
        raise RunboxError(503, "partial_result", "one or more workers did not report")
    return result[name]


def _node_path(node_id: str) -> str:
    if not re.fullmatch(r"node_[a-zA-Z0-9_.-]{1,123}", node_id):
        raise ValueError("invalid node id")
    return "/admin/v1/nodes/" + node_id


def _group_path(name: str) -> str:
    if name in (".", "..") or not re.fullmatch(r"[a-zA-Z0-9_.-]{1,128}", name):
        raise ValueError("invalid group name")
    return "/admin/v1/groups/" + urllib.parse.quote(name, safe="")


def _token_path(token_or_space: str) -> str:
    if (
        token_or_space in (".", "..")
        or not re.fullmatch(r"[a-zA-Z0-9_.-]{1,128}", token_or_space)
    ):
        raise ValueError("invalid token id or space name")
    return "/admin/v1/tokens/" + urllib.parse.quote(token_or_space, safe="")


def _policy_path(namespace: Optional[str], identity_hash: Optional[str]) -> str:
    if namespace is None and identity_hash is None:
        return "/admin/v1/policies/default"
    if namespace is None and identity_hash is not None and re.fullmatch(r"[0-9a-f]{64}", identity_hash):
        return "/admin/v1/identities/" + identity_hash + "/policy"
    if (
        identity_hash is None
        and namespace is not None
        and namespace not in (".", "..")
        and re.fullmatch(r"[a-zA-Z0-9_.-]{1,128}", namespace)
    ):
        return "/admin/v1/namespaces/" + namespace + "/policy"
    raise ValueError("expected a valid resource policy target")


def _monitor_path(
    name: str,
    namespace: Optional[str] = None,
    *,
    group: Optional[str] = None,
    **filters: Any,
) -> str:
    if group is not None:
        filters["group"] = group
    if namespace is not None:
        filters["namespace"] = namespace
    query = urllib.parse.urlencode({k: v for k, v in filters.items() if v is not None})
    return "/admin/v1/" + name + ("?" + query if query else "")


def _workspace_text_url(key: str, path: str, group: Optional[str], namespace: Optional[str]) -> str:
    if not re.fullmatch(r"[0-9a-f]{64}", key) or not path:
        raise ValueError("invalid workspace key or file path")
    return _monitor_path("identities/" + key + "/text", namespace, group=group, path=path)


class NetworkMode:
    OPEN = 0
    DENY = 1
    ALLOWLIST = 2
    PUBLIC = 3


class GroupNetworkMode:
    PUBLIC_ONLY = "public_only"
    NONE = "none"
    FULL = "full"


class TokenRole:
    SUPERADMIN = "superadmin"
    GROUP_ADMIN = "group_admin"
    GROUP_RUNNER = "group_runner"
    GROUP_VIEWER = "group_viewer"


class IsolationMode:
    SHARED = 0
    DEDICATED = 1
    EPHEMERAL = 2


class ContainerRuntime:
    RUNC = 0
    RUNSC = 1


class AdminClient:
    def __init__(self, base_url: str, token: str, timeout: float = 30.0) -> None:
        if not token.strip():
            raise ValueError("management token required")
        self._http = Client(base_url, token, timeout=timeout)

    def close(self) -> None:
        self._http.close()

    def __enter__(self):
        return self

    def __exit__(self, *args):
        self.close()

    def openapi(self) -> Dict[str, Any]:
        return self._http._json("GET", "/admin/v1/openapi.json")

    def get_join(self) -> Dict[str, Any]:
        return self._http._json("GET", "/admin/v1/cluster/join")

    def update_join(self, *, enabled: Optional[bool] = None, approval: Optional[str] = None) -> Dict[str, Any]:
        patch = {k: v for k, v in {"enabled": enabled, "approval": approval}.items() if v is not None}
        return self._http._json("PATCH", "/admin/v1/cluster/join", patch)

    def reveal_join(self) -> Dict[str, str]:
        return self._http._json("POST", "/admin/v1/cluster/join/reveal")

    def rotate_join(self) -> Dict[str, Any]:
        return self._http._json("POST", "/admin/v1/cluster/join/rotate")

    def list_nodes(self) -> List[Dict[str, Any]]:
        return self._http._json("GET", "/admin/v1/nodes")["nodes"]

    def approve_node(self, node_id: str) -> None:
        self._http._json("POST", _node_path(node_id) + "/approve")

    def drain_node(self, node_id: str) -> None:
        self._http._json("POST", _node_path(node_id) + "/drain")

    def resume_node(self, node_id: str) -> None:
        self._http._json("POST", _node_path(node_id) + "/resume")

    def remove_node(self, node_id: str) -> None:
        self._http._json("DELETE", _node_path(node_id))

    def migrate_workspaces(
        self,
        source_node_id: str,
        *,
        target_node_id: str,
        namespace: str = "",
        identity_hash: str = "",
    ) -> Dict[str, Any]:
        _node_path(target_node_id)
        payload: Dict[str, Any] = {"target_node_id": target_node_id}
        if namespace:
            payload["namespace"] = namespace
        if identity_hash:
            payload["identity_hash"] = identity_hash
        return self._http._json("POST", _node_path(source_node_id) + "/migrate", payload)

    def group(self, name: str) -> GroupAdmin:
        return GroupAdmin(self._http, _group_path(name))

    def list_groups(self) -> List[Dict[str, Any]]:
        return self._http._json("GET", "/admin/v1/groups")["groups"]

    def get_group(self, name: str) -> Dict[str, Any]:
        return self._http._json("GET", _group_path(name))

    def create_group(
        self,
        name: str,
        *,
        description: str = "",
        workspace_dir: str = "",
        isolated: bool = False,
        isolation: str = "",
        image: str = "",
        cpus: float = 0.0,
        memory_mb: int = 0,
        pids: int = 0,
        network_mode: str = GroupNetworkMode.PUBLIC_ONLY,
        network_none: bool = False,
        runtime: str = "",
        idle_ttl_seconds: int = 0,
        default_timeout_seconds: int = 0,
        max_upload_bytes: int = 0,
        retention_seconds: int = 0,
    ) -> Dict[str, Any]:
        if not name or not name.strip():
            raise ValueError("group name is required")
        payload: Dict[str, Any] = {"name": name.strip()}
        if description:
            payload["description"] = description
        if workspace_dir:
            payload["workspace_dir"] = workspace_dir
        if isolated:
            payload["isolated"] = True
        if isolation:
            payload["isolation"] = isolation
        if image:
            payload["image"] = image
        if cpus > 0:
            payload["cpus"] = cpus
        if memory_mb > 0:
            payload["memory_mb"] = memory_mb
        if pids > 0:
            payload["pids"] = pids
        if network_none:
            payload["network_none"] = True
            payload["network_mode"] = GroupNetworkMode.NONE
        elif network_mode:
            payload["network_mode"] = network_mode
        if runtime:
            payload["runtime"] = runtime
        if idle_ttl_seconds > 0:
            payload["idle_ttl_seconds"] = idle_ttl_seconds
        if default_timeout_seconds > 0:
            payload["default_timeout_seconds"] = default_timeout_seconds
        if max_upload_bytes > 0:
            payload["max_upload_bytes"] = max_upload_bytes
        if retention_seconds > 0:
            payload["retention_seconds"] = retention_seconds
        return self._http._json("POST", "/admin/v1/groups", payload)

    def update_group(self, name: str, **patch: Any) -> Dict[str, Any]:
        clean = {k: v for k, v in patch.items() if v is not None}
        return self._http._json("PATCH", _group_path(name), clean)

    def delete_group(self, name: str) -> None:
        self._http._json("DELETE", _group_path(name))

    def list_tokens(self) -> List[Dict[str, Any]]:
        return self._http._json("GET", "/admin/v1/tokens")["tokens"]

    def create_role_token(
        self,
        role: str = TokenRole.GROUP_ADMIN,
        *,
        groups: Optional[Sequence[str]] = None,
        label: str = "",
        namespaces: Optional[Sequence[str]] = None,
        expires_at: Optional[str] = None,
    ) -> Dict[str, Any]:
        payload: Dict[str, Any] = {"role": role}
        if groups is not None:
            if isinstance(groups, str):
                raise ValueError("groups must be a sequence of group names")
            payload["groups"] = list(groups)
        if label:
            payload["label"] = label
        if namespaces is not None:
            if isinstance(namespaces, str):
                raise ValueError("namespaces must be a sequence of namespace names")
            payload["namespaces"] = list(namespaces)
        if expires_at is not None:
            payload["expires_at"] = expires_at
        return self._http._json("POST", "/admin/v1/tokens", payload)

    def create_space_token(
        self,
        name: str,
        *,
        workspace_dir: str = "",
        isolated: bool = False,
        isolation: str = "",
        image: str = "",
        cpus: float = 0.0,
        memory_mb: int = 0,
        pids: int = 0,
        network_none: bool = False,
        network_mode: str = "",
        runtime: str = "",
        idle_ttl_seconds: int = 0,
        default_timeout_seconds: int = 0,
        max_upload_bytes: int = 0,
        retention_seconds: int = 0,
        expires_at: Optional[str] = None,
    ) -> Dict[str, Any]:
        """Issue an isolated business space RUNBOX_TOKEN."""
        if not name or not name.strip():
            raise ValueError("space name is required")
        payload: Dict[str, Any] = {"name": name.strip()}
        if workspace_dir:
            payload["workspace_dir"] = workspace_dir
        if isolated:
            payload["isolated"] = True
        if isolation:
            payload["isolation"] = isolation
        if image:
            payload["image"] = image
        if cpus > 0:
            payload["cpus"] = cpus
        if memory_mb > 0:
            payload["memory_mb"] = memory_mb
        if pids > 0:
            payload["pids"] = pids
        if network_none:
            payload["network_none"] = True
        if network_mode:
            payload["network_mode"] = network_mode
        if runtime:
            payload["runtime"] = runtime
        if idle_ttl_seconds > 0:
            payload["idle_ttl_seconds"] = idle_ttl_seconds
        if default_timeout_seconds > 0:
            payload["default_timeout_seconds"] = default_timeout_seconds
        if max_upload_bytes > 0:
            payload["max_upload_bytes"] = max_upload_bytes
        if retention_seconds > 0:
            payload["retention_seconds"] = retention_seconds
        if expires_at is not None:
            payload["expires_at"] = expires_at
        return self._http._json("POST", "/admin/v1/tokens", payload)

    def update_token(self, token_or_space: str, **patch: Any) -> Dict[str, Any]:
        clean = {k: v for k, v in patch.items() if v is not None}
        return self._http._json("PATCH", _token_path(token_or_space), clean)

    def update_space_token(self, token_or_space: str, **patch: Any) -> Dict[str, Any]:
        """Update workspace_dir or container limits of a space token in-place."""
        return self.update_token(token_or_space, **patch)

    def create_token(
        self,
        purpose: str,
        permissions: Sequence[str],
        *,
        namespaces: Optional[Sequence[str]] = None,
        expires_at: Optional[str] = None,
    ) -> Dict[str, Any]:
        """Return the new credential once. Supply an RFC 3339 expiry if needed."""
        payload: Dict[str, Any] = {"purpose": purpose, "permissions": list(permissions)}
        if namespaces is not None:
            if isinstance(namespaces, str):
                raise ValueError("namespaces must be a sequence of namespace names")
            payload["namespaces"] = list(namespaces)
        if expires_at is not None:
            payload["expires_at"] = expires_at
        return self._http._json("POST", "/admin/v1/tokens", payload)

    def rotate_token(self, token_or_space: str, *, grace_seconds: int = 0) -> Dict[str, Any]:
        payload = {"grace_seconds": grace_seconds} if grace_seconds > 0 else None
        return self._http._json("POST", _token_path(token_or_space) + "/rotate", payload)

    def revoke_token(self, token_or_space: str) -> None:
        self._http._json("DELETE", _token_path(token_or_space))

    def list_audit(self, *, group: Optional[str] = None) -> List[Dict[str, Any]]:
        return self._http._json("GET", _monitor_path("audit", group=group))["events"]

    def get_policy(
        self,
        *,
        namespace: Optional[str] = None,
        identity_hash: Optional[str] = None,
    ) -> Dict[str, Any]:
        return self._http._json("GET", _policy_path(namespace, identity_hash))

    def update_policy(
        self,
        patch: Dict[str, Optional[int]],
        *,
        namespace: Optional[str] = None,
        identity_hash: Optional[str] = None,
    ) -> Dict[str, Any]:
        """Pass None for a field to inherit its parent value. Zero is explicit."""
        return self._http._json("PATCH", _policy_path(namespace, identity_hash), patch)

    def preview_cleanup(self, retention_seconds: int) -> Dict[str, Any]:
        return self._http._json(
            "POST",
            "/admin/v1/settings/preview",
            {"retention_seconds": retention_seconds},
        )

    def get_settings(self) -> Dict[str, Any]:
        return self._http._json("GET", "/admin/v1/settings")

    def update_settings(self, **patch: Optional[int]) -> Dict[str, Any]:
        """Pass None to remove an override and inherit the deployment setting."""
        return self._http._json("PATCH", "/admin/v1/settings", patch)

    def overview(self, namespace: Optional[str] = None, *, group: Optional[str] = None) -> Dict[str, Any]:
        return self._http._json("GET", _monitor_path("overview", namespace, group=group))

    def insights(
        self, *, group: Optional[str] = None, namespace: Optional[str] = None,
        window: str = "24h", utc_offset: int = 0,
    ) -> Dict[str, Any]:
        path = _monitor_path("insights", namespace, group=group, window=window, utc_offset=utc_offset)
        return self._http._json("GET", path)

    def browse_workspace(
        self, identity_hash: str, path: str = "", *, group: Optional[str] = None,
        namespace: Optional[str] = None, offset: int = 0,
    ) -> Dict[str, Any]:
        if not re.fullmatch(r"[0-9a-f]{64}", identity_hash):
            raise ValueError("invalid workspace key")
        url = _monitor_path("identities/" + identity_hash + "/files", namespace, group=group, path=path, offset=offset)
        return self._http._json("GET", url)

    def read_workspace_text(
        self, identity_hash: str, path: str, *, group: Optional[str] = None, namespace: Optional[str] = None,
    ) -> str:
        url = _workspace_text_url(identity_hash, path, group, namespace)
        return self._http._json("GET", url)["content"]

    def write_workspace_text(
        self, identity_hash: str, path: str, content: str, *,
        group: Optional[str] = None, namespace: Optional[str] = None,
    ) -> None:
        url = _workspace_text_url(identity_hash, path, group, namespace)
        self._http._json("PUT", url, {"content": content})

    def manage_workspace_files(
        self, identity_hash: str, action: str, paths: Sequence[str], *,
        destination: str = "",
    ) -> List[Dict[str, Any]]:
        if not re.fullmatch(r"[0-9a-f]{64}", identity_hash):
            raise ValueError("invalid workspace key")
        payload: Dict[str, Any] = {"action": action, "paths": list(paths), "destination": destination}
        url = _monitor_path("identities/" + identity_hash + "/files")
        return self._http._json("POST", url, payload)["results"]

    def presign_workspace_file(self, identity_hash: str, method: str, path: str) -> str:
        if not re.fullmatch(r"[0-9a-f]{64}", identity_hash) or not path or method not in ("GET", "PUT"):
            raise ValueError("invalid workspace transfer")
        endpoint = _monitor_path("identities/" + identity_hash + "/transfers")
        url = self._http._json("POST", endpoint, {"method": method, "path": path})["url"]
        if url.startswith("/admin/v1/path?"):
            return self._http.base_url + url
        worker = urllib.parse.urlsplit(url)
        if (worker.scheme != "https" or not worker.hostname or worker.username is not None
                or worker.path != "/v1/path" or not worker.query or worker.fragment):
            raise ValueError("invalid workspace transfer URL")
        return url

    def _workspace_stream(self, identity_hash: str, method: str, path: str, body=None):
        url = self.presign_workspace_file(identity_hash, method, path)
        headers = {"Content-Type": "application/octet-stream"} if method == "PUT" else {}
        try:
            response = self._http._pool.request(
                method, url, headers=headers, body=body, timeout=self._http.timeout,
                redirect=False, retries=False, preload_content=False,
            )
        except (OSError, urllib3.exceptions.HTTPError):
            raise RunboxError(0, "unreachable", "workspace transfer failed") from None
        if not 200 <= response.status < 300:
            try:
                raise _error(response.status, response.read(1 << 20))
            finally:
                response.close()
                response.release_conn()
        return response

    def upload_workspace_file(
        self, identity_hash: str, path: str, source: Union[bytes, BinaryIO, Iterable[bytes]],
    ) -> None:
        """Stream a new file, leaving an existing destination untouched."""
        response = self._workspace_stream(identity_hash, "PUT", path, source)
        try:
            response.drain_conn()
        finally:
            response.close()
            response.release_conn()

    def download_workspace_file(
        self, identity_hash: str, path: str, chunk_size: int = 65536,
    ) -> Iterator[bytes]:
        """Yield the workspace file in bounded chunks."""
        if chunk_size <= 0:
            raise ValueError("chunk_size must be positive")
        response = self._workspace_stream(identity_hash, "GET", path)
        try:
            yield from response.stream(chunk_size)
        finally:
            response.close()
            response.release_conn()

    def list_namespaces(self, *, group: Optional[str] = None) -> List[Dict[str, Any]]:
        return _complete(self._http._json("GET", _monitor_path("namespaces", group=group)), "namespaces")

    def list_identities(
        self,
        namespace: Optional[str] = None,
        *,
        group: Optional[str] = None,
        after: Optional[str] = None,
        limit: int = 100,
    ) -> Dict[str, Any]:
        path = _monitor_path("identities", namespace, group=group, after=after, limit=limit)
        return self._http._json("GET", path)

    def list_tasks(self, namespace: Optional[str] = None, *, group: Optional[str] = None) -> List[Dict[str, Any]]:
        return _complete(self._http._json("GET", _monitor_path("tasks", namespace, group=group)), "tasks")

    def stop_task(self, task_id: str) -> Dict[str, Any]:
        if not re.fullmatch(r"(?:node_[a-zA-Z0-9_-]{1,123}\.[0-9a-f]{64}\.)?[0-9a-f]{32}", task_id):
            raise ValueError("invalid task id")
        return self._http._json("POST", "/admin/v1/tasks/" + task_id + "/stop")


class GroupAdmin:
    """Manage a group's files and read-only workspace mounts on the controller."""

    def __init__(self, client: Client, base: str) -> None:
        self._http = client
        self._base = base
        self.shared = SharedDirectory(client, base + "/shared")

    def list_mounts(self) -> List[Dict[str, Any]]:
        return self._http._json("GET", self._base + "/mounts")["mounts"]

    def ensure_mount(
        self, source: str, target: str, mode: str = "directory", *, disabled: bool = False,
    ) -> None:
        self._http._json("PUT", self._base + "/mounts", {
            "source": source, "target": target, "mode": mode, "readonly": True, "disabled": disabled,
        })

    def delete_mount(self, target: str) -> None:
        self._http._json("DELETE", self._base + "/mounts?" + urllib.parse.urlencode({"target": target}))


class SharedDirectory:
    def __init__(self, client: Client, base: str) -> None:
        self._http = client
        self._base = base

    def list(self, path: str = "", offset: int = 0) -> Dict[str, Any]:
        query = urllib.parse.urlencode({"path": path, "offset": offset})
        return self._http._json("GET", self._base + "?" + query)

    def manage(self, action: str, paths: Sequence[str], destination: str = "") -> List[Dict[str, Any]]:
        return self._http._json("POST", self._base, {
            "action": action, "paths": list(paths), "destination": destination,
        })["results"]

    def _single(self, action: str, path: str, destination: str = "") -> None:
        result, = self.manage(action, [path], destination)
        if result.get("error"):
            raise RunboxError(409, result["error"], "shared file operation failed")

    def ensure_dir(self, path: str) -> None:
        self._single("ensure_dir", path)

    def mkdir(self, path: str) -> None:
        self._single("mkdir", path)

    def extract(self, archive: str, destination: str) -> None:
        self._single("extract", archive, destination)

    def remove(self, path: str) -> None:
        self._single("delete", path)

    def _file(self, path: str) -> str:
        return self._base + "/file?" + urllib.parse.urlencode({"path": path})

    def upload(self, path: str, source: Union[bytes, BinaryIO, Iterable[bytes]]) -> None:
        headers = self._http._headers(None, {"Content-Type": "application/octet-stream"})
        self._http._request("PUT", self._file(path), headers=headers, body=source)

    def download(self, path: str, chunk_size: int = 65536) -> Iterator[bytes]:
        response = self._http._request("GET", self._file(path), headers=self._http._headers(None), stream=True)
        try:
            yield from response.stream(chunk_size)
        finally:
            response.close()
            response.release_conn()

    def write_text(self, path: str, content: str) -> None:
        self.upload(path, content.encode("utf-8"))

    def read_text(self, path: str) -> str:
        return b"".join(self.download(path)).decode("utf-8")
