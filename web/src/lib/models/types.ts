export const MODEL_SECRET_MASK = '••••••••';

export type ModelField = {
  key: string;
  label: string;
  help: string;
  type: 'text' | 'url' | 'number' | 'decimal' | 'choice' | 'duration' | string;
  unit?: string;
  choices?: string[];
  default: unknown;
  secret?: boolean;
  required?: boolean;
};

export type ModelKind = { name: string; label: string; fields: ModelField[] };
export type ModelUse = { name: string; label: string };

export type Model = {
  id: string;
  kind: string;
  name: string;
  uses: string[];
  fields: Record<string, unknown>;
  builtin: boolean;
  environment: Record<string, string>;
};

export type ModelDraft = Omit<Model, 'builtin' | 'environment'> & { test_id?: string };

export type ModelList = {
  etag: string;
  saved_in: string;
  kinds: ModelKind[];
  uses: ModelUse[];
  items: Model[];
};

export type ModelMove = { use: string; from: string };
export type ModelMutation = { etag: string; item?: Model; items: Model[]; moved: ModelMove[] };
export type ModelTest = { ok: boolean; message: string; latency_ms: number; test_id?: string };
