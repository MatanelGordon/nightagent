#!/usr/bin/env python3
"""Prints the release zip's path, or fails when it was built from other files or with another Go.

The version stays the same between builds, so the name alone proves nothing, and
make dist uses whatever Go is on the PATH. Run from the repository root.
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
    expected = re.search(r"go[\d.]+(?=\.linux)", Path("scripts/go-toolchains.sha256").read_text()).group(0)
    for name in ("bin/nightagent-linux-amd64", "bin/nightagent-linux-arm64"):
        if expected.encode() not in bundle.read(name):
            sys.exit(f"{path}: {name} was not built with {expected}. Run make dist GO=/path/to/{expected}/bin/go.")
    packed = {name[4:]: bundle.read(name) for name in bundle.namelist() if name.startswith("src/") and not name.endswith("/")}
stale = [name for name, content in packed.items() if not Path(name).is_file() or Path(name).read_bytes() != content]
stale += [str(file) for file in Path(".").glob("*.go") if str(file) not in packed]
if stale:
    sys.exit(f"{path} is stale: {', '.join(sorted(stale)[:5])}. Run make dist.")
print(path)
