"""Errors raised by the Runbox client."""

from __future__ import annotations


class RunboxError(Exception):
    """An HTTP error returned by the runner."""

    def __init__(self, status: int, code: str, message: str) -> None:
        super().__init__(f"{status} {code}: {message}")
        self.status = status
        self.code = code
        self.message = message
        self.completed = []
        self.failed_index = None
        self.log_path = None
        self.output_lines = 0
        self.output_bytes = 0
        self.output_truncated = False
        self.log_truncated = False


class IdentityError(ValueError):
    """An identity is missing, ambiguous or invalid."""
