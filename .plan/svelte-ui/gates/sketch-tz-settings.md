# Gates: settings sections, time zones, Ask launcher (design sketch)

- [x] No page shows a time zone outside a clock popover or a differing-zone suffix
      CHECK: python3 -I checks/tz.py sketch
      EVIDENCE: 2026-12-22, gate-check.sh run, 8 of 8 passed
- [x] The top bar of every page carries no time zone
      CHECK: ! grep -l 'desk:inline">Asia/Jerusalem' sketch/*.html
      EVIDENCE: 2026-12-22, gate-check.sh run, 8 of 8 passed
- [x] Schedule editor, Settings and the three Logs pages each offer the clock popover
      CHECK: for f in schedule-edit settings logs logs-sql logs-ask; do grep -q 'data-tz' sketch/$f.html || { echo "no clock popover in $f"; exit 1; }; done
      EVIDENCE: 2026-12-22, gate-check.sh run, 8 of 8 passed
- [x] Settings has every section, each with its own panel and real controls, on desktop and phone
      CHECK: node checks/settings.cjs
      EVIDENCE: 2026-12-22, gate-check.sh run, 8 of 8 passed
- [x] Every page renders with no script error and no sideways scroll at 1440 and 390 px
      CHECK: node checks/pages.cjs
      EVIDENCE: 2026-12-22, gate-check.sh run, 8 of 8 passed
- [x] The Ask launcher no longer floats over the Logs list
      CHECK: ! grep -n 'href="logs-ask.html" class="fixed' sketch/logs.html sketch/logs-sql.html
      EVIDENCE: 2026-12-22, gate-check.sh run, 8 of 8 passed
- [x] The gallery's width labels sit outside the frames, so they cover nothing
      CHECK: ! grep -q '<span class="tag">' sketch/index.html
      EVIDENCE: 2026-12-22, gate-check.sh run, 8 of 8 passed
- [x] The time-zone rule is written into the design brief and the plan
      CHECK: grep -q 'Time zones stay out of sight' sketch/DESIGN.md && grep -q 'D10' plan.md
      EVIDENCE: 2026-12-22, gate-check.sh run, 8 of 8 passed
