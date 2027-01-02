// moved: the step made no attempt before the working hours closed and went on in the chain.
export type FlowState = 'running' | 'queued' | 'waiting' | 'done' | 'failed' | 'skipped' | 'moved' | 'canceled';
// WaitsFor says what a step that cannot start or go on waits for (docs/API.md).
export type WaitsFor = 'lane' | 'folder' | 'project';
// StepBehind is the step that holds the folder of a step that waits for its project. label is its number and the letter
// of its chain, and project the name of its own project.
export type StepBehind = { run: string; step: string; label: string; project: string };
export type EdgeState = 'done' | 'running' | 'blocked' | 'queued' | 'dependency';

export type ChainNode = {
  id: string;
  lane: string;
  order: number;
  // row: its line in the graph, where that is not the place of its lane. Lanes then only group the lists.
  row?: number;
  label: string;
  state: FlowState;
  summary?: string;
  answerPreview?: string;
  reportState?: string;
  // standing: where it stands, in words, such as "Next" or "After 2b tests.md". Shown in place of what it waits for.
  standing?: string;
  // help: hover text that explains the standing.
  help?: string;
  // opens: its name opens it on this page (onopen), for a prompt that has no page of its own.
  opens?: boolean;
  attempts?: number;
  maxAttempts?: number;
  duration?: string;
  wait?: string;
  href?: string;
  // answerHref: set only for a step that has an answer; a step that has not finished has none.
  answerHref?: string;
  logHref?: string;
  reportHref?: string;
  selectable?: boolean;
  selected?: boolean;
  // chip: a short tag shown on the node, such as where a prompt came from.
  chip?: string;
  // pickLabel: the accessible name of the pick button, such as "Run after 2b retry-docs.md".
  pickLabel?: string;
  // requiresSuccess: it runs only if the step before it succeeded. canToggle: that can be changed here, as for a
  // prompt of the queue that waits for something.
  requiresSuccess?: boolean;
  canToggle?: boolean;
};

export type ChainEdge = {
  id: string;
  source: string;
  target: string;
  state?: EdgeState;
  label?: string;
  // requires: the target runs only if the source succeeded, which is drawn as the thick arrow with a check mark.
  requires?: boolean;
  // reason: why the target was skipped or is held, in words, such as "Skipped: the previous step failed".
  reason?: string;
};

export type ChainLane = {
  id: string;
  label: string;
  summary?: string;
  order?: number;
};

export type PositionedNode = ChainNode & { position: { x: number; y: number } };
// name: what the arrow says to a screen reader. path, labelX and labelY: the way it takes (routes.ts).
export type PositionedEdge = ChainEdge & { class: string; animated: boolean; name: string; path: string; labelX: number; labelY: number };
export type ChainLayout = { nodes: PositionedNode[]; edges: PositionedEdge[]; width: number; height: number };
