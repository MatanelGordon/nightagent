import { MarkerType, type Edge, type Node } from '@xyflow/svelte';
import type { Model, ModelList, ModelUse } from '../../lib/models';
import { modelUseVariable } from './model-utils';

export type UseChange = { model: Model; use: ModelUse; uses: string[] };
export type CanvasActions = {
  open(model: Model): void;
  remove(model: Model, use: ModelUse): void;
};
export type ModelNodeData = { model: Model; list: ModelList; onopen: CanvasActions['open'] };
export type UseNodeData = { use: ModelUse; owner?: Model; locked: string };
export type ModelEdgeData = { model: Model; use: ModelUse; onremove: CanvasActions['remove'] };

export const modelNodeID = (id: string) => `model:${id}`;
export const useNodeID = (name: string) => `use:${name}`;
const edgeID = (model: string, use: string) => `use:${model}:${use}`;

export const wideModelCanvas = (width: number) => width >= 640;

export function modelCanvasLayout(width: number) {
  return wideModelCanvas(width)
    ? { model: { width: 240, height: 72 }, use: { width: 240, height: 72 }, left: 24, right: width - 264, row: 104 }
    : { model: { width: 136, height: 64 }, use: { width: 120, height: 64 }, left: 8, right: width - 128, row: 100 };
}

export function useChange(list: ModelList, model: Model, use: ModelUse, on: boolean): UseChange | { locked: string } | null {
  const owner = list.items.find((item) => item.uses.includes(use.name));
  if (on === (owner?.id === model.id)) return null;
  const locked = modelUseVariable(model.id, use.name, list);
  if (locked) return { locked };
  const uses = on ? [...model.uses, use.name] : model.uses.filter((name) => name !== use.name);
  return { model, use, uses };
}

export function canvasGraph(list: ModelList, pending: UseChange | null, width: number, actions: CanvasActions): { nodes: Node[]; edges: Edge[] } {
  const layout = modelCanvasLayout(width);
  const rows = Math.max(list.items.length, list.uses.length);
  const y = (count: number, index: number) => (rows - count) * layout.row / 2 + index * layout.row;
  const moved = pending?.uses.filter((name) => !pending.model.uses.includes(name)) ?? [];
  const shown = list.items.map((model) => ({
    ...model,
    uses: pending?.model.id === model.id ? pending.uses : model.uses.filter((name) => !moved.includes(name))
  }));
  const shownList = { ...list, items: shown };
  const nodes: Node[] = [
    ...shown.map((model, index) => ({
      id: modelNodeID(model.id), type: 'model', position: { x: layout.left, y: y(list.items.length, index) },
      width: layout.model.width, height: layout.model.height, draggable: false, selectable: false,
      data: { model, list: shownList, onopen: () => actions.open(list.items[index]) }
    })),
    ...list.uses.map((use, index) => ({
      id: useNodeID(use.name), type: 'use', position: { x: layout.right, y: y(list.uses.length, index) },
      width: layout.use.width, height: layout.use.height, draggable: false, selectable: false,
      data: { use, owner: shown.find((model) => model.uses.includes(use.name)), locked: modelUseVariable('', use.name, shownList) }
    }))
  ];
  const edges = shown.flatMap((model) => model.uses.flatMap((name) => {
    const use = list.uses.find((item) => item.name === name);
    if (!use) return [];
    const id = edgeID(model.id, name);
    const isPending = pending?.model.id === model.id && moved.includes(name);
    return [{
      id, source: modelNodeID(model.id), target: useNodeID(name), type: 'model',
      markerEnd: { type: MarkerType.ArrowClosed, width: 18, height: 18, color: 'var(--color-accent)' },
      style: 'stroke: var(--color-accent); stroke-width: 2',
      selectable: !pending, focusable: !pending, deletable: !pending,
      ariaRole: 'group', ariaLabel: `${use.label} from ${model.name}`,
      class: isPending ? 'model-edge-pending' : '',
      data: { model, use, onremove: actions.remove }
    } satisfies Edge];
  }));
  return { nodes, edges };
}
