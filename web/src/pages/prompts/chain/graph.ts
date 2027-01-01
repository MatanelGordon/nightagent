// The chain as one graph: what finished last, what runs, what is ahead, and the next runs of the recurring
// prompts. It only arranges what NightAgent said; the words about when come from lib/runs/hours.
import { depths } from '../../../lib/flow/depth';
import { skipReason } from '../../../lib/flow/requires';
import { flowStates } from '../../../lib/flow/states';
import type { ChainEdge, ChainLane, ChainNode } from '../../../lib/flow/types';
import { nightly, plural } from '../../../lib/format';
import { stepKey, type QueueState, type StepRef } from '../../../lib/queue';
import { standing, stepStanding, type NextRun } from '../../../lib/runs/hours';
import type { Source } from '../../../lib/sources';
import { isTerminal, isTime, runState, type Run } from '../../../lib/timeline/run-data';
import { graphForRun } from '../../run/graph';
import type { ScheduleSummary } from '../../schedules/api';
import { originChip } from './origin';

// focus: the steps the view takes in at first. anchor: what they belong to, so that the view moves only when that
// changes.
export type ChainView = { nodes: ChainNode[]; edges: ChainEdge[]; lanes: ChainLane[]; focus: string[]; anchor: string };
type Part = { lane: ChainLane; nodes: ChainNode[]; edges: ChainEdge[] };

// What the view takes in around the steps at the front: the column before them, the two after them, and four
// lines from their top one down. More than that would be too small to read.
const VIEW = { before: 1, after: 2, lines: 4 };

function inView(all: ChainNode[], front: ChainNode[]): ChainNode[] {
  if (!front.length) return [];
  const column = Math.min(...front.map((node) => node.order));
  const line = Math.min(...front.map((node) => node.row ?? 0));
  return all.filter((node) => node.order >= column - VIEW.before && node.order <= column + VIEW.after
    && (node.row ?? 0) >= line && (node.row ?? 0) < line + VIEW.lines);
}

// shownRuns are the run that finished last and, after it, every run that has not finished, the oldest first.
export function shownRuns(runs: Run[]): Run[] {
  const last = runs.find((run) => isTime(run.finished));
  return [...(last ? [last] : []), ...runs.filter((run) => !isTime(run.finished)).reverse()];
}

function runPart(run: Run, next: NextRun, now?: number): Part {
  const graph = graphForRun(run);
  const id = (step: string) => stepKey({ run: run.id, step });
  const rows = new Map(graph.lanes.map((lane, row) => [lane.id, row]));
  const finished = run.steps.filter((step) => isTerminal(step.status)).length;
  const lane = `run:${run.id}`;
  const failed = new Set(run.steps.filter((step) => step.status === 'failed').map((step) => step.name));
  return {
    lane: {
      id: lane, label: isTime(run.finished) ? 'Finished' : run.paused ? 'Paused' : flowStates[runState(run)].word,
      summary: `${run.id} · ${finished} of ${plural(run.steps.length, 'step')} finished`
    },
    nodes: graph.nodes.map((node, index) => {
      // A failed step is over for a step that does not need its success, as NightAgent's own reason leaves it out.
      const over = (edge: ChainEdge) => edge.state === 'done' || !edge.requires && failed.has(edge.source);
      const waitsFor = graph.edges.filter((edge) => edge.target === node.id && !over(edge)).map((edge) => edge.source);
      const step = run.steps[index];
      const reportState = !isTerminal(step.status) ? undefined
        : step.report === 'ready' ? 'Report ready'
        : step.report === 'generating' ? 'Writing report…'
        : step.report === 'queued' || !step.report && ['done', 'failed'].includes(step.status) && !step.options?.skip_report
          ? isTime(step.report_next) ? 'Report failed · retrying' : 'Writing report…'
          : 'No report';
      return {
        ...node, reportState, id: id(node.id), lane, row: rows.get(node.lane) ?? 0,
        standing: stepStanding(run.steps[index], { after: waitsFor, paused: run.paused }, next, now)
      };
    }),
    edges: [
      ...graph.edges.map((edge) => ({ ...edge, id: id(edge.id), source: id(edge.source), target: id(edge.target) })),
      // What a step waited for in an earlier run, while it was a prompt of the chain.
      ...run.steps.flatMap((step) => (step.after_steps ?? []).map((earlier) => link(stepKey(earlier), id(step.name), waitsForSeveral(step), step.requires_success ?? true)))
    ]
  };
}

