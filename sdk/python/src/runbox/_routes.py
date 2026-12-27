"""Per-client route lookups. No lock is held during network or workspace I/O."""

import threading
import time
import urllib.parse
from concurrent.futures import Future

from .errors import RunboxError


def valid_origin(value, *, allow_http=False):
    if not isinstance(value, str):
        return False
    schemes = ("https://", "http://") if allow_http else ("https://",)
    if not value.startswith(schemes):
        return False
    try:
        u = urllib.parse.urlsplit(value)
        return (bool(u.hostname) and u.username is None and u.port != 0
                and value == f"{u.scheme}://{u.netloc}" and not value.endswith(":")
                and "\\" not in value and not any(c.isspace() for c in value))
    except ValueError:
        return False


class Routes:
    def __init__(self, controller, *, allow_http=False, forced=False):
        self._controller = controller
        self._allow_http = allow_http
        self._lock = threading.Lock()
        self._entries = {}
        self._pending = {}
        self._forced = forced
        self.direct = forced
        self._refresh = 0.0
        self._probe = None

    def observe(self, capabilities):
        if self._forced:
            return
        features = capabilities.get("features") or {}
        with self._lock:
            self.direct = features.get("routes") is True
            self._refresh = time.monotonic() + 60
            if not self.direct:
                self._entries.clear()

    def enabled(self, lookup):
        """Share one discovery request across identities, without serializing their I/O."""
        with self._lock:
            if self._forced or time.monotonic() < self._refresh:
                return self.direct
            pending = self._probe
            if pending is None:
                self._probe = future = Future()
        if pending is not None:
            return pending.result()
        try:
            try:
                capabilities = lookup()
            except RunboxError as exc:
                if exc.status not in (404, 405):
                    raise
                capabilities = {}
            self.observe(capabilities)
            future.set_result(self.direct)
            return self.direct
        except BaseException as exc:
            future.set_exception(exc)
            raise
        finally:
            with self._lock:
                self._probe = None

    def _validate(self, route):
        if not isinstance(route, dict):
            raise RunboxError(0, "invalid_route", "invalid route response")
        token, ttl = route.get("access_token"), route.get("expires_in")
        node_id = route.get("node_id")
        same_origin = (route.get("endpoint") == self._controller
                       and isinstance(node_id, str) and node_id.startswith("node_primary_"))
        if (not valid_origin(route.get("endpoint"), allow_http=self._allow_http)
                or (route["endpoint"] == self._controller and not same_origin)
                or not node_id or type(ttl) is not int or not 0 < ttl <= 86400
                or not isinstance(token, str) or not token or any(c.isspace() for c in token)):
            raise RunboxError(0, "invalid_route", "invalid cluster route")
        return route, ttl

    def resolve(self, key, lookup, *, bypass_cache=False):
        if bypass_cache:
            route, _ = self._validate(lookup())
            return route.copy()
        with self._lock:
            cached = self._entries.get(key)
            if cached and time.monotonic() < cached[0]:
                return cached[1].copy()
            pending = self._pending.get(key)
            if pending is None:
                self._pending[key] = future = Future()
        if pending is not None:
            route = pending.result()
            if route.get("one_shot") or route.get("stateless"):
                route, _ = self._validate(lookup())
            return route.copy()
        try:
            start = time.monotonic()
            route, ttl = self._validate(lookup())
            if not route.get("one_shot") and not route.get("stateless"):
                with self._lock:
                    self._entries[key] = (start + ttl - min(ttl / 5, 30), route)
                    if len(self._entries) > 4096:
                        del self._entries[next(iter(self._entries))]
            future.set_result(route)
            return route.copy()
        except BaseException as exc:
            future.set_exception(exc)
            raise
        finally:
            with self._lock:
                del self._pending[key]

    def forget(self, key, token):
        with self._lock:
            entry = self._entries.get(key)
            if entry and entry[1]["access_token"] == token:
                del self._entries[key]
