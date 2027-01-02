"""Pooled client for the Runbox HTTP API."""

from __future__ import annotations

import asyncio
import json
import os
import re
import secrets
import shutil
import time
import urllib.parse
from contextlib import asynccontextmanager, contextmanager

from dataclasses import dataclass
from typing import Any, Dict, Iterable, Iterator, List, Optional, Tuple, Union

import urllib3

from ._routes import Routes, valid_origin
from ._version import __version__
from .errors import IdentityError, RunboxError
from .identity import Identity, _valid_scope_name

PathLike = Union[str, "os.PathLike[str]"]
FileLike = Any

DEFAULT_TIMEOUT = 330.0
CHUNK = 1 << 20


class Isolation:
    """Container isolation tiers managed by a host runboxd pool."""

    SHARED = "shared"
    DEDICATED = "dedicated"
    EPHEMERAL = "ephemeral"
    VALID = frozenset({SHARED, DEDICATED, EPHEMERAL})


@dataclass
class FileUpload:
    """A workspace-relative destination path and its data source.

    Use ``data`` for bytes already in memory, ``local_path`` to stream from disk, or
    ``stream`` for any file-like object: an open file, ``io.BytesIO``, a
    ``SpooledTemporaryFile`` behind an upload handler, or a pipe. Exactly one
    must be set.

    ``stream`` objects are read lazily and never closed by the client, so a
    handler can hand over its incoming upload directly instead of writing it to
    disk first. When the length is unknown the request is sent with
    ``Transfer-Encoding: chunked``.
    """

    path: str
    data: Optional[bytes] = None
    local_path: Optional[PathLike] = None
    stream: Optional[FileLike] = None
    size: Optional[int] = None
    content_type: str = "application/octet-stream"

    def __post_init__(self) -> None:
        if "\r" in self.content_type or "\n" in self.content_type:
            raise ValueError("invalid content type")
        given = [self.data is not None, self.local_path is not None, self.stream is not None]
        if sum(given) != 1:
            raise ValueError("set exactly one of data, local_path or stream")
        if self.local_path is not None:
            self.size = os.path.getsize(self.local_path)
        elif self.data is not None:
            self.size = len(self.data)
        elif self.size is None:
            self.size = _remaining_size(self.stream)

    def open(self):
        if self.local_path is not None:
            return open(self.local_path, "rb")
        if self.data is not None:
            import io

            return io.BytesIO(self.data)
        return self.stream


