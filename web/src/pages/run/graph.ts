import { skipNote } from '../../lib/flow/requires';
import type { ChainEdge, ChainLane, ChainNode } from '../../lib/flow/types';
import { reportHash, stepHash } from '../../lib/router';
import {
  duration, elapsed, isTime, maxAttempts, stepState, waitMilliseconds, type Run
} from '../../lib/timeline/run-data';
import { failureReason, type HistoryStep } from './presentation';

type RunGraph = { nodes: ChainNode[]; edges: ChainEdge[]; lanes: ChainLane[] };

const blocks = (status: string) => ['failed', 'skipped', 'not_started', 'canceled'].includes(status);
// A step of a run from before the setting has no value, and it ran only after a success.
const requires = (step: HistoryStep) => step.requires_success ?? true;

export function graphForRun(run: Run, chipFor?: (step: HistoryStep) => string): RunGraph {
  const steps = run.steps as HistoryStep[];
  const laneNames = [...new Set(steps.map((step) => step.chain || 'default'))];
  const lanes = laneNames.map((lane, order) => {
    const laneSteps = steps.filter((step) => (step.chain || 'default') === lane);
    const done = laneSteps.filter((step) => step.status === 'done').length;
    const failed = laneSteps.find((step) => step.status === 'failed');
    return { id: lane, label: `Chain · ${laneSteps[0].name}`, order, summary: failed ? `stopped after ${failed.name} failed` : `${done} of ${laneSteps.length} done` };
  });

  const usesDependencies = steps.some((step) => (step.after?.length ?? 0) > 0);
  const previous = new Map<string, HistoryStep>();
  const parents = new Map<string, string[]>();
  for (const step of steps) {
    const lane = step.chain || 'default';
    parents.set(step.name, usesDependencies ? [...(step.after ?? [])] : previous.has(lane) ? [previous.get(lane)!.name] : []);
    previous.set(lane, step);
  }

  const byName = new Map(steps.map((step) => [step.name, step]));
  const depths = new Map<string, number>();
  const visiting = new Set<string>();
  function depth(name: string): number {
    const known = depths.get(name);
    if (known !== undefined) return known;
    if (visiting.has(name)) return 0;
    visiting.add(name);
    const parentDepths = (parents.get(name) ?? []).filter((parent) => byName.has(parent)).map(depth);
    visiting.delete(name);
    const value = parentDepths.length ? Math.max(...parentDepths) + 1 : 0;
    depths.set(name, value);
    return value;
  }

  const nodes = steps.map((step): ChainNode => {
    const state = stepState(step.status);
    return {
      id: step.name,
      lane: step.chain || 'default',
      order: depth(step.name),
      label: step.name,
      state,
      summary: state === 'waiting' && isTime(step.next) ? `retries in ${duration(new Date(step.next).valueOf() - Date.now())}` : failureReason(step) || step.events?.at(-1)?.note || (step.report === 'ready' ? 'report ready' : undefined),
      chip: chipFor?.(step),
      attempts: step.attempts,
      maxAttempts: maxAttempts(step),
      duration: elapsed(step.started, step.finished),
      wait: step.waits ? duration(waitMilliseconds(step)) : undefined,
      href: stepHash(run.id, step.name),
      // A done step has an answer; a step that made an attempt has an output log.
      answerHref: step.status === 'done' ? stepHash(run.id, step.name, 'answer') : undefined,
      logHref: step.attempts > 0 || isTime(step.started) ? stepHash(run.id, step.name, 'log') : undefined,
      reportHref: step.report === 'ready' ? reportHash(run.id, step.name) : undefined,
      ...(requires(step) && (parents.get(step.name) ?? []).some((parent) => byName.has(parent)) ? { requiresSuccess: true } : {})
    };
  });

  const edges: ChainEdge[] = [];
  for (const step of steps) for (const parentName of parents.get(step.name) ?? []) {
    const parent = byName.get(parentName);
    if (!parent) continue;
    // A failed step holds only the step that needs its success; the others run anyway.
    const blocked = parent.status === 'failed' ? requires(step) : blocks(parent.status);
    const reason = step.status === 'skipped' ? skipNote(step.events?.at(-1)?.note) : undefined;
    edges.push({
      id: `${parentName}-${step.name}`,
      source: parentName,
      target: step.name,
      state: blocked ? 'blocked' : step.status === 'running' ? 'running' : parent.status === 'done' ? 'done' : 'queued',
      label: blocked ? reason ?? 'blocked' : undefined,
      ...(requires(step) ? { requires: true } : {}), ...(blocked && reason ? { reason } : {})
    });
  }
  return { nodes, edges, lanes };
}
