# p2-run-flow

- [x] Tonight page
- [x] Runs page
- [x] Run page
- [x] Step page
- [x] Viewer pages
- [x] Generic flow graph and List view
- [x] Live log viewer
- [x] Timeline
- [x] Unit and component tests
- [x] Run-flow browser suite
- [x] Codespace acceptance checks

## NOTES

- The graph is generic: nodes, edges, lanes, state, selection and layout are page-independent. Its Svelte Flow canvas remains lazy; phone and List views use semantic ordered lists.
- Run state is derived from step state because the API has no run-state field. Whole-run cancel fans out to non-terminal steps because the API has no run-cancel endpoint.
- Deep routes read status first, fall back to the run-detail endpoint for older runs, and avoid an impossible detail request when an empty service has no runs.
- The viewer polls only while visible, reloads reports only when their version changes, and adopts same-origin document links into hash routes.
- History's “Run again” menus are intentionally absent per this worker brief; existing direct Retry and `/rerun` behavior remains.
- The prior browser script's Logs internals and Reports-list assertions moved to their page owners' suites. This suite retains every run-flow counterpart: polling under a stalled request, focus and scroll continuity, SSE tail de-duplication, legacy commits/diff, in-app viewers, CSP/base-path isolation and 1440/390 overflow checks.
