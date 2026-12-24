# Svelte legacy-reactivity audit

## Gates

Run from the worktree root with Node 24 on PATH and `npm_config_cache=$PWD/build/npm-cache`.

- [x] Each in-scope reactive statement and template constant has a file and line in the audit.
      CHECK: rg -n --no-heading '^\s*\$:|\{@const' web/src -g '*.svelte' -g '!web/src/logs/**' -g '!web/src/pages/step/**' | awk -F: 'NR==FNR {split($0,a,"`"); seen[a[2]]++; next} $3 !~ /^ *\/\// {n += 1; key=$1 ":" $2; if (seen[key] < (gsub(/\{@const/,"") == 2 ? 2 : 1)) {print key; bad=1}} END {exit (bad || !n)}' .plan/svelte-ui/progress/sv-reactivity.md -
      EVIDENCE: Matched the source locations for all 88 statements and three template constants.
- [x] Web dependencies install from the lockfile.
      CHECK: npm --prefix web ci
      EVIDENCE: Installed locally with Node 24.3.0. npm reported engine warnings for jsdom and w3c-xmlserializer.
- [x] The Svelte and TypeScript checks report no errors or warnings.
      CHECK: npm --prefix web run check
      EVIDENCE: 610 files, zero errors and zero warnings.
- [x] All web tests including the three Add Prompt regressions pass.
      CHECK: npm --prefix web test
      EVIDENCE: 174 tests passed.
- [x] The UI fits its budget and the service and fixtures build.
      CHECK: make ui && make ui-check && make build fixtures
      EVIDENCE: The compressed UI entry was 145821 bytes against a 204800-byte limit. All three binaries built.
- [ ] The repository test suite passes.
      CHECK: make test
      EVIDENCE: TestRecurringFilesPublish failed at recurring_files_test.go:107. All other reported Go tests had no failures. The subsequent JavaScript syntax checks passed separately.

## Candidates

The original sweep covered 57 components. Step moved to the Logs worker after the sweep. Its earlier findings are retained below for reference. The remaining 56 components contain 88 reactive statements and three template constants.

### Reactive statements and template constants

