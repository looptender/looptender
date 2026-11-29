"""Bounded filesystem reads; no subprocess, network or host identity access."""
import hashlib
import os
from pathlib import Path
import stat
import time

from .validation import MAX_BYTES, require, text

LIMIT = 1024 * 1024
OPERATION_END = float("inf")


def private_read(path, limit=MAX_BYTES):
    path = Path(path)
    require(path.is_absolute(), "absolute_path_required")
    # A FIFO can replace the path before open; acquire without waiting for a
    # writer, then reject nonregular descriptors before any read.
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    try:
        s = os.fstat(fd)
        require(stat.S_ISREG(s.st_mode) and s.st_uid == os.getuid() and not s.st_mode & 0o077, "private_regular_file_required")
        require(s.st_size <= limit, "input_bound")
        with os.fdopen(fd, "rb", closefd=False) as stream:
            raw = stream.read(limit + 1)
        require(len(raw) <= limit, "input_bound")
        return raw
    finally:
        os.close(fd)


def file_hash(path, maximum=LIMIT, collect=False, *, deadline=None):
    deadline = OPERATION_END if deadline is None else deadline
    require(Path(path).is_absolute(), "absolute_path_required")
    # A FIFO can replace the path before open; acquire without waiting for a
    # writer, then reject nonregular descriptors before any read.
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    try:
        info = os.fstat(fd)
        require(stat.S_ISREG(info.st_mode) and info.st_size <= maximum, "source_bound")
        total, chunks, hashed = 0, [], hashlib.sha256()
        while True:
            require(time.monotonic() < deadline - 2, "operation_budget")
            chunk = os.read(fd, min(65536, maximum + 1 - total))
            if not chunk:
                break
            total += len(chunk)
            require(total <= maximum, "source_bound")
            hashed.update(chunk)
            if collect:
                chunks.append(chunk)
        require(total == info.st_size and all(getattr(os.fstat(fd), k) == getattr(info, k) for k in ("st_dev", "st_ino", "st_size", "st_mtime_ns", "st_ctime_ns")), "source_changed")
        return hashed.hexdigest(), b"".join(chunks)
    finally:
        os.close(fd)