class Client:
    """Runbox client. Omit cluster for discovery, use True to force direct routing or False to stay on the Server."""

    def __init__(
        self,
        base_url: str,
        token: str = "",
        identity: Optional[str] = None,
        timeout: float = DEFAULT_TIMEOUT,
        *,
        group: Optional[str] = None,
        namespace: Optional[str] = None,
        cluster: Optional[bool] = None,
        allow_http_cluster: bool = False,
        isolation: Optional[str] = None,
        stateless: bool = False,
    ) -> None:
        self.base_url = base_url.rstrip("/")
        if not self.base_url.startswith(("http://", "https://")):
            raise ValueError("base_url must be an absolute http(s) URL")
        if group is not None and not _valid_scope_name(group):
            raise IdentityError("invalid group")
        if isolation is not None and isolation not in Isolation.VALID:
            raise ValueError("isolation must be shared, dedicated or ephemeral")
        if stateless:
            if isolation is not None and isolation != Isolation.EPHEMERAL:
                raise ValueError("stateless mode requires ephemeral isolation")
            isolation = Isolation.EPHEMERAL
        eligible = bool(token and token.strip()) and valid_origin(self.base_url, allow_http=allow_http_cluster)
        if cluster and not eligible:
            raise ValueError("cluster requires an HTTPS controller origin and token")
        self._allow_http_cluster = allow_http_cluster
        self._routes = (
            Routes(self.base_url, allow_http=allow_http_cluster, forced=bool(cluster))
            if eligible and cluster is not False else None
        )
        self.token = token
        self.group = group
        if namespace is not None and identity is None:
            raise ValueError("namespace requires an identity")
        self.identity = Identity(identity, namespace, group) if identity is not None else None
        self.isolation = isolation
        self.stateless = stateless
        self.timeout = timeout
        self._pool = urllib3.PoolManager(maxsize=10, retries=False)

    def with_group(self, group: str) -> "Client":
        """Return a shallow client view targeting the named business group."""
        if not _valid_scope_name(group):
            raise IdentityError("invalid group")
        clone = object.__new__(Client)
        clone.__dict__.update(self.__dict__)
        clone.group = group
        if self.identity is not None:
            clone.identity = Identity(self.identity.identity, self.identity.namespace, group)
        return clone

    def with_isolation(self, isolation: str, *, stateless: bool = False) -> "Client":
        """Return a shallow client view bound to a container isolation tier."""
        if isolation not in Isolation.VALID:
            raise ValueError("isolation must be shared, dedicated or ephemeral")
        if stateless and isolation != Isolation.EPHEMERAL:
            raise ValueError("stateless mode requires ephemeral isolation")
        clone = object.__new__(Client)
        clone.__dict__.update(self.__dict__)
        clone.isolation = isolation
        clone.stateless = stateless
        return clone

    def close(self) -> None:
        self._pool.clear()

    def __enter__(self):
        return self

    def __exit__(self, *args):
        self.close()

    def _resolve_identity(self, identity: Optional[Identity]) -> Optional[Identity]:
        selected = identity or self.identity
        if selected is not None and selected.group is None and self.group is not None:
            return Identity(selected.identity, selected.namespace, self.group)
        return selected

    def _headers(
        self,
        identity: Optional[Identity] = None,
        extra: Optional[Dict[str, str]] = None,
    ) -> Dict[str, str]:
        headers = {"Accept": "application/json", "User-Agent": f"runbox-python/{__version__}"}
        selected = self._resolve_identity(identity)
        if selected is not None:
            headers.update(selected.headers())
        elif self.group is not None:
            headers["X-Runbox-Group"] = self.group
        if self.token:
            headers["Authorization"] = "Bearer " + self.token
        if extra:
            headers.update(extra)
        return headers

    def _route_cache_key(self, selected: Identity) -> str:
        key = selected.canonical_key()
        return f"{key}:{self.isolation}" if self.isolation else key

    def _use_worker(self) -> bool:
        return self._routes is not None and self._routes.enabled(
            lambda: self._json("GET", "/v1/capabilities", timeout=min(15, self.timeout))
        )

    def resolve(self, identity: Optional[Identity] = None) -> Dict[str, Any]:
        """Return the short-lived route for backend use. Keep access_token private."""
        selected = self._resolve_identity(identity)
        if selected is None or not self._use_worker():
            raise ValueError("cluster mode and identity required")
        return self._resolve_route(selected)

    def _resolve_route(self, selected: Identity) -> Dict[str, Any]:
        payload: Optional[Dict[str, Any]] = None
        if self.isolation or self.stateless:
            payload = {}
            if self.isolation:
                payload["isolation"] = self.isolation
            if self.stateless:
                payload["stateless"] = True
        return self._routes.resolve(
            self._route_cache_key(selected),
            lambda: self._json(
                "POST", "/v1/routes/resolve", payload, identity=selected, timeout=min(15, self.timeout)
            ),
            bypass_cache=self.stateless or self.isolation == Isolation.EPHEMERAL,
        )

    def _target(self, path, headers):
        is_sandbox = (path.startswith("/v1/") and path not in ("/v1/routes/resolve", "/v1/capabilities")) or path == "/mcp"
        if not is_sandbox or not self._use_worker():
            if is_sandbox and (self.isolation or self.stateless):
                outgoing = headers.copy()
                if self.isolation:
                    outgoing["X-Runbox-Isolation"] = self.isolation
                if self.stateless:
                    outgoing["X-Runbox-Stateless"] = "true"
                return self.base_url + path, outgoing, None
            return self.base_url + path, headers, None
        outgoing = headers.copy()
        selector = Identity(
            outgoing.pop("X-Runbox-Identity", ""),
            outgoing.pop("X-Runbox-Namespace", None),
            outgoing.pop("X-Runbox-Group", None),
        )
        route = self._resolve_route(selector)
        outgoing["Authorization"] = "Bearer " + route["access_token"]
        cache_ref = None if (self.stateless or self.isolation == Isolation.EPHEMERAL or route.get("one_shot") or route.get("stateless")) else (
            self._route_cache_key(selector), route["access_token"]
        )
        return route["endpoint"] + path, outgoing, cache_ref

    def _request(self, method, path, *, headers, body=None, timeout=None, stream=False):
        for attempt in range(2):
            url, outgoing, cached = self._target(path, headers)
            replay = cached and method == "GET" and body is None and not attempt
            try:
                response = self._pool.request(
                    method, url, headers=outgoing, body=body,
                    timeout=timeout or self.timeout, redirect=False, retries=False,
                    preload_content=not stream,
                )
            except (OSError, urllib3.exceptions.HTTPError):
                if cached:
                    self._routes.forget(*cached)
                if replay:
                    continue
                raise
            if cached and response.status in (401, 503):
                self._routes.forget(*cached)
                if replay:
                    response.close()
                    continue
            break
        if not 200 <= response.status < 300:
            try:
                raise _error(response.status, response.data)
            finally:
                response.close()
        return response

    def _json(
        self,
        method: str,
        path: str,
        payload: Optional[Dict[str, Any]] = None,
        identity: Optional[Identity] = None,
        timeout: Optional[float] = None,
    ) -> Any:
        body = json.dumps(payload).encode() if payload is not None else None
        extra = {"Content-Type": "application/json"} if body is not None else None
        response = self._request(method, path, headers=self._headers(identity, extra),
                                 body=body, timeout=timeout)
        return _decode(response.data)

    def _text(self, method: str, path: str, identity: Optional[Identity] = None) -> str:
        response = self._request(method, path, headers=self._headers(identity))
        return response.data.decode("utf-8", "replace")

    def health(self) -> Dict[str, Any]:
        return self._json("GET", "/health")

    def ready(self) -> Dict[str, Any]:
        return self._json("GET", "/ready")

    def capabilities(self) -> Dict[str, Any]:
        result = self._json("GET", "/v1/capabilities")
        if self._routes is not None:
            self._routes.observe(result)
        return result

    def metrics(self) -> str:
        """Prometheus exposition text from GET /metrics."""
        return self._text("GET", "/metrics")

    def wait_ready(
        self,
        timeout: float = 30.0,
        interval: float = 0.5,
        identity: Optional[Identity] = None,
    ) -> Dict[str, Any]:
        """Poll GET /ready until it answers, or raise after ``timeout`` seconds."""
        deadline = time.monotonic() + timeout
        last: Optional[Exception] = None
        while True:
            try:
                return self._json("GET", "/ready", identity=identity, timeout=min(self.timeout, 10))
            except RunboxError as error:
                last = error
                if error.status != 503:
                    raise
            except (OSError, urllib3.exceptions.HTTPError) as error:  # connection refused while the runner boots
                last = error
            if time.monotonic() >= deadline:
                raise TimeoutError(f"runner did not become ready in {timeout}s") from last
            time.sleep(interval)

    def exec(
        self,
        command: str,
        timeout: int = 60,
        files: Optional[Iterable[FileUpload]] = None,
        identity: Optional[Identity] = None,
        *,
        skip_outputs: bool = False,
        secrets: Optional[Dict[str, str]] = None,
        max_output_lines: int = 0,
        max_output_tokens: int = 0,
        output_log: Optional[str] = None,
    ) -> Dict[str, Any]:
        file_list = list(files or [])
        request_timeout = max(self.timeout, timeout + 30)
        if not file_list:
            payload: Dict[str, Any] = {
                "command": command,
                "timeout_seconds": timeout,
                "skip_outputs": skip_outputs,
            }
            if secrets:
                payload["secrets"] = secrets
            if max_output_lines != 0:
                payload["max_output_lines"] = max_output_lines
            if max_output_tokens != 0:
                payload["max_output_tokens"] = max_output_tokens
            if output_log:
                payload["output_log"] = output_log
            return self._json(
                "POST",
                "/v1/exec",
                payload,
                identity=identity,
                timeout=request_timeout,
            )
        fields: List[Tuple[str, str]] = [("command", command), ("timeout_seconds", str(timeout))]
        if skip_outputs:
            fields.append(("skip_outputs", "true"))
        if secrets:
            fields.append(("secrets", json.dumps(secrets, ensure_ascii=False)))
        if max_output_lines != 0:
            fields.append(("max_output_lines", str(max_output_lines)))
        if max_output_tokens != 0:
            fields.append(("max_output_tokens", str(max_output_tokens)))
        if output_log:
            fields.append(("output_log", output_log))
        return self._multipart("/v1/exec", fields, file_list, identity, request_timeout)

    def upload(self, path: str, data: bytes) -> Dict[str, Any]:
        return self._put_file(FileUpload(path, data=data))

    def upload_stream(
        self,
        path: str,
        stream: FileLike,
        size: Optional[int] = None,
        identity: Optional[Identity] = None,
    ) -> Dict[str, Any]:
        """Copy a stream to a workspace path without closing the caller's stream."""
        return self._put_file(FileUpload(path, stream=stream, size=size), identity)

    def upload_file(self, path: str, local_path: PathLike) -> Dict[str, Any]:
        return self._put_file(FileUpload(path, local_path=local_path))

    def _put_file(self, file: FileUpload, identity: Optional[Identity] = None) -> Dict[str, Any]:
        headers = self._headers(identity, {"Content-Type": "application/octet-stream"})
        if file.size is not None:
            headers["Content-Length"] = str(file.size)
        endpoint = "/v1/path?" + urllib.parse.urlencode({"path": file.path})
        response = self._request("PUT", endpoint, headers=headers, body=_PartBody(file))
        return json.loads(response.data)

    def upload_batch(
        self,
        files: Iterable[FileUpload],
        identity: Optional[Identity] = None,
    ) -> List[Dict[str, Any]]:
        uploaded = self._multipart("/v1/files/batch", [], list(files), identity, self.timeout)
        return list(uploaded.get("files", []))

    def list(self, path: str = "", identity: Optional[Identity] = None) -> List[Dict[str, Any]]:
        query = {"path": path} if path else None
        data = self._json("GET", self._url_path("/v1/list", query), identity=identity)
        return list(data.get("entries", []))

    def read_text(self, path: str, *, start_line=None, end_line=None, offset=None,
                  max_lines=None, max_tokens=None, identity=None) -> Dict[str, Any]:
        params = dict(path=path, start_line=start_line, end_line=end_line, offset=offset,
                      max_lines=max_lines, max_tokens=max_tokens)
        url = self._url_path("/v1/text", {k: v for k, v in params.items() if v is not None})
        return self._json("GET", url, identity=identity)

    def write_text(self, path: str, content: str, identity=None) -> None:
        self._request("PUT", self._url_path("/v1/text", {"path": path}),
                      body=content.encode("utf-8"),
                      headers=self._headers(identity, {"Content-Type": "text/plain; charset=utf-8"}))

    def edit_text(self, path: str, edits: List[Dict[str, Any]], identity=None) -> None:
        self._json("PATCH", self._url_path("/v1/text", {"path": path}), {"edits": edits}, identity)

    def apply_patch(self, diff: str, *, check=False, identity=None) -> Dict[str, Any]:
        return self._json("POST", "/v1/patch", {"diff": diff, "check": check}, identity)

    def create_transfer(self, method: str, path: str, *, max_bytes: int, origin: str = "",
                        ttl_seconds: int = 60, identity: Optional[Identity] = None) -> Dict[str, Any]:
        """Issue one path-bound bearer token for a browser upload or download."""
        return self._json("POST", "/v1/transfers", {
            "method": method, "path": path, "max_bytes": max_bytes,
            "origin": origin, "ttl_seconds": ttl_seconds,
        }, identity)

    def presign(self, method: str, path: str, *, max_bytes: int, origin: str = "",
                ttl_seconds: int = 60, identity: Optional[Identity] = None) -> str:
        """Return only the single-use upload or download URL for a browser."""
        result = self._json("POST", "/v1/transfers", {
            "method": method, "path": path, "max_bytes": max_bytes,
            "origin": origin, "ttl_seconds": ttl_seconds, "presign": True,
        }, identity)
        url = result.get("url", "")
        if url.startswith("/v1/path?") and not (self._routes and self._routes.direct):
            return self.base_url + url
        if not url.startswith("https://") and not (self._allow_http_cluster and url.startswith("http://")):
            raise ValueError("missing or invalid Runbox presigned URL")
        return url

    @staticmethod
    def _session_path(session_id: str) -> str:
        if not isinstance(session_id, str) or not re.fullmatch(r"[0-9a-f]{32}", session_id):
            raise ValueError("invalid session ID")
        return "/v1/sessions/" + session_id

    def create_session(self, runtime: str, *, idle_timeout_seconds: int = 0, lifetime_seconds: int = 0,
                       identity: Optional[Identity] = None) -> Dict[str, Any]:
        return self._json("POST", "/v1/sessions", {
            "runtime": runtime, "idle_timeout_seconds": idle_timeout_seconds,
            "lifetime_seconds": lifetime_seconds,
        }, identity)

    def sessions(self, identity: Optional[Identity] = None) -> List[Dict[str, Any]]:
        return self._json("GET", "/v1/sessions", identity=identity)["sessions"]

    def session(self, session_id: str, identity: Optional[Identity] = None) -> Dict[str, Any]:
        return self._json("GET", self._session_path(session_id), identity=identity)

    def exec_session(self, session_id: str, code: str, timeout: int = 0,
                     identity: Optional[Identity] = None, *,
                     secrets: Optional[Dict[str, str]] = None,
                     max_output_lines: int = 0, max_output_tokens: int = 0,
                     output_log: Optional[str] = None) -> Dict[str, Any]:
        payload: Dict[str, Any] = {"code": code, "timeout_seconds": timeout}
        if secrets:
            payload["secrets"] = secrets
        if max_output_lines != 0:
            payload["max_output_lines"] = max_output_lines
        if max_output_tokens != 0:
            payload["max_output_tokens"] = max_output_tokens
        if output_log:
            payload["output_log"] = output_log
        return self._json("POST", self._session_path(session_id) + "/exec",
                          payload, identity,
                          timeout=max(self.timeout, timeout + 30))

    def close_session(self, session_id: str, identity: Optional[Identity] = None) -> Dict[str, Any]:
        return self._json("DELETE", self._session_path(session_id), identity=identity)

    def start_job(self, command: str, timeout=0, identity=None, *,
                  secrets: Optional[Dict[str, str]] = None,
                  max_output_lines: int = 0, max_output_tokens: int = 0,
                  output_log: Optional[str] = None) -> Dict[str, Any]:
        payload: Dict[str, Any] = {"command": command, "timeout_seconds": timeout}
        if secrets:
            payload["secrets"] = secrets
        if max_output_lines != 0:
            payload["max_output_lines"] = max_output_lines
        if max_output_tokens != 0:
            payload["max_output_tokens"] = max_output_tokens
        if output_log:
            payload["output_log"] = output_log
        return self._json("POST", "/v1/jobs", payload, identity)

    def jobs(self, identity=None) -> List[Dict[str, Any]]:
        return self._json("GET", "/v1/jobs", identity=identity)["jobs"]

    def job(self, job_id: str, identity=None) -> Dict[str, Any]:
        return self._json("GET", "/v1/jobs/" + urllib.parse.quote(job_id, safe=""), identity=identity)

    def stop_job(self, job_id: str, identity=None) -> Dict[str, Any]:
        return self._json("DELETE", "/v1/jobs/" + urllib.parse.quote(job_id, safe=""), identity=identity)

    def job_output(self, job_id: str, offset=0, limit=0, wait_ms=0, identity=None) -> Dict[str, Any]:
        path = "/v1/jobs/" + urllib.parse.quote(job_id, safe="") + "/output"
        query = {"offset": offset, "limit": limit, "wait_ms": wait_ms}
        return self._json("GET", self._url_path(path, query), identity=identity)

    def exec_stream(self, command: str, timeout=0, identity=None, *,
                    skip_outputs: bool = False,
                    secrets: Optional[Dict[str, str]] = None,
                    max_output_lines: int = 0, max_output_tokens: int = 0,
                    output_log: Optional[str] = None) -> Iterator[Dict[str, Any]]:
        headers = self._headers(identity, {"Accept": "application/x-ndjson", "Content-Type": "application/json"})
        payload: Dict[str, Any] = {"command": command, "timeout_seconds": timeout, "skip_outputs": skip_outputs}
        if secrets:
            payload["secrets"] = secrets
        if max_output_lines != 0:
            payload["max_output_lines"] = max_output_lines
        if max_output_tokens != 0:
            payload["max_output_tokens"] = max_output_tokens
        if output_log:
            payload["output_log"] = output_log
        body = json.dumps(payload).encode()
        with self._request("POST", "/v1/exec/stream", headers=headers, body=body,
                           timeout=max(self.timeout, timeout + 30), stream=True) as response:
            pending = bytearray()
            for chunk in response.stream(65536):
                pending.extend(chunk)
                while b"\n" in pending:
                    line, _, pending = pending.partition(b"\n")
                    event = json.loads(line)
                    if event["type"] == "heartbeat":
                        continue
                    yield event
                    if event["type"] in ("error", "exit"):
                        return
            raise EOFError("command stream closed without an exit or error event")

    @contextmanager
    def terminal(self, command="", *, rows=30, cols=100, timeout=0, max_output_lines=0,
                 max_output_tokens=0, output_log="", log_on_overflow=False, identity=None):
        """Open a PTY and yield a JSON event connection after the ready message."""
        from websockets.sync.client import connect

        url, headers, _ = self._target("/v1/terminal", self._headers(identity))
        with connect("ws" + url[4:], additional_headers=headers) as socket:
            terminal = Terminal(socket)
            terminal.send("start", command=command, rows=rows, cols=cols, timeout_seconds=timeout,
                          max_output_lines=max_output_lines, max_output_tokens=max_output_tokens,
                          output_log=output_log, log_on_overflow=log_on_overflow)
            event = terminal.receive(timeout=self.timeout)
            if event["type"] != "ready":
                detail = event.get("error", {})
                raise RunboxError(0, detail.get("code", "terminal"), detail.get("message", "not ready"))
            yield terminal

    @asynccontextmanager
    async def mcp(self, identity=None):
        """Yield an initialized official MCP client session. Install runbox-sdk[mcp]."""
        from importlib.metadata import version
        from mcp import ClientSession
        from mcp.client.streamable_http import streamable_http_client

        if int(version("mcp").split(".")[0]) >= 2:
            from httpx2 import AsyncClient
        else:
            from httpx import AsyncClient
        url, headers, _ = await asyncio.to_thread(self._target, "/mcp", self._headers(identity))
        headers.pop("Accept")
        async with AsyncClient(headers=headers, timeout=self.timeout, follow_redirects=False) as http:
            async with streamable_http_client(url, http_client=http) as streams:
                async with ClientSession(streams[0], streams[1]) as session:
                    await session.initialize()
                    yield session

    def delete_workspace(self, identity: Optional[Identity] = None) -> None:
        self._json("DELETE", "/v1/workspace", identity=identity)

    def open_path(
        self,
        path: str,
        identity: Optional[Identity] = None,
        range_header: Optional[str] = None,
    ) -> urllib3.HTTPResponse:
        """Open a workspace file as a readable stream.

        The caller owns the response and must close it. Useful to hand the body
        straight to a framework response, for example
        ``StreamingResponse(iter(response))``.
        """
        extra = {"Range": range_header} if range_header else None
        return self._open(self._url_path("/v1/path", {"path": path}), identity, extra)

    def open_archive(
        self,
        paths: Iterable[str],
        identity: Optional[Identity] = None,
    ) -> urllib3.HTTPResponse:
        """Open a tar archive of several paths as a readable stream."""
        query = [("path", path) for path in paths]
        if not query:
            raise ValueError("at least one path is required")
        return self._open(self._url_path("/v1/archive", query), identity)

    def iter_path(
        self,
        path: str,
        chunk_size: int = 65536,
        identity: Optional[Identity] = None,
        range_header: Optional[str] = None,
    ) -> Iterator[bytes]:
        """Yield a workspace file in chunks without buffering it.

        Hand the iterator straight to a framework response, for example
        ``StreamingResponse(client.iter_path("out/report.csv"))``.
        """
        response = self.open_path(path, identity=identity, range_header=range_header)
        try:
            while True:
                chunk = response.read(chunk_size)
                if not chunk:
                    break
                yield chunk
        finally:
            response.close()

    def iter_archive(
        self,
        paths: Iterable[str],
        chunk_size: int = 65536,
        identity: Optional[Identity] = None,
    ) -> Iterator[bytes]:
        """Yield a tar archive in chunks without buffering it."""
        response = self.open_archive(paths, identity=identity)
        try:
            while True:
                chunk = response.read(chunk_size)
                if not chunk:
                    break
                yield chunk
        finally:
            response.close()

    def download_path(
        self,
        path: str,
        destination: Union[PathLike, FileLike],
        identity: Optional[Identity] = None,
        range_header: Optional[str] = None,
    ) -> None:
        extra = {"Range": range_header} if range_header else None
        self._download(self._url_path("/v1/path", {"path": path}), destination, identity, extra)

    def download_path_to(
        self,
        path: str,
        destination: FileLike,
        identity: Optional[Identity] = None,
        range_header: Optional[str] = None,
    ) -> None:
        """Download into an open file-like object instead of a path."""
        self.download_path(path, destination, identity, range_header)

    def download_archive(
        self,
        paths: Iterable[str],
        destination: Union[PathLike, FileLike],
        identity: Optional[Identity] = None,
    ) -> None:
        query = [("path", path) for path in paths]
        if not query:
            raise ValueError("at least one path is required")
        self._download(self._url_path("/v1/archive", query), destination, identity)

    def download_archive_to(
        self,
        paths: Iterable[str],
        destination: FileLike,
        identity: Optional[Identity] = None,
    ) -> None:
        """Download a tar archive into an open file-like object."""
        self.download_archive(paths, destination, identity)

    def _open(
        self,
        path: str,
        identity: Optional[Identity],
        extra: Optional[Dict[str, str]] = None,
    ) -> urllib3.HTTPResponse:
        return self._request("GET", path, headers=self._headers(identity, extra), stream=True)

    def _download(
        self,
        path: str,
        destination: Union[PathLike, FileLike],
        identity: Optional[Identity],
        extra: Optional[Dict[str, str]] = None,
    ) -> None:
        response = self._open(path, identity, extra)
        with response:
            if hasattr(destination, "write"):
                shutil.copyfileobj(response, destination, length=CHUNK)
                return
            with open(os.fspath(destination), "wb") as output:
                shutil.copyfileobj(response, output, length=CHUNK)

    @staticmethod
    def _url_path(path: str, query: Any = None) -> str:
        if not query:
            return path
        return path + "?" + urllib.parse.urlencode(query, doseq=True)

    def _multipart(
        self,
        path: str,
        fields: List[Tuple[str, str]],
        files: List[FileUpload],
        identity: Optional[Identity],
        timeout: float,
    ) -> Any:
        boundary = secrets.token_hex(16)
        headers = self._headers(
            identity,
            {"Content-Type": f"multipart/form-data; boundary={boundary}"},
        )
        manifest = [{"path": file.path} for file in files]
        fields = [*fields, ("manifest", json.dumps(manifest, ensure_ascii=False))]
        chunks = list(self._iter_parts(boundary, fields, files))
        known = all(file.size is not None for file in files)

        if known:
            headers["Content-Length"] = str(sum(_chunk_size(chunk) for chunk in chunks))
        response = self._request("POST", path, headers=headers,
                                 body=self._flatten(chunks), timeout=timeout)
        return _decode(response.data)

    def _iter_parts(
        self,
        boundary: str,
        fields: List[Tuple[str, str]],
        files: List[FileUpload],
    ):
        """Yield bytes and file objects in multipart order."""
        for name, value in fields:
            yield (
                f"--{boundary}\r\n"
                f'Content-Disposition: form-data; name="{_escape(name)}"\r\n\r\n'
            ).encode()
            yield value.encode()
            yield b"\r\n"

        for file in files:
            yield (
                f"--{boundary}\r\n"
                f'Content-Disposition: form-data; name="files"; filename="blob"\r\n'
                f"Content-Type: {file.content_type}\r\n\r\n"
            ).encode()
            yield _PartBody(file)
            yield b"\r\n"

        yield f"--{boundary}--\r\n".encode()

    @staticmethod
    def _flatten(chunks):
        for chunk in chunks:
            if isinstance(chunk, (bytes, bytearray)):
                yield bytes(chunk)
            else:
                yield from chunk


