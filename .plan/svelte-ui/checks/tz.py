"""Fail when a sketch page shows a time zone outside a clock popover
or a differing-zone suffix.
"""

import glob
import html.parser
import re
import sys

VOID = {"area", "base", "br", "col", "embed", "hr", "img", "input", "link", "meta", "source", "track", "wbr"}
ZONE = re.compile(r"Jerusalem|time zone|times in |\bUTC\b", re.I)


class Page(html.parser.HTMLParser):
    def __init__(self, name):
        super().__init__()
        self.name, self.stack, self.bad = name, [], []

    def allowed(self):
        return any(tz for _, tz in self.stack)

    def skipped(self):
        return any(tag in ("script", "style", "title") for tag, _ in self.stack)

    def handle_starttag(self, tag, attrs):
        a = dict(attrs)
        tz = "data-tz" in a or "data-tz-diff" in a
        if not (self.allowed() or tz) and ZONE.search(a.get("title") or ""):
            self.bad.append(f"{self.name}:{self.getpos()[0]}: title {a['title']!r}")
        if tag not in VOID:
            self.stack.append((tag, tz))

    def handle_startendtag(self, tag, attrs):
        pass

    def handle_endtag(self, tag):
        for i in range(len(self.stack) - 1, -1, -1):
            if self.stack[i][0] == tag:
                del self.stack[i:]
                return

    def handle_data(self, data):
        if self.skipped() or self.allowed():
            return
        if ZONE.search(data) and not data.lstrip().startswith("<!--"):
            self.bad.append(f"{self.name}:{self.getpos()[0]}: {data.strip()[:80]!r}")

    def handle_comment(self, data):
        pass


bad = []
for name in sorted(glob.glob(sys.argv[1] + "/*.html")):
    if name.endswith(("index.html", "_template.html")):
        continue
    p = Page(name.split("/")[-1])
    p.feed(open(name).read())
    bad += p.bad
print("\n".join(bad) if bad else "no zone outside a clock popover")
sys.exit(1 if bad else 0)
