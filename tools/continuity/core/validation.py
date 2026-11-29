"""Pure shared validation and canonical JSON hashing."""
import hashlib
import json

MAX_BYTES = 256 * 1024


class Refused(Exception):
    """Fixed reason codes only; private command output is never propagated."""


def require(condition, reason):
    if not condition:
        raise Refused(reason)


def decode(raw, limit=MAX_BYTES):
    require(len(raw) <= limit, "input_bound")
    def pairs(items):
        result = {}
        for key, value in items:
            require(key not in result, "duplicate_field")
            result[key] = value
        return result
    def bad_constant(_):
        raise Refused("invalid_number")
    try:
        return json.loads(raw, object_pairs_hook=pairs, parse_constant=bad_constant)
    except (ValueError, UnicodeError, TypeError):
        raise Refused("invalid_json") from None


def digest(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True, separators=(",", ":")).encode()).hexdigest()


def text(value, maximum=4096):
    return isinstance(value, str) and 0 < len(value.encode()) <= maximum and all(ord(c) >= 32 and ord(c) != 127 for c in value)
