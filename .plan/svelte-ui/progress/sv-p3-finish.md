# p3-finish progress

## Gates

- [ ] Every unused classic UI asset is gone and no live code or documentation names a deleted asset.
      CHECK: test -z "$(git grep -nE 'web/(app|settings|schedules|settings-help|logs[a-z-]*)\.(js|css)' -- . ':!.plan/**' ':!CHANGELOG.md' || true)" && test ! -e web/app.js && test ! -e web/style.css && test ! -d web/vendor/monaco-0.58.0
- [x] The Node 24 UI install, static checks, and unit tests pass from the shipped lockfile and workspace cache.
      CHECK: PATH="$HOME/.nvm/versions/node/v24.3.0/bin:$PATH" npm_config_cache="$PWD/build/npm-cache" npm --prefix web ci && PATH="$HOME/.nvm/versions/node/v24.3.0/bin:$PATH" npm_config_cache="$PWD/build/npm-cache" npm --prefix web run check && PATH="$HOME/.nvm/versions/node/v24.3.0/bin:$PATH" npm_config_cache="$PWD/build/npm-cache" npm --prefix web test
      EVIDENCE: 2026-12-23, exit 0; 0 check errors/warnings and 171 tests passed.
- [ ] The UI, UI policy checks, Go binaries, fixtures, and full non-browser test suite pass.
      CHECK: PATH="$HOME/.nvm/versions/node/v24.3.0/bin:$PATH" npm_config_cache="$PWD/build/npm-cache" make ui && PATH="$HOME/.nvm/versions/node/v24.3.0/bin:$PATH" npm_config_cache="$PWD/build/npm-cache" make ui-check && PATH="$HOME/.nvm/versions/node/v24.3.0/bin:$PATH" npm_config_cache="$PWD/build/npm-cache" make build fixtures && PATH="$HOME/.nvm/versions/node/v24.3.0/bin:$PATH" npm_config_cache="$PWD/build/npm-cache" make test
- [x] The built entry page has no inline script or style content or style attribute, and no JavaScript bundle uses dynamic evaluation.
      CHECK: node -e "const f=require('fs'),h=f.readFileSync('web/dist/index.html','utf8');if([...h.matchAll(/<script\b[^>]*>([\s\S]*?)<\/script>/gi),...h.matchAll(/<style\b[^>]*>([\s\S]*?)<\/style>/gi)].some(m=>m[1].trim())||/<[^>]+\sstyle\s*=/i.test(h))process.exit(1)" && ! rg -n -i -e '(^|[^A-Za-z])(eval\s*\(|new\s+Function\s*\()' web/dist --glob '*.js'
      EVIDENCE: 2026-12-23, exit 0 after the final UI build.
- [ ] The built UI contains no external-host URL outside comments or licence text.
      CHECK: ! rg -n -o 'https?://[^"<>[:space:]\\)]+' web/dist
- [x] Documentation names the supported Node version and every requested UI command.
      CHECK: grep -q 'Node 24' README.md && grep -q 'make ui' README.md && grep -q 'make ui-test' README.md && grep -q 'make ui-check' README.md && grep -q 'npm --prefix web ci' README.md && grep -q 'Svelte 5' docs/DECISIONS.md && grep -q 'Tailwind CSS v4' docs/DECISIONS.md
      EVIDENCE: 2026-12-23, exit 0; each Makefile/package command was also checked against its definition.

## CSP audit

Policy compared: `pages.go` gives the app `script-src 'self'` and `style-src 'self' 'unsafe-inline'`; `webassets.go` adds `'wasm-unsafe-eval'` only to `assets/logs-worker.js`.

Commands run after `make ui`:

```sh
node -e "const f=require('fs'),h=f.readFileSync('web/dist/index.html','utf8');if([...h.matchAll(/<script\\b[^>]*>([\\s\\S]*?)<\\/script>/gi),...h.matchAll(/<style\\b[^>]*>([\\s\\S]*?)<\\/style>/gi)].some(m=>m[1].trim())||/<[^>]+\\sstyle\\s*=/i.test(h))process.exit(1)"
rg -n -i -e '(^|[^A-Za-z])(eval\s*\(|new\s+Function\s*\()' web/dist --glob '*.js'
rg -n -o 'https?://[^"<>[:space:]\\)]+' web/dist
```

The first command passed. The dynamic-evaluation search returned no matches, including `assets/logs-worker.js`, Monaco's lazy chunks and the sql.js worker bundle. The URL search found no application API or asset pointed at another host, but it did find external URL literals from dependencies and SVG namespaces in `favicon.svg`, `assets/favicon-*.svg`, `assets/index-*.js`, `assets/index-*.css`, `assets/FlowCanvas-*.js`, `assets/editor-*.js`, `assets/format-*.js`, and `assets/logs-worker.js`. These include runtime diagnostic/documentation URLs from Svelte and Monaco and Svelte Flow attribution/error URLs, not only comments or licence text, so the stated no-external-URL check is blocked in off-limits UI source/dependency code.

## Notes

- Deleted assets were checked by exact path and basename across Go, tests, `scripts/`, the Makefile, workflows and docs before removal. `web/logs-chat-budget.js`, `web/logs-db-parts.js`, `web/logs-worker.js`, and `web/vendor/sqljs-1.17.0/*` remain because the Logs worker source and parity tests still read them.
- `web/fonts/` remains because `web/src/app.css` imports all three fonts and `report.go` embeds Inter into generated reports. `web/favicon.svg` remains as Vite's source and is separately embedded for the unauthenticated favicon route.
- Browser suites are left to the coordinator because Chromium cannot start inside this sandbox.

## Blocked

- `web/src/logs/engine/chat-budget.test.ts:11`, `parts.test.ts:13`, `worker-parity.test.ts:13,33,51`, `web/src/logs/engine/sql-js.ts:4`, and `web/src/logs/workers/logs-worker.ts:1` keep three classic scripts and `web/vendor/sqljs-1.17.0/*` in use. Those paths belong to the concurrent Logs worker.
- `test.sh:22` still syntax-checks `web/*.js`; `test.sh` is outside this worker's allowlist.
- Dependency-generated external URL literals listed in the CSP audit come from off-limits `web/src/**` or dependency/build configuration.
- `release/nightagent-0.2.0.zip` contains an old UI path, so the acceptance grep reports that binary. Rebuilding or editing `release/**` was explicitly postponed.
- `TestRecurringFilesPublish` fails on this Mac because the published folder lacks the expected setgid bit (`drwxrwx---`, wanted `dgrwxrwx---`); its code and test are outside this worker's allowlist.

## Verification

- `npm --prefix web ci && npm --prefix web run check && npm --prefix web test`: passed with 0 errors, 0 warnings, and 171 tests.
- `make ui`: passed.
- `make ui-check`: passed; the compressed entry is 145,358 bytes against the 204,800-byte limit.
- `make build fixtures`: passed after the final embed change.
- `make test`: failed. The favicon failures observed in that run were fixed and `TestHTTPWorkflow`, `TestFavicon`, and `TestStaticFiles` pass on rerun; `TestRecurringFilesPublish` remains the unrelated setgid failure above.
- The removal sweep found 29 deleted classic assets with no exact-path caller in Go, tests, scripts, the Makefile, workflows, or current docs. The required broad grep finds only the postponed `release/nightagent-0.2.0.zip` binary outside `.plan/` and changelog history.
- `git diff --check` and the final scope/artifact sweep passed. No browser suite or release build was run, as required.
