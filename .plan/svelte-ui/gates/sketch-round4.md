# Gates: sketch round 4 (owner's screenshots 11–16, machine-wide settings)

- [ ] The rail lists its pages with no group labels
      CHECK: ! grep -l -E 'desk:block">(Operate|Prepare|Read)</p>' sketch/*.html
- [ ] Ask offers Clear, not New chat
      CHECK: grep -q '>Clear<' sketch/logs-ask.html && ! grep -q 'New chat' sketch/logs-ask.html
- [ ] Run tabs, the Step header on a phone, Logs filter alignment and the floating save bar behave
      CHECK: node checks/round4.cjs
- [ ] Settings carries no repository, worktree or push setting, and no Chains & Git section
      CHECK: ! grep -n -i -E 'worktree|Repository|git push|Git program|Chains &amp; Git' sketch/settings.html
- [ ] Prompts no longer offer a per-prompt repository
      CHECK: ! grep -n -i -E '\brepo\b|repository' sketch/prompts.html
- [ ] Settings sections still each show their own panel on desktop and phone
      CHECK: node checks/settings.cjs
- [ ] No time zone outside a clock popover
      CHECK: python3 -I checks/tz.py sketch
- [ ] Every page renders with no script error and no sideways scroll at 1440 and 390 px
      CHECK: node checks/pages.cjs
- [ ] The plan records the machine-wide decision and the Docker work
      CHECK: grep -q 'D11' plan.md && grep -q 'D12' plan.md