- `web/src/App.svelte:34` — safe: the store subscription is named directly.
- `web/src/App.svelte:35` — safe: `route` is named directly; `pages` is immutable.
- `web/src/App.svelte:36` — safe: `route.title` is named directly.
- `web/src/lib/flow/ChainGraph.svelte:27` — safe: all mutable input is the named `lanes` prop.
- `web/src/lib/flow/ChainNode.svelte:10` — safe: names the `data` prop.
- `web/src/lib/flow/ChainNode.svelte:12` — safe: names `data` and `node`.
- `web/src/lib/flow/ChainNode.svelte:13` — safe: names `data` and `node`.
- `web/src/lib/flow/ChainNode.svelte:14` — safe: names `selected` and `node`.
- `web/src/lib/flow/ChainNode.svelte:15` — safe: names `node`.
- `web/src/lib/flow/ChainNode.svelte:16` — safe: names `node` and `attempts`.
- `web/src/lib/flow/ChainNode.svelte:17` — safe: names `node.state`.
- `web/src/lib/flow/ChainNode.svelte:22` — safe: names `node.state`.
- `web/src/lib/flow/FlowCanvas.svelte:16` — safe: the pure helper receives `nodes`, `lanes`, and `edges` explicitly.
- `web/src/lib/flow/FlowCanvas.svelte:17` — safe: names `layout`, `selectable`, and `onselect`.
- `web/src/lib/flow/FlowCanvas.svelte:28` — safe: names `layout`; `MarkerType` is static.
- `web/src/lib/logview/LiveLogViewer.svelte:82` — safe: the restart trigger names every signature input plus `mounted` and `signature`.
- `web/src/lib/logview/LiveLogViewer.svelte:89` — safe: names `fullText` directly.
- `web/src/lib/logview/LiveLogViewer.svelte:90` — safe: names `query` and `fullText` directly.
- `web/src/lib/logview/LiveLogViewer.svelte:91` — safe: names `match` and `matches` directly.
- `web/src/lib/ui/Button.svelte:8` — safe: names the `variant` prop.
- `web/src/lib/ui/CommandPalette.svelte:15` — safe: names `items` and `query`.
- `web/src/lib/ui/CommandPalette.svelte:16` — safe: deliberate open-edge trigger names `open` and `wasOpen`; its assignments are effects.
- `web/src/lib/ui/CommandPalette.svelte:24` — safe: names `active` and `filtered`.
- `web/src/lib/ui/TimeZone.svelte:13` — safe: names `value` and `deviceZone`.
- `web/src/lib/ui/TimeZone.svelte:14` — safe: names `mode`, `same`, `deviceZone`, `value`, and `time`.
- `web/src/pages/prompts/PromptsPage.svelte:31` — safe: deliberate prop-copy trigger names `params` and `receivedParams`.
- `web/src/pages/prompts/PromptsPage.svelte:32` — safe: names `routeParams`.
- `web/src/pages/prompts/add/AddPrompt.svelte:43` — safe: names the `params` prop.
- `web/src/pages/prompts/add/AddPrompt.svelte:44` — safe: deliberate route initialization trigger passes `params` and `routeSignature` explicitly.
- `web/src/pages/prompts/add/AddPrompt.svelte:45` — safe: deliberate file initialization trigger passes `initialFile` explicitly.
- `web/src/pages/prompts/add/AddPrompt.svelte:46` — safe: names `queue`.
- `web/src/pages/prompts/add/AddPrompt.svelte:47` — safe: names `queue`.
- `web/src/pages/prompts/add/AddPrompt.svelte:48` — safe: names `waiting` and `filter`.
- `web/src/pages/prompts/add/AddPrompt.svelte:49` — safe: names `origin`, `historySteps`, `name`, and `file`.
- `web/src/pages/prompts/add/AddPrompt.svelte:50` — safe: the pure helper receives `queue` and `newChain`.
- `web/src/pages/prompts/add/AddPrompt.svelte:51` — **bug, fixed**. Upload sets the filename before awaiting the file contents. When the read finished, the hidden `origin` change left the prompt out of the graph. The node expression now passes the display name only when an origin is present.
- `web/src/pages/prompts/add/AddPrompt.svelte:52` — **bug, fixed**. A parent can be picked before choosing a file. The selection did not change when the file was chosen, so the new dependency arrow was missing. The edge expression now passes `!!origin && !newChain`.
- `web/src/pages/prompts/add/AddPrompt.svelte:53` — **bug, fixed**: `labelFor` hid mutable `entryByID`, so a refreshed queue redrew the graph but left the selected-parent submit label stale; the statement now passes `entryByID` to `labelIn`.
- `web/src/pages/prompts/add/AddPrompt.svelte:54` — safe: the block deliberately names every value read by `choiceSummary`, including `entryByID` used through `pickedLabels`/`labelFor`.
- `web/src/pages/prompts/add/AddPrompt.svelte:299` — safe: `tail` names both mutable inputs, `entryByID` and the current `chain`.
- `web/src/pages/prompts/history/HistoryDetails.svelte:20` — safe: names `detail`.
- `web/src/pages/prompts/history/HistoryDetails.svelte:21` — safe: names `unavailable` and `detail`.
- `web/src/pages/prompts/history/HistoryState.svelte:15` — safe: names the `state` prop; `states` is immutable.
- `web/src/pages/prompts/history/HistoryTab.svelte:49` — safe: names `items` and `selected`; `historyKey` is pure in its argument.
- `web/src/pages/prompts/history/HistoryTab.svelte:50` — safe: names `selectedEntries`.
- `web/src/pages/prompts/history/HistoryTab.svelte:51` — safe: names `params`; `historyKey` is pure in its argument.
- `web/src/pages/prompts/history/HistoryTab.svelte:52` — safe: deliberate route trigger names `mounted`, `routeKey`, and `loadedRoute`; `syncRoute` reads the same route represented by `routeKey`.
- `web/src/pages/prompts/history/HistoryTab.svelte:53` — safe: names `params`.
- `web/src/pages/prompts/history/HistoryTab.svelte:54` — safe: deliberate load trigger names `mounted`, `routeRun`, and `runFilter`.
- `web/src/pages/prompts/queue/QueueTab.svelte:25` — safe: names `queue`.
- `web/src/pages/prompts/queue/QueueTab.svelte:26` — safe: names `queue`.
- `web/src/pages/prompts/queue/QueueTab.svelte:29` — safe: names `queue` and `entryByID`.
- `web/src/pages/prompts/queue/QueueTab.svelte:36` — safe: names `queue`.
- `web/src/pages/prompts/waiting/WaitingTab.svelte:35` — safe: fixed form names `selected`, every editor field, and `originalContent`; `compose` is pure in its arguments.
- `web/src/pages/prompts/waiting/WaitingTab.svelte:36` — safe: names `waiting` and `filter`.
- `web/src/pages/reports/ReportsPage.svelte:21` — safe: names `runs` and `selectedRun`.
- `web/src/pages/reports/ReportsPage.svelte:22` — safe: names `run`.
- `web/src/pages/reports/ReportsPage.svelte:23` — safe: names `reports` and `selectedStep`.
- `web/src/pages/run/RunPage.svelte:94` — safe: deliberate fetcher-change trigger; route changes have their own listener.
- `web/src/pages/run/RunPage.svelte:95` — safe: pure imported helper receives `run`.
- `web/src/pages/run/RunPage.svelte:96` — safe: names `run`.
- `web/src/pages/run/RunPage.svelte:97` — safe: names `run`.
- `web/src/pages/run/RunPage.svelte:98` — safe: pure imported helper receives `run`.
- `web/src/pages/run/RunPage.svelte:99` — safe: names `removedReason`, `run`, and `failedAndSkipped`.
- `web/src/pages/run/RunPage.svelte:104` — safe: names `run`.
- `web/src/pages/run/RunPage.svelte:105` — safe: names `run`; `stepState` is pure in the event status.
- `web/src/pages/runs/RunsPage.svelte:69` — safe: deliberate fetcher-change load trigger; `fetcher` is named.
- `web/src/pages/runs/RunsPage.svelte:70` — safe: names `runs`.
- `web/src/pages/runs/RunsPage.svelte:71` — safe: names `runs`; wall-clock time does not become reactive by itself and the count refreshes when polling replaces `runs`.
- `web/src/pages/runs/RunsPage.svelte:72` — safe: names `runs` and `filter`; polling replaces `runs` for time-boundary updates.
- `web/src/pages/schedules/ScheduleEditor.svelte:43` — safe: explicitly names every field read by `snapshot()` before deriving `dirty`.
- `web/src/pages/schedules/ScheduleEditor.svelte:60` — safe but dead: `buildRule()` hides its fields, but derived `rule` is never read by markup or behavior; live callers invoke `buildRule()` at event time.
- `web/src/pages/settings/SettingsPage.svelte:41` — safe: names `section`; `sections` is immutable.
- `web/src/pages/settings/SettingsPage.svelte:198` (`value`) — safe: fixed form passes mutable `draft` explicitly to `valueIn`.
- `web/src/pages/settings/SettingsPage.svelte:198` (`locked`) — safe: names `data` and the loop `key`.
- `web/src/pages/step/StepPage.svelte:100` — safe: deliberate fetcher-change trigger; route changes have their own listener.
- `web/src/pages/step/StepPage.svelte:101` — safe: deliberate tab/step trigger; route changes reset `step` and `answerFor`, and the injected `fetcher` is stable after mount in production.
- `web/src/pages/step/StepPage.svelte:102` — safe: names `step`; `stepState` is pure in its argument.
- `web/src/pages/step/StepPage.svelte:103` — safe: names `step`.
- `web/src/pages/step/StepPage.svelte:104` — safe: names `step`; `isTerminal` is pure in its argument.
- `web/src/pages/step/StepPage.svelte:105` — safe: names `step` and `runID`; URL helpers are pure in their arguments.
- `web/src/pages/step/StepPage.svelte:106` — safe: names `step`.
- `web/src/pages/step/StepPage.svelte:107` — safe: pure imported helper receives `run`.
- `web/src/pages/step/StepPage.svelte:108` — safe: names `step`.
- `web/src/pages/tonight/TonightPage.svelte:58` — safe: deliberate fetcher-change load trigger; `fetcher` is named.
- `web/src/pages/tonight/TonightPage.svelte:59` — safe: names `status`; `isTime` is pure in its argument.
- `web/src/pages/tonight/TonightPage.svelte:60` — safe: pure imported helper receives `run`.
- `web/src/pages/tonight/TonightPage.svelte:61` — safe: names `run`.
- `web/src/pages/tonight/TonightPage.svelte:62` — safe: names `run`.
- `web/src/pages/tonight/TonightPage.svelte:63` — safe: names `run`.
- `web/src/pages/tonight/TonightPage.svelte:64` — safe: names `run`.
- `web/src/pages/viewer/ViewerPage.svelte:81` — safe: deliberate fetcher-change trigger; route changes have their own listener.
- `web/src/pages/viewer/ViewerPage.svelte:82` — safe: `ready` defaults to hidden `kind`, but the statement names `kind` in its preceding branch.
- `web/src/pages/viewer/ViewerPage.svelte:83` — safe: names `kind`, `step`, and `title`.
- `web/src/pages/viewer/ViewerPage.svelte:84` — safe: names `run`, `kind`, and `step`; URL helpers are pure.
- `web/src/pages/viewer/ViewerPage.svelte:85` — safe: `ready` defaults to hidden `kind`, but the statement names `kind` directly.
- `web/src/pages/viewer/ViewerPage.svelte:86` — safe: names `step` and `candidates`.
- `web/src/pages/viewer/ViewerPage.svelte:87` — safe: names `index` and `candidates`.
- `web/src/pages/viewer/ViewerPage.svelte:88` — safe: names `index` and `candidates`.
- `web/src/pages/viewer/ViewerPage.svelte:89` — safe: names every mutable input directly.