class Terminal:
    def __init__(self, socket):
        self._socket = socket

    def send(self, kind: str, **fields) -> None:
        self._socket.send(json.dumps({"type": kind, **fields}))

    def receive(self, timeout=None) -> Dict[str, Any]:
        return json.loads(self._socket.recv(timeout=timeout))


class _PartBody:
    """A lazily read file body with a known number of bytes, when available."""

    def __init__(self, file: FileUpload) -> None:
        self.file = file
        self.size = file.size

    def __iter__(self):
        file = self.file
        if file.data is not None:
            yield file.data
            return
        if file.local_path is not None:
            with open(file.local_path, "rb") as handle:
                while True:
                    chunk = handle.read(CHUNK)
                    if not chunk:
                        break
                    yield chunk
            return
        while True:
            chunk = file.stream.read(CHUNK)
            if not chunk:
                break
            yield chunk


def _chunk_size(chunk: Any) -> int:
    if isinstance(chunk, (bytes, bytearray)):
        return len(chunk)
    return int(chunk.size or 0)


def _remaining_size(stream: FileLike) -> Optional[int]:
    """Best-effort length of the unread part of a seekable stream."""
    try:
        if not stream.seekable():
            return None
        position = stream.tell()
        end = stream.seek(0, os.SEEK_END)
        stream.seek(position, os.SEEK_SET)
        return max(0, end - position)
    except (AttributeError, OSError, ValueError):
        return None


