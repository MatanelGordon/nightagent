# Gates: p2 release and offline UI rebuild

- [x] The shipped shell scripts are syntactically valid.
      CHECK: bash -n scripts/dist.sh scripts/check-dist.sh scripts/fetch-go-toolchains.sh dev.sh test.sh rebuild.sh install.sh testdata/offline-check.sh
      EVIDENCE: 2026-12-23, exit 0 in the Codespace.
- [x] The Svelte UI type-checks, its tests pass, and its entry stays within the size budget.
      CHECK: npm --prefix web run check && npm --prefix web test && make ui-check
      EVIDENCE: 2026-12-23, 0 errors/warnings, 49 tests, 31,390 compressed entry bytes.
- [x] The built UI remains embedded in a passing Go test suite.
      CHECK: make ui && make test
      EVIDENCE: 2026-12-23, full Go suite passed in 102.791s.
- [x] The release produces production and development zips under 700 MB, verifies both, and rebuilds the UI from the packaged npm cache.
      CHECK: make dist && sh scripts/check-dist.sh
      EVIDENCE: 2026-12-23, 99 MB production and 386 MB development archives; offline rebuild and smoke check passed.
- [x] The main-branch workflow stages generated `web/dist`, pushes only an automation branch, and opens a pull request authored by NightAgent.
      CHECK: grep -q 'branches: \[main\]' .github/workflows/ui-dist.yml && grep -q 'git add -f -A web/dist' .github/workflows/ui-dist.yml && grep -q 'NightAgent' .github/workflows/ui-dist.yml && grep -q 'gh pr create' .github/workflows/ui-dist.yml && ! grep -Eq 'git push( origin)? (HEAD:)?main' .github/workflows/ui-dist.yml
      EVIDENCE: 2026-12-23, static workflow policy check passed.

## NOTES

- No pages or components belong to this owner; the UI acceptance criteria are exercised through the shared phase-1 checks and packaged binary.
- The development zip is self-contained: it carries both Linux Node archives, both Go toolchains, and one npm cache populated for Linux x64 and arm64.
- The production zip carries runtime and installation files only; developer source, caches, and toolchains live only in the development zip.

## COMMITS

- test: cover production and development release archives :: scripts/check-dist.sh testdata/offline-check.sh
- feat: rebuild the UI offline from the development archive :: scripts/dist.sh scripts/fetch-go-toolchains.sh dev.sh test.sh rebuild.sh install.sh
- ci: open a pull request for generated UI assets :: .github/workflows/ui-dist.yml
- docs: record p2 release completion :: .plan/svelte-ui/progress/p2-release.md