### Hidden-state template calls and handlers

- `web/src/lib/logview/LiveLogViewer.svelte:119,122-123,135,161` — safe: `moveMatch`, `download`, and `onScroll` read the current component bindings when the event fires; no rendered value is cached through them.
- `web/src/lib/ui/CommandPalette.svelte:61,74` — safe: `keydown` and `choose` read current bindings at event time; the rendered filtered list itself is reactive above.
- `web/src/lib/ui/Drawer.svelte:13`, `web/src/lib/ui/Sheet.svelte:13`, `web/src/lib/ui/Popover.svelte:15`, `web/src/lib/ui/TimeZone.svelte:23`, `web/src/lib/ui/Toast.svelte:13` — safe: window handlers dereference current `open`/callback props only when an event fires.
- `web/src/lib/ui/Menu.svelte:46,48,59` — safe: keyboard/toggle/choice helpers read current `items`, `open`, and `active` at event time.
- `web/src/lib/ui/Segmented.svelte:39-40`, `web/src/lib/ui/Tabs.svelte:40-41` — safe: handlers receive the row value/index and read the current options/tabs prop at event time.
- `web/src/pages/prompts/PromptsPage.svelte:99-110` — safe: callback helpers read the latest queue/waiting/route bindings when the child or click invokes them.
- `web/src/pages/prompts/add/AddPrompt.svelte:284,287,291-292,296,298-299,303` — safe. Handlers use the current file, selection and validation bindings at invocation. The stale graph and button came from lines 51–53 above.
- `web/src/pages/prompts/history/HistoryTab.svelte:177,185-187,202-206,222-223,233,240-249` — safe: search/detail/action helpers read live state only when invoked; row values are explicit closure inputs.
- `web/src/pages/prompts/queue/QueueTab.svelte:116-118,124,136,144,153,158` — safe: drop/detail/save/remove helpers execute against current bindings at event time.
- `web/src/pages/prompts/waiting/WaitingTab.svelte:138,143,163-177,185-186` — safe: navigation/edit/save/delete handlers execute against live bindings; rendered dirty state is the explicit reactive value at line 35.
- `web/src/pages/run/RunPage.svelte:113,128-137` — safe: load/action callbacks read current run/fetcher state when invoked, while their labels and disabled states name reactive inputs directly.
- `web/src/pages/runs/RunsPage.svelte:85,91,113` — safe: begin/more helpers read current state at click time.
- `web/src/pages/schedules/ScheduleEditor.svelte:211,214,223,225-241,248,253` — safe: preview/save/navigation helpers execute against current form bindings; render-time dirty state explicitly names the fields.
- `web/src/pages/schedules/SchedulePage.svelte:57,63`, `web/src/pages/schedules/SchedulesPage.svelte:52,60-62,74,89,96` — safe: load/toggle helpers read current dialog and filter state at event time.
- `web/src/pages/settings/SettingsPage.svelte:183,191,196,200-207,215-216` — safe: helpers execute against live bindings; the switch's captured `value` is now refreshed by the fixed `{@const}`.
- `web/src/pages/step/StepPage.svelte:115,123-125,135,140` — safe: action/load helpers read current route, step, and fetcher state at event time.
- `web/src/pages/tonight/TonightPage.svelte:77,79,90,92,126` — safe: action callbacks name captured row/run inputs and otherwise read live component bindings when invoked.
- `web/src/pages/viewer/ViewerPage.svelte:104-105` — safe: `viewHash` hides `runID`, but every route change clears `step`/`run` before loading candidates, forcing these expressions to redraw; explicit-view `ready` calls do not use its hidden default.
- `web/src/lib/flow/ChainGraph.svelte:34,51,58,71,80`, `web/src/lib/flow/ChainNode.svelte:44` — safe. Each pick uses the current row ID and callback. The filter explicitly names the lane and nodes.
- `web/src/pages/prompts/history/HistoryDetails.svelte:65-67` — safe. Actions pass the current detail reference to the callback.
- `web/src/pages/reports/ReportsPage.svelte:84,95,111,127,130,132` — safe. The change handler looks up the night in current runs and both URL calls pass run and step.
- `web/src/pages/viewer/ViewerPage.svelte:96,108` — safe. Retry uses the current route. Frame loading reads the event target.
- `web/src/shell/TopBar.svelte:23,28,35-36,40` — safe. Shortcuts and clicks set palette state or navigate to the supplied destination.

