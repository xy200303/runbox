"""Pooled client for the Runbox HTTP API."""

from __future__ import annotations

import json
import os
import secrets
import shutil
import time
import urllib.parse
from contextlib import asynccontextmanager, contextmanager

from dataclasses import dataclass
from typing import Any, Dict, Iterable, Iterator, List, Optional, Tuple, Union

import urllib3

from .errors import RunboxError
from .identity import Identity

PathLike = Union[str, "os.PathLike[str]"]
FileLike = Any

DEFAULT_TIMEOUT = 330.0
CHUNK = 1 << 20


@dataclass
class FileUpload:
    """One file sent in a multipart request.

    Use ``data`` for bytes already in memory, ``path`` to stream from disk, or
    ``stream`` for any file-like object: an open file, ``io.BytesIO``, a
    ``SpooledTemporaryFile`` behind an upload handler, or a pipe. Exactly one
    must be set.

    ``stream`` objects are read lazily and never closed by the client, so a
    handler can hand over its incoming upload directly instead of writing it to
    disk first. When the length is unknown the request is sent with
    ``Transfer-Encoding: chunked``.
    """

    name: str
    data: Optional[bytes] = None
    path: Optional[PathLike] = None
    stream: Optional[FileLike] = None
    size: Optional[int] = None
    content_type: str = "application/octet-stream"

    def __post_init__(self) -> None:
        given = [self.data is not None, self.path is not None, self.stream is not None]
        if sum(given) != 1:
            raise ValueError("set exactly one of data, path or stream")
        if self.path is not None:
            self.size = os.path.getsize(self.path)
        elif self.data is not None:
            self.size = len(self.data)
        elif self.size is None:
            self.size = _remaining_size(self.stream)

    def open(self):
        if self.path is not None:
            return open(self.path, "rb")
        if self.data is not None:
            import io

            return io.BytesIO(self.data)
        return self.stream


