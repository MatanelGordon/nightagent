import { describe, expect, it, vi } from 'vitest';
import { lab, modelList, night } from './model-test-data';
import { canvasGraph, modelCanvasLayout, useChange, type ModelNodeData } from './model-canvas';

const actions = { open: () => undefined, remove: () => undefined };

describe('the LLM model canvas', () => {
  it('uses one compact layout below 640 pixels and one roomy layout from 640 pixels', () => {
    expect(modelCanvasLayout(390)).toEqual({
      model: { width: 136, height: 64 }, use: { width: 120, height: 64 },
      left: 8, right: 262, row: 100
    });
    expect(modelCanvasLayout(900)).toEqual({
      model: { width: 240, height: 72 }, use: { width: 240, height: 72 },
      left: 24, right: 636, row: 104
    });
  });

  it('keeps models and future uses in list order and centres the shorter column', () => {
    const list = modelList([night, lab]);
    list.uses = [...list.uses, { name: 'review', label: 'Review replies' }];

    const graph = canvasGraph(list, null, 900, actions);

    expect(graph.nodes.map(({ id }) => id)).toEqual([
      'model:night-qwen', 'model:lab', 'use:report', 'use:logs', 'use:settings', 'use:review'
    ]);
    expect(graph.nodes.filter(({ type }) => type === 'model').map(({ position }) => position)).toEqual([
      { x: 24, y: 104 }, { x: 24, y: 208 }
    ]);
    expect(graph.nodes.filter(({ type }) => type === 'use').map(({ position }) => position)).toEqual([
      { x: 636, y: 0 }, { x: 636, y: 104 }, { x: 636, y: 208 }, { x: 636, y: 312 }
    ]);
    expect(graph.nodes.map(({ width, height, initialWidth, initialHeight }) => ({ width, height, initialWidth, initialHeight }))).toEqual([
      { width: 240, height: 72, initialWidth: undefined, initialHeight: undefined },
      { width: 240, height: 72, initialWidth: undefined, initialHeight: undefined },
      { width: 240, height: 72, initialWidth: undefined, initialHeight: undefined },
      { width: 240, height: 72, initialWidth: undefined, initialHeight: undefined },
      { width: 240, height: 72, initialWidth: undefined, initialHeight: undefined },
      { width: 240, height: 72, initialWidth: undefined, initialHeight: undefined }
    ]);
  });

  it('draws every saved use, including several uses on one model', () => {
    const graph = canvasGraph(modelList([{ ...night, uses: ['report', 'logs'] }, lab]), null, 900, actions);

    expect(graph.edges.map(({ id, source, target }) => ({ id, source, target }))).toEqual([
      { id: 'use:night-qwen:report', source: 'model:night-qwen', target: 'use:report' },
      { id: 'use:night-qwen:logs', source: 'model:night-qwen', target: 'use:logs' }
    ]);
  });

  it('derives connects, moves, several uses and removals without changing the list', () => {
    const list = modelList([{ ...night, uses: ['report'] }, lab]);

    expect(useChange(list, list.items[1], list.uses[1], true)).toMatchObject({
      model: list.items[1], use: list.uses[1], uses: ['logs']
    });
    expect(useChange(list, { ...list.items[1], uses: ['logs'] }, list.uses[0], true)).toEqual({
      model: { ...list.items[1], uses: ['logs'] }, use: list.uses[0], uses: ['logs', 'report']
    });
    expect(useChange(list, list.items[1], list.uses[0], true)).toEqual({
      model: list.items[1], use: list.uses[0], uses: ['report']
    });
    expect(useChange(list, list.items[0], list.uses[0], false)).toMatchObject({
      model: list.items[0], use: list.uses[0], uses: []
    });
    expect(list.items).toEqual([{ ...night, uses: ['report'] }, lab]);
  });

  it('returns nothing when the requested state is already shown', () => {
    const list = modelList([{ ...night, uses: ['report'] }, lab]);
    expect(useChange(list, list.items[0], list.uses[0], true)).toBeNull();
    expect(useChange(list, list.items[1], list.uses[1], false)).toBeNull();
  });

  it('refuses a lock on either side of a connection', () => {
    const targetLocked = modelList([{ ...night, uses: ['report'] }, { ...lab, environment: { uses: 'NIGHTAGENT_MODEL_LAB_USES' } }]);
    expect(useChange(targetLocked, targetLocked.items[1], targetLocked.uses[1], true)).toEqual({ locked: 'NIGHTAGENT_MODEL_LAB_USES' });

    const ownerLocked = modelList([{ ...night, uses: ['report'], environment: { uses: 'VLLM_URL' } }, lab]);
    expect(useChange(ownerLocked, ownerLocked.items[1], ownerLocked.uses[0], true)).toEqual({ locked: 'VLLM_URL' });
    expect(useChange(ownerLocked, ownerLocked.items[0], ownerLocked.uses[0], false)).toEqual({ locked: 'VLLM_URL' });
  });

  it('derives a pending move and a removal from the saved list', () => {
    const list = modelList([{ ...night, uses: ['report'] }, lab]);
    const change = useChange(list, list.items[1], list.uses[0], true);
    if (!change || 'locked' in change) throw new Error('expected a model use change');

    const graph = canvasGraph(list, change, 900, actions);
    expect(graph.edges).toEqual([
      expect.objectContaining({
        id: 'use:lab:report', class: 'model-edge-pending', selectable: false, focusable: false,
        ariaRole: 'group', ariaLabel: 'Report generation from Lab',
        data: expect.not.objectContaining({ pending: expect.anything() })
      })
    ]);
    expect((graph.nodes.find(({ id }) => id === 'model:lab')?.data as ModelNodeData).model.uses).toEqual(['report']);
    expect((graph.nodes.find(({ id }) => id === 'model:night-qwen')?.data as ModelNodeData).model.uses).toEqual([]);
    expect(useChange(list, list.items[0], list.uses[0], false)).toMatchObject({
      model: list.items[0], use: list.uses[0], uses: []
    });
  });

  it('opens a pending model with its saved uses', () => {
    const list = modelList([{ ...night, uses: ['report'] }, lab]);
    const change = useChange(list, list.items[1], list.uses[1], true);
    if (!change || 'locked' in change) throw new Error('expected a model use change');
    const open = vi.fn();
    const graph = canvasGraph(list, change, 900, { open, remove: () => undefined });
    const node = graph.nodes.find(({ id }) => id === 'model:lab')?.data as ModelNodeData;

    node.onopen(node.model);

    expect(open).toHaveBeenCalledWith(list.items[1]);
    expect(open).toHaveBeenCalledWith(expect.objectContaining({ uses: [] }));
  });

  it('makes saved arrows visible, focusable, selectable, and labelled by xyflow', () => {
    const edge = canvasGraph(modelList(), null, 900, actions).edges[0];

    expect(edge).toMatchObject({
      selectable: true, focusable: true, ariaRole: 'group',
      ariaLabel: 'Report generation from Night Qwen',
      style: 'stroke: var(--color-accent); stroke-width: 2',
      markerEnd: { type: 'arrowclosed', width: 18, height: 18, color: 'var(--color-accent)' }
    });
  });
});
