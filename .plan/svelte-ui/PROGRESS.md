# Svelte UI rewrite progress

## Phase 1: foundation

- [x] Pin Svelte 5, Vite 8, Tailwind 4, Svelte Flow, TypeScript, Vitest and Testing Library.
- [x] Build the sketch tokens, local fonts and shared accessible UI components.
- [x] Add the hash router and base-relative JSON, NDJSON and SSE API client.
- [x] Render the responsive rail, top bar, run chip, command palette and phone tabs.
- [x] Provide an isolated placeholder page for every planned hash address.
- [x] Build `web/dist` and embed it with immutable hashed assets and no-cache HTML.
- [x] Restrict `wasm-unsafe-eval` to `assets/logs-worker.js`.
- [x] Check every route under `/` and `/night/` at 1440 px and 390 px with the real CSP.
- [x] Add Node 24 UI checks and a separate Chromium job to CI.
- [x] Add the pinned Codespace toolchain and Chromium setup.
- [ ] Split the legacy app browser suite by page group in the final phase-1 commit.

Phase 2 page and Logs work remains intentionally empty on this integration branch.
