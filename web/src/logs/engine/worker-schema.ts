export const SCHEMA = `
create table logs (
  id integer primary key, ts integer not null, time text not null, level text not null, event text not null,
  area text not null, run text, step text, session text, schedule text, message text not null, src text,
  repeats integer not null default 0, data text not null default '{}', exact integer not null default 1,
  bytes integer, ref text not null unique, origin text, source text);
create table runs (run text primary key, schedule text, started integer, finished integer,
  paused integer, steps integer, done integer, failed integer, other integer);
create table steps (run text, step text, chain text, status text, attempts integer, waits integer,
  started integer, finished integer, harness text, branch text, report text, note text, session text,
  primary key (run, step));
create table events (name text primary key, level text, area text, meaning text, hint text, fields text);`;

export const INDEXES = `
create index if not exists logs_ts on logs(ts, id);
create index if not exists logs_event on logs(event, ts);
create index if not exists logs_level on logs(level, ts);
create index if not exists logs_step on logs(run, step, ts);
create index if not exists logs_session on logs(session, ts);`;

export const RUN_COLUMNS = ['run', 'schedule', 'started', 'finished', 'paused', 'steps', 'done', 'failed', 'other'] as const;
export const STEP_COLUMNS = ['run', 'step', 'chain', 'status', 'attempts', 'waits', 'started', 'finished', 'harness', 'branch', 'report', 'note', 'session'] as const;
export const ROW_COLUMNS = ['ts', 'time', 'level', 'event', 'area', 'run', 'step', 'session', 'schedule', 'message', 'src', 'repeats', 'data', 'exact', 'bytes', 'ref', 'origin', 'source'] as const;

// In other areas data.source means something else, such as where a removed setting was read from.
export const SOURCE_AREAS: readonly string[] = ['source', 'step', 'prompt', 'queue'];

export const CELL_CHARACTERS = 2000;
export const EXPORT_CHARACTERS = 200 * 1024 * 1024;
export const REFUSED = 'Only SELECT, WITH and EXPLAIN work here.';
export const MEMORY = /out of memory|memory access out of bounds|cannot enlarge memory|allocation failed|array buffer allocation/i;
