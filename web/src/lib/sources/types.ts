export const SOURCE_SECRET_MASK = '••••••••';

export type SourceHealth = 'off' | 'unknown' | 'ok' | 'slow' | 'down';

export type SourceCheck = {
  name: 'reach' | 'sign_in' | 'list' | 'write' | 'outputs' | string;
  ok: boolean;
  detail?: string;
  latency_ms: number;
};

export type SourceTest = {
  ok: boolean;
  checks: SourceCheck[];
  warnings: string[];
  test_id?: string;
};

export type SourceField = {
  key: string;
  label: string;
  help: string;
  type: 'string' | 'duration' | 'boolean' | 'number' | string;
  choices?: string[];
  default: unknown;
  secret?: boolean;
  required?: boolean;
};

export type SourceKind = {
  name: string;
  label: string;
  fields: SourceField[];
};

export type SourceStart = {
  at: string;
  trigger: string;
  taken: number;
  held: number;
  skipped?: string;
  error?: string;
};

// SourcePoolClass is one class of connections of an SFTP source; SourcePool is all three, as the service counts them.
export type SourcePoolClass = {
  size: number;
  in_use: number;
  idle: number;
  reconnecting: number;
  waiting: number;
  limited_to?: number;
  last_error?: string;
  last_error_at?: string;
  retry_at?: string;
};

export type SourcePool = {
  state: 'idle' | 'ok' | 'limited' | 'down' | string;
  read: SourcePoolClass;
  write: SourcePoolClass;
  health: SourcePoolClass;
};

export type SourceStatus = {
  health: SourceHealth;
  last_read_at?: string;
  last_read_ms?: number;
  last_error_at?: string;
  last_error?: string;
  last_start?: SourceStart;
  publishing: number;
  copies_waiting: number;
  // Optional: an older service does not send it. Copies that NightAgent gave up on.
  copies_failed?: number;
  publish_error?: string;
  publish_error_at?: string;
  waiting?: number;
  listed_at?: string;
  pool?: SourcePool;
};

export type Source = {
  id: string;
  kind: string;
  name: string;
  enabled: boolean;
  priority: number;
  schedule_by_name: boolean;
  snapshot: string;
  read_only: boolean;
  timeout: string;
  fields: Record<string, unknown>;
  builtin: boolean;
  environment: Record<string, string>;
  status: SourceStatus;
};

export type SourceDraft = Omit<Source, 'builtin' | 'environment' | 'status' | 'priority'> & {
  priority?: number;
  test_id?: string;
};

export type SourceList = {
  etag: string;
  saved_in: string;
  kinds: SourceKind[];
  items: Source[];
};

export type SourceMutation = { etag: string; item?: Source; items?: Source[] };

export type Publish = {
  state: 'queued' | 'publishing' | 'done' | 'skipped' | 'failed';
  next?: string;
  tries: number;
  error?: string;
  at?: string;
  // The first failure of the current row of failures; a copy that gave up has state 'failed'.
  first_failed?: string;
};

export type RemoveSourceChoice = {
  queued: 'keep' | 'drop';
  queue_revision: string;
};
