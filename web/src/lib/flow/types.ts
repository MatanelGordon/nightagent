export type FlowState = 'running' | 'queued' | 'waiting' | 'done' | 'failed' | 'skipped' | 'canceled';
export type EdgeState = 'done' | 'running' | 'blocked' | 'queued' | 'dependency';

export type ChainNode = {
  id: string;
  lane: string;
  order: number;
  label: string;
  state: FlowState;
  summary?: string;
  attempts?: number;
  maxAttempts?: number;
  duration?: string;
  wait?: string;
  href?: string;
  logHref?: string;
  reportHref?: string;
  selectable?: boolean;
  selected?: boolean;
  // chip: a short tag shown on the node, such as where a queued prompt came from.
  chip?: string;
  // pickLabel: the accessible name of the pick button, such as "Run after 2b retry-docs.md".
  pickLabel?: string;
};

export type ChainEdge = {
  id: string;
  source: string;
  target: string;
  state?: EdgeState;
  label?: string;
};

export type ChainLane = {
  id: string;
  label: string;
  summary?: string;
  order?: number;
};

export type PositionedNode = ChainNode & { position: { x: number; y: number } };
export type PositionedEdge = ChainEdge & { class: string; animated: boolean };
export type ChainLayout = { nodes: PositionedNode[]; edges: PositionedEdge[]; width: number; height: number };
