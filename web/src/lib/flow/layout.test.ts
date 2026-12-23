import { describe, expect, it } from 'vitest';
import { layoutChainGraph } from './layout';
import type { ChainEdge, ChainLane, ChainNode } from './types';

const node = (id: string, lane: string, order: number): ChainNode => ({
  id, lane, order, label: `${order + 1}${lane}-step.md`, state: 'queued'
});

describe('chain graph layout', () => {
  it('lays one step between the run and report nodes', () => {
    const result = layoutChainGraph([node('one', 'a', 0)], [{ id: 'a', label: 'Chain a' }], []);
    expect(result.nodes.find((item) => item.id === 'one')?.position).toEqual({ x: 176, y: 48 });
    expect(result.width).toBeGreaterThanOrEqual(616);
  });

  it('keeps ten lanes and fifteen columns inside the graph canvas', () => {
    const lanes: ChainLane[] = Array.from({ length: 10 }, (_, index) => ({ id: String(index), label: `Chain ${index}` }));
    const nodes = lanes.flatMap((lane) => Array.from({ length: 15 }, (_, order) => node(`${lane.id}-${order}`, lane.id, order)));
    const result = layoutChainGraph(nodes, lanes, []);
    expect(result.height).toBeGreaterThan(1_200);
    expect(result.width).toBeGreaterThan(4_500);
    expect(new Set(result.nodes.map((item) => `${item.position.x}:${item.position.y}`)).size).toBe(150);
  });

  it('maps done, running, blocked and dependency edges without page knowledge', () => {
    const edges: ChainEdge[] = [
      { id: 'done', source: 'a', target: 'b', state: 'done' },
      { id: 'running', source: 'b', target: 'c', state: 'running' },
      { id: 'blocked', source: 'c', target: 'd', state: 'blocked', label: 'blocked' },
      { id: 'dependency', source: 'a', target: 'd', state: 'dependency', label: 'needs output' }
    ];
    const result = layoutChainGraph([node('a', 'a', 0), node('b', 'a', 1), node('c', 'a', 2), node('d', 'a', 3)], [{ id: 'a', label: 'Chain a' }], edges);
    expect(result.edges.map((edge) => edge.class)).toEqual(['edge-done', 'edge-running', 'edge-blocked', 'edge-dependency']);
    expect(result.edges[3]).toMatchObject({ label: 'needs output', animated: false });
  });
});
