import type { createChatLoop } from '../engine/chat-loop';
import type { LogsDB, LogsPageHooks } from '../engine';

export type ChatLoop = Pick<ReturnType<typeof createChatLoop>, 'start' | 'stop'>;

export type LookupNode = { type: 'table'; columns: string[]; rows: unknown[][]; more?: boolean } | { type: 'code'; text: string };
export type Lookup = { summary: string; sql?: string; nodes: LookupNode[] };
export type RecommendedQuery = { sql: string; problem?: string; result?: { columns: string[]; rows: unknown[][]; more: boolean; ms: number } };
export type ChatEntry = {
  question: string;
  text: string;
  lookups: Lookup[];
  recommended: RecommendedQuery[];
  shown: Set<number>;
  running: boolean;
  earlier: boolean;
  problem: string;
  settings: boolean;
  usage: string;
};

export type AskPanelProps = {
  db: LogsDB;
  page: LogsPageHooks;
  chat: ChatLoop;
  open?: boolean;
  onclose?: () => void;
  onopenrow?: (id: number) => void;
  onshowlist?: (sql: string) => void;
  onopensql?: (sql: string) => void;
};