### File coverage with no candidates

The remaining in-scope components contain no reactive declaration, template const, or helper call with hidden mutable component state: `web/src/lib/timeline/Timeline.svelte`, `web/src/lib/ui/Chip.svelte`, `Empty.svelte`, `Field.svelte`, `Float.svelte`, `Icon.svelte`, `IconButton.svelte`, `IconSprite.svelte`, `Kv.svelte`, `Panel.svelte`, `Status.svelte`, `Table.svelte`, all three `web/src/pages/logs/*.svelte` wrappers, `web/src/pages/schedules/EditSchedulePage.svelte`, `NewSchedulePage.svelte`, all four thin `web/src/pages/viewer/{Night,Page,Raw,Report}Page.svelte` wrappers, and `web/src/shell/PhoneTabs.svelte`, `Rail.svelte`, and `Shell.svelte`.

## NOTES

- Reference fixes reviewed: `083a4eb` and `86fb24e`.
- Local Vitest evidence from `web` with `./node_modules/.bin/vitest run src/pages/prompts/PromptsPage.test.ts` and the named tests selected. Each failed before its corresponding fix and passed afterward.
  - `shows the uploaded prompt in the graph as soon as its file is read` — the list omitted `new notes.md` after the upload completed.
  - `draws the dependency arrow when the parent is picked before the file` — the loaded canvas lacked the dependency arrow marker after the file was chosen.
  - `redraws the selected parent label after a queue refresh` — with the original component restored, the button said `Schedule after 2a` after the summary had updated to `9a`.
- Outside scope, `recurring_files_test.go:107` expected a setgid directory (2770) and received 0770. `TMPDIR="$PWD/build" make test-only TESTS=TestRecurringFilesPublish` reproduced the failure. The sandbox denied `chmod 2770` on an independent empty directory. Approval for an unsandboxed retest failed. No Go files changed.
- Browser scripts left to the coordinator: `e2e-shell`, `e2e-app-runs`, `e2e-app-prepare`, `e2e-history`, `e2e-schedule`. Rebuild with `make ui && make build fixtures` first.
- Out of area, not fixed: `web/src/logs/page/LogsPage.svelte:76` derives `routeFilter` through `scopedFilter()`, which hides `window.location.hash`; navigation between two run-log hashes can retain the first run filter because `scope` stays `run`.
- Out of area, not fixed: `web/src/logs/page/Filters.svelte:40` renders `stepEntries()` while the helper hides `counts.steps` and `value.run`; updated counts can leave the step options stale when `selectedStep` is unchanged.
- Out of area, not fixed: `web/src/logs/page/Filters.svelte:44` renders `selectedEvents()` while the helper hides `value.events`; externally clearing/replacing the filter can leave event checkboxes checked.