def _escape(value: str) -> str:
    return value.replace("\\", "_").replace('"', "_").replace("\r", "_").replace("\n", "_")


def _decode(body: bytes) -> Any:
    """Decode a success body.

    Long requests may commit 200 before they finish and then report a failure as
    ``{"error": {...}, "status": N}``. Leading keep-alive newlines are ignored.
    """
    if not body or not body.strip():
        return None
    payload = json.loads(body)
    if (isinstance(payload, dict) and isinstance(payload.get("error"), dict)
            and isinstance(payload.get("status"), int) and payload["status"] > 0):
        raise _error(payload["status"], json.dumps(payload["error"]).encode())
    return payload


def _error(status: int, body: bytes) -> RunboxError:
    code = f"http_{status}"
    message = body.decode("utf-8", "replace").strip()
    payload = None
    try:
        payload = json.loads(body)
        code = str(payload.get("code") or code)
        message = str(payload.get("message") or message)
    except (ValueError, TypeError, AttributeError):
        pass
    if not message or message.startswith("<"):
        message = f"HTTP {status}"
    error = RunboxError(status, code, message[:2048])
    if isinstance(payload, dict):
        error.completed = payload.get("completed", [])
        error.failed_index = payload.get("failed_index")
        error.log_path = payload.get("log_path")
        error.output_lines = payload.get("output_lines", 0)
        error.output_bytes = payload.get("output_bytes", 0)
        error.output_truncated = bool(payload.get("output_truncated", False))
        error.log_truncated = bool(payload.get("log_truncated", False))
    return error
