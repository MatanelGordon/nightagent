# Gates: pull request 15 review round 2, core

- [ ] Palette and compact-shell navigation cannot discard a dirty editor without confirmation (R2.23)
      CHECK: flock /tmp/nightagent-heavy.lock npm --prefix web test -- --run --coverage.enabled=false src/shell/Shell.test.ts
- [ ] A fulfilled unhealthy status response renders the service offline (R2.31)
      CHECK: flock /tmp/nightagent-heavy.lock npm --prefix web test -- --run --coverage.enabled=false src/shell/Shell.test.ts
- [ ] Status polling never permits an older completion to replace newer state (R2.32)
      CHECK: flock /tmp/nightagent-heavy.lock npm --prefix web test -- --run --coverage.enabled=false src/shell/Shell.test.ts
- [ ] The active-run chip selects the oldest unfinished run (R2.33)
      CHECK: flock /tmp/nightagent-heavy.lock npm --prefix web test -- --run --coverage.enabled=false src/shell/Shell.test.ts
- [ ] Shell E2E deadlines are configurable, CI-appropriate, and diagnose timeouts (R2.34)
      CHECK: node --test scripts/e2e-shell.test.cjs && node --check scripts/e2e-shell.cjs && node --check scripts/e2e-shell-support.cjs
- [ ] The automated test path verifies all six browser entry points remain in `make e2e` (R2.35)
      CHECK: flock /tmp/nightagent-heavy.lock make test-e2e-target
- [ ] Contributor documentation says pull-request CI runs browser tests (R2.36)
      CHECK: rg -n 'pull request|browser|docker-e2e' README.md
- [ ] The operations smoke-test instructions name the development archive that contains the script (R2.37)
      CHECK: rg -n -- '-dev\.zip|offline-check\.sh' docs/OPERATIONS.md
- [ ] Type checks and all touched core Vitest files pass
      CHECK: flock /tmp/nightagent-heavy.lock npm --prefix web run check