function aheadPart(queue: QueueState, sources: Source[], next: NextRun, now?: number): Part {
  const entries = new Map(queue.entries.map((entry) => [entry.id, entry]));
  // A prompt stands one column right of the last one it waits for, and always right of the one before it on its line.
  const before = new Map(queue.chains.flatMap((chain) => chain.entries.slice(1).map((id, index) => [id, chain.entries[index]] as const)));
  const columns = depths(queue.entries.map((entry) => entry.id), (id) => [...(entries.get(id)?.after ?? []), ...(before.has(id) ? [before.get(id)!] : [])]);
  return {
    lane: { id: 'ahead', label: 'Ahead', summary: plural(queue.entries.length, 'prompt') },
    nodes: queue.chains.flatMap((chain, row) => chain.entries.flatMap((id): ChainNode[] => {
      const entry = entries.get(id);
      return entry ? [{
        id, lane: 'ahead', row, order: columns.get(id) ?? 0, label: `${entry.label} ${entry.name}`, state: entry.when?.code === 'blocked' ? 'failed' : 'queued',
        summary: entry.title || undefined, standing: standing(entry.when, next, now), chip: originChip(entry, sources), opens: true,
        ...(waitsForAny(entry) ? { canToggle: true, requiresSuccess: !!entry.requires_success } : {})
      }] : [];
    })),
    edges: queue.entries.flatMap((entry) => [
      ...(entry.after ?? []).map((parent) => link(parent, entry.id, waitsForSeveral(entry), !!entry.requires_success)),
      ...(entry.after_steps ?? []).map((step) => link(
        stepKey(step), entry.id, waitsForSeveral(entry), !!entry.requires_success,
        entry.when?.step && stepKey(entry.when.step) === stepKey(step) ? skipReason(entry.when.reason) : undefined
      ))
    ])
  };
}

const waitsForSeveral = (item: { after?: string[]; after_steps?: StepRef[] }) => (item.after?.length ?? 0) + (item.after_steps?.length ?? 0) > 1;
const waitsForAny = (item: { after?: string[]; after_steps?: StepRef[] }) => (item.after?.length ?? 0) + (item.after_steps?.length ?? 0) > 0;
// requires: the target runs only if the source succeeded. reason: why the target is held by the source, in words.
const link = (source: string, target: string, several: boolean, requires = false, reason?: string): ChainEdge => ({
  id: `${source}-${target}`, source, target, state: reason ? 'blocked' : several ? 'dependency' : 'queued',
  ...(requires ? { requires } : {}), ...(reason ? { reason, label: reason } : {})
});

function recurringPart(schedules: ScheduleSummary[], next: NextRun): Part {
  const coming = schedules.filter((schedule) => schedule.enabled && isTime(schedule.next_at))
    .sort((a, b) => Date.parse(a.next_at!) - Date.parse(b.next_at!));
  return {
    lane: { id: 'recurring', label: 'Schedules', summary: plural(coming.length, 'prompt') },
    nodes: coming.map((schedule, order): ChainNode => ({
      id: `schedule:${schedule.id}`, lane: 'recurring', row: 0, order, label: schedule.name || schedule.id, state: 'queued',
      summary: schedule.summary || undefined, standing: nightly(schedule.next_at, { timeZone: next.timezone }), chip: 'Schedule',
      href: `#schedules/${encodeURIComponent(schedule.id)}`
    })),
    edges: []
  };
}

// The first step of a part is the one furthest left, and of those the top one; the last is the one furthest right.
const edgeNode = (nodes: ChainNode[], last: boolean) => [...nodes].sort((a, b) => (last ? b.order - a.order : a.order - b.order) || (a.row ?? 0) - (b.row ?? 0))[0];

export function chainGraph(input: { runs: Run[]; queue: QueueState | null; schedules: ScheduleSummary[]; sources: Source[]; next: NextRun; now?: number }): ChainView {
  const { next, now } = input;
  const runs = shownRuns(input.runs);
  const parts = [
    ...runs.map((run) => runPart(run, next, now)),
    ...(input.queue?.entries.length ? [aheadPart(input.queue, input.sources, next, now)] : []),
    recurringPart(input.schedules, next)
  ].filter((part) => part.nodes.length);

  // Each part starts in the column after the one before it, so the whole reads from left to right.
  const widths = parts.map((part) => Math.max(...part.nodes.map((node) => node.order)) + 1);
  const placed = parts.map((part, index) => {
    const first = widths.slice(0, index).reduce((sum, width) => sum + width, 0);
    return { ...part, nodes: part.nodes.map((node) => ({ ...node, order: node.order + first })) };
  });
  // A line to a step that is not shown leads nowhere.
  const shown = new Set(placed.flatMap((part) => part.nodes.map((node) => node.id)));
  const edges = placed.map((part) => part.edges.filter((edge) => shown.has(edge.source) && shown.has(edge.target)));
  // The front: the steps at work in the oldest unfinished run, else the first prompts ahead, else the end of what
  // there is.
  const active = placed.find((part) => runs.some((run) => !isTime(run.finished) && part.lane.id === `run:${run.id}`));
  const current = active ?? placed.find((part) => part.lane.id === 'ahead') ?? placed[0];
  const column = (nodes: ChainNode[], last: boolean) => nodes.filter((node) => node.order === edgeNode(nodes, last)?.order);
  const atWork = active?.nodes.filter((node) => node.state === 'running' || node.state === 'waiting' || node.standing === 'Next') ?? [];
  const notStarted = active?.nodes.filter((node) => node.state === 'queued') ?? [];
  const front = atWork.length ? atWork
    : active ? column(notStarted.length ? notStarted : active.nodes, !notStarted.length)
      : column(current?.nodes ?? [], current?.lane.id !== 'ahead');
  const nodes = placed.flatMap((part) => part.nodes);
  return {
    nodes,
    edges: edges.flat(),
    lanes: placed.map((part, order) => ({ ...part.lane, order })),
    focus: inView(nodes, front).map((node) => node.id),
    anchor: current?.lane.id ?? ''
  };
}
