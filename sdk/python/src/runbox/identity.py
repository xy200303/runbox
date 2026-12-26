"""The workspace selector is independent of authorization."""

import hashlib
import re
from dataclasses import dataclass
from typing import Optional

from .errors import IdentityError


def _valid_scope_name(value: str) -> bool:
    return (
        isinstance(value, str)
        and value not in (".", "..")
        and re.fullmatch(r"[A-Za-z0-9._-]{1,128}", value) is not None
    )


@dataclass(frozen=True)
class Identity:
    identity: str
    namespace: Optional[str] = None
    group: Optional[str] = None

    def __post_init__(self) -> None:
        if not isinstance(self.identity, str) or not re.fullmatch(r"[!-~]{1,256}", self.identity):
            raise IdentityError("identity must contain 1-256 visible ASCII characters")
        if self.namespace is not None and not _valid_scope_name(self.namespace):
            raise IdentityError("invalid namespace")
        if self.group is not None and not _valid_scope_name(self.group):
            raise IdentityError("invalid group")

    def headers(self) -> dict[str, str]:
        headers = {"X-Runbox-Identity": self.identity}
        if self.namespace is not None:
            headers["X-Runbox-Namespace"] = self.namespace
        if self.group is not None:
            headers["X-Runbox-Group"] = self.group
        return headers

    def canonical_key(self) -> str:
        value = self.identity
        if self.namespace is not None:
            value = self.namespace + "\x00" + value
        if self.group is not None and self.group != "default":
            value = "group:" + self.group + "\x00" + value
        return hashlib.sha256(value.encode("ascii")).hexdigest()
