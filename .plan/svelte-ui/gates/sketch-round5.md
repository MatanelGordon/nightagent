# Gates: Logs sources and the Session column (owner, 2026-12-22)

- [ ] Logs offer two sources, System and Agent, and a Session column that system rows leave empty
      CHECK: node checks/round5.cjs
- [ ] Nothing picks single sessions any more
      CHECK: ! grep -n -i -E 'All sessions in the range|NightAgent <span class="text-faint">\+ [0-9]|single steps' sketch/logs.html sketch/logs-sql.html sketch/logs-ask.html
- [ ] A row's details can narrow the list to its session
      CHECK: grep -q 'Only this session' sketch/logs.html
- [ ] The SQL view shows the session column in use
      CHECK: grep -q -E 'session' sketch/logs-sql.html && grep -q -E '>session<' sketch/logs-sql.html
- [ ] Earlier rounds still hold
      CHECK: node checks/round4.cjs && python3 -I checks/tz.py sketch && node checks/pages.cjs
- [ ] The plan records the change
      CHECK: grep -q 'D13' plan.md
