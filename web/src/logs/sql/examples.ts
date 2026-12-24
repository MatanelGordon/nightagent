export type SQLExample = { title: string; sql: string };

export const SQL_EXAMPLES: SQLExample[] = [
  { title: 'Errors and warnings, newest first', sql: "select id, time, level, event, step, message\nfrom logs\nwhere level in ('error', 'warn')\norder by ts desc, id desc" },
  { title: 'How often each event happened', sql: 'select event, level, count(*) as n, min(time) as first, max(time) as last\nfrom logs\ngroup by event\norder by n desc' },
  { title: 'The slowest steps', sql: 'select run, step, status, attempts,\n  round((coalesce(finished, (select max(ts) from logs)) - started) / 60000.0, 1) as minutes\nfrom steps\nwhere started > 0\norder by minutes desc\nlimit 20' },
  { title: 'Every failed command of the agents', sql: "select id, time, step, data ->> 'tool' as tool, data ->> 'input' as command,\n  data ->> 'exit_code' as exit_code, message\nfrom logs\nwhere event = 'session.tool_failed'\norder by ts, id" },
  { title: 'Time lost waiting for usage limits', sql: "select run, step, count(*) as waits,\n  round(sum(unixepoch(data ->> 'retry_at', 'subsec') - ts / 1000.0) / 60, 1) as minutes\nfrom logs\nwhere event = 'step.waiting'\ngroup by run, step\norder by minutes desc" },
  { title: 'Tokens used by reports per day', sql: "select substr(time, 1, 10) as day, count(*) as reports,\n  sum(data ->> 'prompt_tokens') as prompt_tokens,\n  sum(data ->> 'completion_tokens') as completion_tokens,\n  sum(coalesce(data ->> 'prompt_tokens', 0) + coalesce(data ->> 'completion_tokens', 0)) as tokens\nfrom logs\nwhere event = 'report.ready'\ngroup by day\norder by day" },
  { title: 'Late or skipped schedules', sql: "select id, time, event, schedule, data ->> 'due_at' as due_at, data ->> 'late_s' as late_s, message\nfrom logs\nwhere event in ('schedule.skipped', 'schedule.missed', 'schedule.waiting')\n   or event = 'schedule.triggered' and data ->> 'late_s' >= 60\norder by ts, id" },
  { title: 'Script evaluations and how long they took', sql: "select id, time, schedule, event, data ->> 'duration_ms' as duration_ms,\n  data ->> 'for' as purpose, data ->> 'code' as code\nfrom logs\nwhere event in ('schedule.evaluated', 'schedule.eval_failed')\norder by ts, id" },
  { title: 'What each agent session did', sql: "select session, min(step) as step, count(*) as rows, min(time) as first, max(time) as last,\n  sum(level = 'error') as errors\nfrom logs\nwhere session is not null\ngroup by session\norder by min(ts)" }
];

export const DEFAULT_SQL = SQL_EXAMPLES[0].sql;
export const RECENT_KEY = 'nightagent.logs.recent';
export const RECENT_MAX = 20;

export function recentQueries(storage: Pick<Storage, 'getItem'> = localStorage): string[] {
  try {
    const value = JSON.parse(storage.getItem(RECENT_KEY) || '[]');
    return Array.isArray(value) ? value.filter((item): item is string => typeof item === 'string').slice(0, RECENT_MAX) : [];
  } catch {
    return [];
  }
}

export function rememberQuery(sql: string, storage: Pick<Storage, 'getItem' | 'setItem'> = localStorage): void {
  const text = sql.trim();
  if (!text) return;
  try { storage.setItem(RECENT_KEY, JSON.stringify([text, ...recentQueries(storage).filter(item => item !== text)].slice(0, RECENT_MAX))); }
  catch { /* A private browser may decline storage; Recent simply stays empty. */ }
}
