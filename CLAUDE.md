@AGENTS.md

Heavy commands (build, test, lint, `npm ci`, browser, Docker) go through `make`, which runs one at a time on a machine. Never set or use `NIGHTAGENT_LOCK_DISABLE` and never go around the lock in another way: several sessions share these machines, and their tests at the same moment made them unusable. The full rule is in `AGENTS.md`, "Rules that never bend".
