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
