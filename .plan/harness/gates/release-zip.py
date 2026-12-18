#!/usr/bin/env python3
"""Prints the release zip's path, or fails when it was built from other files.

The version stays the same between builds, so the name alone proves nothing. Run
from the repository root.
"""
import re
import sys
import zipfile
from pathlib import Path

version = re.search(r'^const version = "([^"]+)"$', Path("config.go").read_text(), re.M).group(1)
path = Path("dist", f"nightagent-{version}.zip").resolve()
if not path.exists():
    sys.exit(f"{path} is missing. Run make dist.")
with zipfile.ZipFile(path) as bundle:
    packed = {name[4:]: bundle.read(name) for name in bundle.namelist() if name.startswith("src/") and not name.endswith("/")}
stale = [name for name, content in packed.items() if not Path(name).is_file() or Path(name).read_bytes() != content]
stale += [str(file) for file in Path(".").glob("*.go") if str(file) not in packed]
if stale:
    sys.exit(f"{path} is stale: {', '.join(sorted(stale)[:5])}. Run make dist.")
print(path)
