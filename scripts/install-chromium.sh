#!/bin/sh
# Installs what the browser tests need: the Playwright pinned in tools/e2e and its
# headless Chromium. What is there already is not fetched again, so in CI a restored
# ~/.cache/ms-playwright leaves nothing to download. `make chromium` calls it.
set -eu

NODE=${NODE:-node}
root=$(CDPATH='' cd -- "$(dirname "$0")/.." && pwd)
tools=$root/tools/e2e
cli=$tools/node_modules/playwright-core/cli.js

npm ci --prefix "$tools" --no-audit --no-fund
# The tests never open a window, so the headless shell is all of Chromium they use.
"$NODE" "$cli" install --only-shell chromium

# The system libraries come from apt, whose servers can take minutes, and most
# machines have them, GitHub's runners too. So ask for them only when Chromium
# does not start without them.
if ! "$NODE" "$root/scripts/e2e-browser.cjs"; then
  "$NODE" "$cli" install-deps chromium
  "$NODE" "$root/scripts/e2e-browser.cjs"
fi
