# p2-report

- [x] Replace the standalone report with the dark document design from the sketch.
- [x] Preserve every existing summary, timeline, step-detail, link, model-usage and cost field.
- [x] Keep all CSS and the Inter font inline, with no script or automatically loaded outside resource.
- [x] Keep report links compatible with the app viewer and expose the existing step-detail and optional diff URLs.
- [x] Add focused Go template coverage for escaping, offline assets, responsive CSS and every rendered field.
- [x] Render the existing fake-model report fixture and inspect it in Chromium at 1440 px and 390 px.
- [x] Verify the rendered report under `/night/` with the real framed CSP, no external requests and no horizontal overflow.

## NOTES

- The report remains a Go `html/template`, not a Svelte component, so Vitest loading/error tests do not apply. Its empty optional sections and missing timeline retain server-rendered fallbacks.
- The summary schema has no structured Changes, Tests or Problems data. The sketch's band, precise metadata, amber rule, 68-character reading measure and margin-label hierarchy are applied to the existing Decisions, Follow-up and Notes without changing report generation.
- `shots/report-1440.png`: a centered 1000 px document with the gridded header band, compact status metadata, amber rule and quiet margin-labelled sections.
- `shots/report-390.png`: the same hierarchy becomes one column with 16 px gutters and 44 px link targets; Chromium measured 390 px content width with no sideways scroll.
- There is no p2-report-owned browser-suite file in the file map. The focused Playwright check used the real NightAgent service at `/night/responses/fixture/report.html`; the existing Go viewer/CSP and full-suite assertions remain unchanged.
