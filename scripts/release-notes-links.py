import argparse
import os
import posixpath
import re
import subprocess
import sys
from pathlib import Path
from urllib.parse import unquote

REPOSITORY = "https://github.com/looptender/looptender"
TAG = re.compile(r"v\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?")
FENCE = re.compile(r" {0,3}(?:> ?)*(`{3,}|~{3,})")
CODE = re.compile(r"(?<!`)(`+)(?!`).*?(?<!`)\1(?!`)")
INLINE = re.compile(r"(\]\(\s*)(<[^<>]*>|[^\s()<>]*(?:\([^\s()]*\)[^\s()]*)*)(?=\s*\)|\s+[\"'(])")
DEFINITION = re.compile(r"(^ {0,3}\[(?!\^)[^\]]+\]:\s*)(<[^<>]*>|\S+)(?=\s*$|\s+[\"'(].*[\"')]\s*$)")
OPENING = re.compile(r"\]\(")
ATTRIBUTE = re.compile(r"(<[^<>]*?\b(?:href|src)\s*=\s*[\"'])([^\"']*)", re.IGNORECASE)
HEADING = re.compile(r" {0,3}#{1,6}(?:\s+(.*?))?(?:\s+#+)?\s*$")
ANCHOR = re.compile(r"<[^<>]*?\b(?:id|name)\s*=\s*[\"']([^\"']+)[\"']", re.IGNORECASE)
SCHEME = re.compile(r"[A-Za-z][A-Za-z0-9+.-]*:")


def prose_lines(text):
    fence = None
    for number, line in enumerate(text.splitlines(keepends=True), 1):
        found = FENCE.match(line)
        if fence:
            if found and found[1].startswith(fence) and not line[found.end():].strip():
                fence = None
            yield number, line, False
        elif found:
            fence = found[1]
            yield number, line, False
        else:
            yield number, line, True


def slug(heading):
    heading = re.sub(r"!?\[([^\]]*)\]\([^)]*\)", r"\1", heading)
    heading = re.sub(r"<[^<>]*>", "", heading)
    heading = heading.replace("`", "").replace("*", "").strip().lower()
    return re.sub(r"[^\w\- ]", "", heading).replace(" ", "-")


def anchors(text):
    found, seen = set(), {}
    for _, line, prose in prose_lines(text):
        if not prose:
            continue
        found.update(ANCHOR.findall(line))
        heading = HEADING.match(line)
        if heading:
            base = slug(heading[1] or "")
            count = seen.get(base, 0)
            seen[base] = count + 1
            found.add(f"{base}-{count}" if count else base)
    return found


class Checker:
    def __init__(self, root, tag):
        self.root = Path(root)
        listed = subprocess.run(["git", "-C", str(root), "ls-files", "-z"], capture_output=True, check=True)
        self.files = set(os.fsdecode(listed.stdout).split("\0")) - {""}
        self.folders = {""}
        for name in self.files:
            while name := posixpath.dirname(name):
                self.folders.add(name)
        self.own = f"{REPOSITORY}/blob/{tag}/" if tag else None
        self.tag = tag
        self.anchors = {}

    def problem(self, path, fragment):
        if path in self.folders:
            return f"names a section of the folder {path or '/'}" if fragment else None
        if path not in self.files:
            return f"{path} is not a file in the repository"
        if not fragment or not path.endswith(".md"):
            return None
        if path not in self.anchors:
            self.anchors[path] = anchors((self.root / path).read_text(encoding="utf-8"))
        if unquote(fragment) not in self.anchors[path]:
            return f"{path} has no section #{fragment}"
        return None

    def resolve(self, source, link):
        if self.own and link.startswith(self.own):
            path, _, fragment = link[len(self.own):].partition("#")
            return link, self.problem(unquote(path), fragment)
        if SCHEME.match(link) or link.startswith("//"):
            return link, None
        path, mark, fragment = link.partition("#")
        if source.startswith("changelog.d/"):
            source = "CHANGELOG.md"
        if not link or mark and not fragment:
            return link, "it is empty"
        if path.startswith("/"):
            return link, "it starts at the site's root"
        joined = posixpath.normpath(posixpath.join(posixpath.dirname(source), unquote(path))) if path else source
        joined = "" if joined == "." else joined
        if joined == ".." or joined.startswith("../"):
            return link, "it leaves the repository"
        problem = self.problem(joined, fragment)
        if problem or not self.tag:
            return link, problem
        kind = "tree" if joined in self.folders else "blob"
        target = posixpath.normpath(posixpath.join(posixpath.dirname(source), path)) if path else source
        target = "" if target == "." else target
        return f"{REPOSITORY}/{kind}/{self.tag}/{target}{mark}{fragment}", None

    def document(self, source, text):
        out, problems, relative = [], [], 0
        for number, line, prose in prose_lines(text):
            if not prose:
                out.append(line)
                continue
            code = [match.span() for match in CODE.finditer(line)]
            read = {match.start() for match in INLINE.finditer(line)}
            for match in OPENING.finditer(line):
                if match.start() not in read and not any(start <= match.start() < end for start, end in code):
                    problems.append(f"{source}:{number}: a link that cannot be read: {line[match.start():].strip()[:60]}")

            def replace(match):
                nonlocal relative
                if any(start <= match.start(2) < end for start, end in code):
                    return match[0]
                raw = match[2]
                bracketed = raw.startswith("<") and raw.endswith(">")
                link = raw[1:-1] if bracketed else raw
                target, problem = self.resolve(source, link)
                if problem:
                    problems.append(f"{source}:{number}: {link}: {problem}")
                if not SCHEME.match(link) and not link.startswith("//"):
                    relative += 1
                return match[1] + (f"<{target}>" if bracketed else target)

            for pattern in (INLINE, DEFINITION, ATTRIBUTE):
                code = [match.span() for match in CODE.finditer(line)]
                line = pattern.sub(replace, line)
            out.append(line)
        return "".join(out), problems, relative


def main(argv):
    parser = argparse.ArgumentParser(prog="release-notes-links.py")
    parser.add_argument("--tag", help="the release tag that absolute links name, such as v9.9.9")
    parser.add_argument("--write", action="store_true", help="make relative links absolute, in place")
    parser.add_argument("files", nargs="+", help="Markdown files, as paths from the repository's root")
    args = parser.parse_args(argv)
    if args.write and not args.tag:
        parser.error("--write needs --tag")
    if args.tag and not TAG.fullmatch(args.tag):
        parser.error(f"{args.tag!r} is not a release tag such as v9.9.9")
    root = subprocess.run(["git", "rev-parse", "--show-toplevel"], capture_output=True, text=True, check=True).stdout.strip()
    checker = Checker(root, args.tag)
    results, problems = [], []
    for source in args.files:
        source = posixpath.normpath(source)
        if source not in checker.files:
            problems.append(f"{source}: not a file in the repository")
            continue
        text = (checker.root / source).read_bytes().decode("utf-8")
        changed, found, relative = checker.document(source, text)
        problems += found
        results.append((source, text, changed, relative))
    if problems:
        print("\n".join(problems), file=sys.stderr)
        print(f"release-notes-links: {len(problems)} broken; nothing was changed", file=sys.stderr)
        return 1
    for source, text, changed, relative in results:
        if args.write and changed != text:
            (checker.root / source).write_bytes(changed.encode("utf-8"))
        done = f"made absolute for {args.tag}" if args.write else "found, all resolve"
        print(f"{source}: {relative} relative links {done}")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
