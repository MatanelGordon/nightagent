# A24: the ten questions against a real model (2026-12-21)

`scripts/logs-chat-check.cjs` against `qwen/qwen3.8-27b` on OpenRouter (`VLLM_URL=https://openrouter.ai/api`), one run, with the operator's key. OpenRouter has no `/tokenize`, so every count is NightAgent's estimate.

**Result: 6 of 10 planted facts found; A24 asks for 8.** Median 15,150 tokens per question (limit 30,000), at most 5 calls (limit 16), 10 to 57 s each, about 144,000 tokens in all.

None of the four misses invents anything. Each names real rows and says what it could not find:

- 1, why 02a-refactor failed: found `error_max_turns`, but did not load the session where `legacy-cart` is, and suggested loading it.
- 2, the longest step: the model thinks before it answers, and on OpenRouter that counts toward the reply's token limit. The reply was cut off twice and the question ended without an answer. A model that thinks needs more room for the reply, or thinking turned off.
- 6, problems with the model server: reported the real 401 of `model.test_failed`, but did not open the `model.called` rows with the seven 503s.
- 8, every Git error: searched only `git.command` and missed the other Git events.

The output of the run follows.

```text

1. Why did 02a-refactor fail?
  fact NOT found · 1 lookup, 3 calls, 10,168 tokens. Token counts are estimated · 28 s
  steps: Looked over 416 loaded rows | Read row 252
  answer:
    02a-refactor.md failed because the harness hit its maximum-turn limit. #252 records step.failed at 2026-12-18 19:22:05.404 after 4 attempts: err “the harness reported: error_max_turns”, exit_code 1, answer_saved false, last_lines ["error_max_turns"]. This is a limit stop, not a shown test or build failure.
    
    I could not find the exact tool call or model exchange that caused the limit; the session for 2026-12-18_1700/02a-refactor.md is not loaded.
    
    Load that session to see the agent’s work. A useful query:
  query:
    select id, time, event, step, message, data ->> 'err' err
    from logs
    where step = '02a-refactor.md'
      and event in ('session.tool_failed','session.tool_result','harness.test_failed','model.test_failed','step.retrying','step.failed')
    order by ts, id
    limit 100;

2. Which step took the longest?
  fact NOT found · 1 lookup, 3 calls, 15,141 tokens. Token counts are estimated · 44 s
  steps: Looked over 416 loaded rows | Ran SQL: 10 rows | The model gave no usable action | The model gave no usable action
  problem: The model did not give a usable action twice, so the question ended. The reply was cut off at its token limit.
  answer:
    (none)

3. How much time was lost waiting for usage limits?
  fact found · 2 lookups, 4 calls, 18,274 tokens. Token counts are estimated · 33 s
  steps: Looked over 416 loaded rows | Ran SQL: 4 rows | Ran SQL: 7 rows
  answer:
    10 minutes were lost waiting for usage limits. In run 2026-12-18_1700, step 01a-tests.md hit a 5-hour usage limit twice: #110 waited 5 minutes, from 17:00:06.911 to 17:05:06, and #126 waited 5 minutes, from 17:05:10.302 to 17:10:10. The other limit-related rows were not usage-limit waits: #279 was a schedule waiting for an active run; #259, #294, and #319 were incomplete reports; #289 was a 5 MB log limit. I could not find any other usage-limit waits in the loaded range. Sessions are not loaded, so any pause inside an agent session that did not produce a step.waiting row would not be visible here.
  query:
    select id, time, event, step, message, repeats
    from logs
    where event in ('step.waiting','schedule.waiting')
       or message like '%usage%'
       or data like '%usage%'
    order by ts, id;
  query:
    select id, time, event, step, message
    from logs
    where message like '%429%' or data like '%429%'
    order by ts, id;

4. Did the nightly run start on time?
  fact found · 1 lookup, 3 calls, 12,255 tokens. Token counts are estimated · 23 s
  steps: Looked over 416 loaded rows | Ran SQL: 11 rows
  answer:
    Yes. The 2026-12-18 nightly run started on time. The 17:00 nightly trigger fired at 17:00:03.214 #94, and run 2026-12-18_1700 started at 17:00:03.391 #95, about 0.2 seconds after the trigger and 3 seconds after the nominal 17:00 time.
    
    The earlier 2026-12-17 nightly was not on time because it was missed entirely: NightAgent was not running at 17:00 #1.
    
    I did not find a separate schedule-definition row in the selected rows, only the trigger/start/missed events.
  query:
    select id, time, event, run, schedule, message
    from logs
    where event in ('schedule.triggered','run.started','schedule.missed','schedule.skipped')
    order by ts, id;

5. Why did the schedule weekly-audit not run?
  fact found · 3 lookups, 5 calls, 16,123 tokens. Token counts are estimated · 26 s
  steps: Looked over 416 loaded rows | Ran SQL: 4 rows | Ran SQL: 4 rows | Read row 17
  answer:
    weekly-audit did not run because NightAgent could not work out its next run. At #17 2026-12-18 08:52:33, schedule.eval_failed recorded that the next_run script timed out after 2004 ms and the effect was blocked. Later attempts to save or clean up the schedule also failed: #43 save_failed with permission denied while renaming the transaction file, #59 save_unfinished because the interrupted transaction could not be removed, and #46 schedule.invalid for a separate entry named “weekly-audit copy”. I found no schedule.triggered, schedule.missed, schedule.skipped, run.started, or run.not_started row for weekly-audit in the loaded range, so there is no later successful evaluation or trigger showing it was attempted.
    
    I could not find a successful save, a later evaluation, or the intended trigger time.
  query:
    select id,time,event,schedule,message
    from logs
    where schedule = 'weekly-audit'
      and event in ('schedule.triggered','schedule.missed','schedule.skipped','schedule.evaluated','schedule.suspended','schedule.resumed','schedule.unavailable')
    order by ts,id;
  query:
    select id,time,event,run,message
    from logs
    where schedule = 'weekly-audit'
      and event in ('run.started','run.not_started','run.nothing_to_start','run.finished')
    order by ts,id;
  query:
    select id,time,event,schedule,message
    from logs
    where event like 'schedule.%'
    order by ts,id
    limit 100;

6. Were there problems with the model server?
  fact NOT found · 2 lookups, 4 calls, 15,158 tokens. Token counts are estimated · 34 s
  steps: Looked over 416 loaded rows | Ran SQL: 6 rows | Ran SQL: 3 rows
  answer:
    Yes—there was one model-server problem in the range. #10 at 2026-12-18 08:44:03.118, model.test_failed, shows: “The test of the model qwen3-coder-30b failed: model endpoint /v1/chat/completions returned HTTP 401: Invalid token.” That is a model-server/authentication failure.
    
    I found no other model-server problems. The counts show 24 model.called rows, all debug, and only 1 model.test_failed. #64 server.problem is a web-server internal error, “superfluous response.WriteHeader call”, not a model-server problem. #38 request.failed is a file permission error for GET /api/prompts/01c-lint.md, not a model-server request.
    
    I could not confirm whether the 24 model.called rows succeeded or had hidden errors because I did not read their full data/messages, and no sessions are loaded. To look further:
  query:
    select id, time, event, level, area, message, data ->> 'err' err
    from logs
    where event = 'model.called'
    order by ts, id
    limit 50;
  query:
    select id, time, event, level, area, message
    from logs
    where event like 'model.%' or area = 'model'
    order by ts, id
    limit 50;

7. What did the agent change in 01a-tests?
  fact found · 2 lookups, 5 calls, 19,265 tokens. Token counts are estimated · 30 s
  steps: Looked over 416 loaded rows | Added the session of 01a-tests: 30 rows | Scanned 30 rows
  answer:
    In 01a-tests, the agent changed two files: it modified src/cart.js to fix rounding/float-cents behavior and created src/cart.test.js with eight total() test cases.
    
    It first ran npm test and saw 6 passed #434 #435, then noted missing tests and float cents #436. It modified src/cart.js #437 #438 and created src/cart.test.js #439 #440. It reran npm test and got 14 passed #441 #442, then committed both files with the message “test: cover cart totals and fix rounding”, showing 2 files changed, 61 insertions, 2 deletions #443 #444. It reported issue 0412 fixed #445 and finished #446.
    
    Earlier attempts failed due to usage limits #419 #425; attempt 3 read cart.js #430 #431 and listed src #432 #433.
    
    I could not find the exact code diff or full test-file contents from these rows; the logs show the tool results, test counts, and commit summary, not the full patch text.
  query:
    select id, time, event, message
    from logs
    where run = '2026-12-18_1700'
      and step = '01a-tests.md'
      and event in ('session.tool_result', 'session.said')
    order by ts, id;

8. Show me every Git error.
  fact NOT found · 1 lookup, 3 calls, 9,326 tokens. Token counts are estimated · 31 s
  steps: Looked over 446 loaded rows | Ran SQL: 1 row
  answer:
    No Git errors in the range.
    
    I checked all git.command logs from 2026-12-18 08:00 to 2026-12-19 08:00 Asia/Jerusalem: there were 25 rows, and all were debug. None were error or warn, so there are no Git error rows to show.
    
    I could not find any Git error row. If you want to re-check, or catch Git-related failures recorded under other events, use:
  query:
    select id, time, level, event, step, message
    from logs
    where event = 'git.command'
      and level in ('error','warn')
    order by ts, id;
  query:
    select id, time, level, event, step, message
    from logs
    where level in ('error','warn')
      and (message like '%git%' or data like '%git%' or src like '%git%')
    order by ts, id
    limit 50;

9. How many tokens did the reports use?
  fact found · 2 lookups, 5 calls, 21,100 tokens. Token counts are estimated · 57 s
  steps: Looked over 446 loaded rows | Ran SQL: 4 rows | Ran SQL: 4 rows | The model gave no usable action
  answer:
    The reports used 48,210 tokens in total: 41,292 prompt tokens and 6,918 completion tokens. This total comes from the 16 report.ready rows in the range. The other report events — 7 report.failed, 3 report.incomplete, and 1 report.requeued — did not carry token counts, so they add 0 to the total.
    
    I could not name the individual report.ready rows as [#id] because the aggregate query returned only event-level sums, not row ids. I also could not find token usage for failed, incomplete, or requeued reports; their data did not include prompt_tokens, completion_tokens, or total_tokens.
    
    To see the rows that make up the total, run:
  query:
    select id, time,
           coalesce(cast(data ->> 'prompt_tokens' as integer), 0) prompt,
           coalesce(cast(data ->> 'completion_tokens' as integer), 0) completion,
           coalesce(cast(data ->> 'total_tokens' as integer),
                    coalesce(cast(data ->> 'prompt_tokens' as integer), 0) +
                    coalesce(cast(data ->> 'completion_tokens' as integer), 0)) total
    from logs
    where event = 'report.ready'
    order by ts, id;

10. Did anyone fail to log in?
  fact found · 1 lookup, 3 calls, 7,024 tokens. Token counts are estimated · 10 s
  steps: Looked over 446 loaded rows | Ran SQL: 0 rows
  answer:
    No failed logins are shown in the loaded range.
    
    I checked the logs for event = 'login.refused' between 2026-12-18 08:00 and 2026-12-19 08:00 Asia/Jerusalem and found 0 rows. So no row such as [#id] indicates that someone failed to log in.
    
    I could not find any failed-login record in the available logs.
    
    If you want to look for related authentication problems that may not use login.refused, try:
  query:
    select id, time, level, event, message
    from logs
    where event = 'login.refused'
    order by ts, id;
  query:
    select id, time, level, event, message
    from logs
    where level in ('error','warn')
      and (
        lower(message) like '%login%'
        or lower(message) like '%auth%'
        or lower(message) like '%credential%'
        or lower(message) like '%token%'
      )
    order by ts, id
    limit 50;

Facts found: 6 of 10 (A24 needs 8, and none invented: read the answers).
Median tokens: 15,149.5 (at most 30,000). Most calls of one question: 5.
```
