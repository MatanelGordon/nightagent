import { describe, expect, it } from 'vitest';
import { lab, modelList, night } from './model-test-data';
import { canvasGraph, modelCanvasLayout, useChange } from './model-canvas';

const actions = { open: () => undefined, select: () => undefined, remove: () => undefined };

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
      'model:night-qwen', 'model:lab', 'use:report', 'use:logs', 'use:review'
    ]);
    expect(graph.nodes.filter(({ type }) => type === 'model').map(({ position }) => position)).toEqual([
      { x: 24, y: 52 }, { x: 24, y: 156 }
    ]);
    expect(graph.nodes.filter(({ type }) => type === 'use').map(({ position }) => position)).toEqual([
      { x: 636, y: 0 }, { x: 636, y: 104 }, { x: 636, y: 208 }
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
    expect(useChange(list, { ...list.items[1], uses: ['logs'] }, list.uses[0], true)).toMatchObject({
      uses: ['logs', 'report'], from: list.items[0]
    });
    expect(useChange(list, list.items[1], list.uses[0], true)).toMatchObject({
      model: list.items[1], use: list.uses[0], uses: ['report'], from: list.items[0]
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

    expect(canvasGraph(list, change, 900, actions).edges).toEqual([
      expect.objectContaining({ id: 'use:lab:report', data: expect.objectContaining({ pending: true }) })
    ]);
    expect(useChange(list, list.items[0], list.uses[0], false)).toMatchObject({
      model: list.items[0], use: list.uses[0], uses: []
    });
  });
});
