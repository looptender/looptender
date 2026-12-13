import hashlib
import sys
from pathlib import Path

VERSION = "traceweave-release-manifest-v1"


class Refused(Exception):
    pass


def parse(data, tag):
    head, sep, body = data.partition(b"\n\n")
    if not sep:
        raise Refused("the manifest has no header")
    lines = head.decode("utf-8").split("\n")
    if len(lines) != 3 or lines[0] != VERSION:
        raise Refused(f"the manifest is not {VERSION}")
    if lines[1] != f"tag {tag}":
        raise Refused(f"the manifest names {lines[1]!r}, not tag {tag}")
    fields = body.split(b"\0")
    if fields[-1] != b"" or (len(fields) - 1) % 3:
        raise Refused("the manifest's records are malformed")
    records = {}
    for i in range(0, len(fields) - 1, 3):
        subject, asset = fields[i].decode("utf-8"), fields[i + 1].decode("utf-8")
        parts = subject.split(" ")
        if len(parts) != 3 or len(parts[1]) != 64 or not parts[2].isdigit():
            raise Refused(f"the manifest record {subject!r} is malformed")
        if asset in records:
            raise Refused(f"the manifest names {asset} twice")
        records[asset] = (parts[1], int(parts[2]))
    return records


def check(manifest, tag, directory):
    records = parse(Path(manifest).read_bytes(), tag)
    files = {p.name: p for p in Path(directory).iterdir()}
    for name, path in sorted(files.items()):
        if path.is_symlink() or not path.is_file():
            raise Refused(f"{name} is not a regular file")
    if set(files) != set(records):
        missing = sorted(set(records) - set(files))
        extra = sorted(set(files) - set(records))
        raise Refused(f"the files differ from the signed manifest: missing {missing}, not signed {extra}")
    for name in sorted(files):
        data = files[name].read_bytes()
        digest, length = records[name]
        if len(data) != length or hashlib.sha256(data).hexdigest() != digest:
            raise Refused(f"{name} is not the file the manifest signed")
    return sorted(files)


def main(argv):
    if len(argv) != 4:
        print("usage: check-release-manifest.py MANIFEST TAG DIRECTORY", file=sys.stderr)
        return 2
    try:
        names = check(argv[1], argv[2], argv[3])
    except (Refused, OSError, UnicodeDecodeError) as error:
        print(f"check-release-manifest: refused: {error}", file=sys.stderr)
        return 1
    for name in names:
        print(f"signed: {name}")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
