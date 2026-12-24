# Review: the Svelte + Tailwind UI

The full plan for whoever builds it: [plan.md](plan.md). The design: the sketch (artifact "NightAgent UI redesign"), every page at desktop and phone width.

## What changes

The whole web UI is rewritten in Svelte 5 with Tailwind v4, in the sketch's design: one rail, a top bar with the live run, tables, a flow graph of the chains and timelines instead of card grids. Vite builds static files that the Go binary embeds, so the app stays fully offline. Every page, address, keyboard path and API call survives.

![How it is built, shipped and served](diagrams/architecture.svg)

## Already decided

- **Plain Svelte, our own router, not SvelteKit** (its inline script and `#/` addresses break report links). A probe under your CSP passed.
- **Monaco and sql.js from npm,** with no CSP loosening.
- **Dark only** (your call).
- **No built UI in branches.** CI builds `web/dist` on every merge to `main` and commits it there (your call).
- **Two offline zips** (your call): production, about 140 MB; development, about 350 MB, which also rebuilds the UI.
- **The base:** one branch with #5–#8 (your call).
- **Chains as a flow graph** (your call): Svelte Flow, React Flow's Svelte sibling, read-only, medium blocks, state on the edges; top to bottom on a phone; a List switch keeps the plain list.
- **Time zones out of sight** (your call): your device's zone, no zone names, a clock popover where needed.
- **Whole machine, not one repo** (your call): no repository, worktree or push settings; Branch name fills `{branch}` in prompts. Go changes first, in their own PR.
- **Docker over SSH** (your call): its own PR, a slim image.
- **The browser tests** keep their footholds (roles, labels, `data-*`), so they adapt, not restart.

## Needs your call

- **Q1:** your `main` ruleset refuses pushes of untested commits, so the bot's `web/dist` commit may be refused. Allow GitHub Actions to bypass it, or have the bot open a pull request? *Recommend the bypass; default: a pull request.*
- **Q2:** run the browser suites on GitHub instead of on your Mac, which avoids Chromium on your machine? *Recommend GitHub; default: GitHub.*
- **Q3:** is about 350 MB acceptable for the development zip? *Default: yes.*

## How it gets built

![Phases](diagrams/phases.svg)

- **Foundation first:** one worker builds tokens, components, shell, router, Go serving and CI.
- **Then up to five workers in parallel,** each on its own pages, then the two Logs parts.
- **Then** two review rounds, one reviewer from another company, and one pull request.

## Risks

- Tests that select by CSS class break; those selectors get rewritten.
- A behaviour of today's UI could be lost; each worker ticks off the plan's list.
- Building the UI needs Node 24 (your Mac has 18); CI and the dev zip carry it.

## How we will know it worked

- Every page matches the sketch at 1440 and 390 px.
- All browser suites pass.
- No CSP violation and no outside request under `/night/`.
- Both zips install, run and, for the dev zip, rebuild in the Linux VM with the network cut off.
- A merge to `main` produces `web/dist` by itself.