class Client:
    """A Runbox HTTP client."""

    def __init__(
        self,
        base_url: str,
        api_key: str = "",
        identity: Optional[Identity] = None,
        timeout: float = DEFAULT_TIMEOUT,
    ) -> None:
        self.base_url = base_url.rstrip("/")
        if not self.base_url.startswith(("http://", "https://")):
            raise ValueError("base_url must be an absolute http(s) URL")
        self.api_key = api_key
        self.identity = identity
        self.timeout = timeout
        self._pool = urllib3.PoolManager(maxsize=10, retries=False)

    def close(self) -> None:
        self._pool.clear()

    def __enter__(self):
        return self

    def __exit__(self, *args):
        self.close()

    def _resolve_identity(self, identity: Optional[Identity]) -> Optional[Identity]:
        return identity or self.identity

    def _headers(
        self,
        identity: Optional[Identity] = None,
        extra: Optional[Dict[str, str]] = None,
    ) -> Dict[str, str]:
        headers = {"Accept": "application/json", "User-Agent": "runbox-python/0.3.0"}
        selected = self._resolve_identity(identity)
        if selected is not None:
            headers.update(selected.headers())
        if self.api_key:
            headers["Authorization"] = "Bearer " + self.api_key
        if extra:
            headers.update(extra)
        return headers

    def _request(self, method, path, *, headers, body=None, timeout=None, stream=False):
        response = self._pool.request(
            method, self.base_url + path, headers=headers, body=body,
            timeout=timeout or self.timeout, redirect=False, retries=False,
            preload_content=not stream,
        )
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
        return json.loads(response.data) if response.data else None

    def _text(self, method: str, path: str, identity: Optional[Identity] = None) -> str:
        response = self._request(method, path, headers=self._headers(identity))
        return response.data.decode("utf-8", "replace")

    def health(self) -> Dict[str, Any]:
        return self._json("GET", "/health")

    def ready(self) -> Dict[str, Any]:
        return self._json("GET", "/ready")

    def capabilities(self) -> Dict[str, Any]:
        return self._json("GET", "/v1/capabilities")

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
    ) -> Dict[str, Any]:
        file_list = list(files or [])
        request_timeout = max(self.timeout, timeout + 30)
        if not file_list:
            return self._json(
                "POST",
                "/v1/exec",
                {"command": command, "timeout_seconds": timeout},
                identity=identity,
                timeout=request_timeout,
            )
        fields: List[Tuple[str, str]] = [("command", command), ("timeout_seconds", str(timeout))]
        return self._multipart("/v1/exec", fields, file_list, identity, request_timeout)

    def upload(self, name: str, data: bytes) -> Dict[str, Any]:
        return self.upload_batch([FileUpload(name=name, data=data)])[0]

    def upload_stream(
        self,
        name: str,
        stream: FileLike,
        size: Optional[int] = None,
        identity: Optional[Identity] = None,
        content_type: str = "application/octet-stream",
    ) -> Dict[str, Any]:
        """Upload from an open file-like object without touching the disk.

        Pass the upload object an HTTP framework already gave you, for example
        ``request.files["f"].stream`` (Flask) or ``upload.file`` (FastAPI). The
        stream is not closed.
        """
        uploaded = self.upload_batch(
            [FileUpload(name=name, stream=stream, size=size, content_type=content_type)],
            identity=identity,
        )
        return uploaded[0]

    def upload_file(self, path: PathLike) -> Dict[str, Any]:
        return self.upload_batch([FileUpload(name=os.path.basename(os.fspath(path)), path=path)])[0]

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
                  max_bytes=None, identity=None) -> Dict[str, Any]:
        params = dict(path=path, start_line=start_line, end_line=end_line, offset=offset,
                      max_bytes=max_bytes)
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

    def start_job(self, command: str, timeout=0, identity=None) -> Dict[str, Any]:
        return self._json("POST", "/v1/jobs", {"command": command, "timeout_seconds": timeout}, identity)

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

    def exec_stream(self, command: str, timeout=0, identity=None) -> Iterator[Dict[str, Any]]:
        headers = self._headers(identity, {"Accept": "application/x-ndjson", "Content-Type": "application/json"})
        body = json.dumps({"command": command, "timeout_seconds": timeout}).encode()
        with self._request("POST", "/v1/exec/stream", headers=headers, body=body,
                           timeout=max(self.timeout, timeout + 30), stream=True) as response:
            pending = bytearray()
            for chunk in response.stream(65536):
                pending.extend(chunk)
                while b"\n" in pending:
                    line, _, pending = pending.partition(b"\n")
                    event = json.loads(line)
                    yield event
                    if event["type"] in ("error", "exit"):
                        return
            raise EOFError("command stream closed without an exit or error event")

    @contextmanager
    def terminal(self, command="", *, rows=30, cols=100, timeout=0, identity=None):
        """Open a PTY and yield a JSON event connection after the ready message."""
        from websockets.sync.client import connect

        url = "ws" + self.base_url[4:] + "/v1/terminal"
        with connect(url, additional_headers=self._headers(identity)) as socket:
            terminal = Terminal(socket)
            terminal.send("start", command=command, rows=rows, cols=cols, timeout_seconds=timeout)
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
        headers = self._headers(identity)
        headers.pop("Accept")
        async with AsyncClient(headers=headers, timeout=self.timeout, follow_redirects=False) as http:
            async with streamable_http_client(self.base_url + "/mcp", http_client=http) as streams:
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
        chunks = list(self._iter_parts(boundary, fields, files))
        known = all(file.size is not None for file in files)

        if known:
            headers["Content-Length"] = str(sum(_chunk_size(chunk) for chunk in chunks))
        response = self._request("POST", path, headers=headers,
                                 body=self._flatten(chunks), timeout=timeout)
        return json.loads(response.data) if response.data else None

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
                f'Content-Disposition: form-data; name="files"; filename="{_escape(file.name)}"\r\n'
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
        if file.path is not None:
            with open(file.path, "rb") as handle:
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


def _error(status: int, body: bytes) -> RunboxError:
    code = f"http_{status}"
    message = body.decode("utf-8", "replace").strip()
    try:
        payload = json.loads(body)
        code = str(payload.get("code") or code)
        message = str(payload.get("message") or message)
    except (ValueError, TypeError):
        pass
    if not message or message.startswith("<"):
        message = f"HTTP {status}"
    return RunboxError(status, code, message[:2048])
