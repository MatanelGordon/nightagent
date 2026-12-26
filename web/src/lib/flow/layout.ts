import type { ChainEdge, ChainLane, ChainLayout, ChainNode, EdgeState } from './types';
import { CHAIN_NODE_SIZE } from './dimensions';

const COLUMN_GAP = 72;
const LANE_HEIGHT = 156;
const LEFT_GUTTER = 176;
const TOP_GUTTER = 48;

const edgeClass: Record<EdgeState, string> = {
  done: 'edge-done',
  running: 'edge-running',
  blocked: 'edge-blocked',
  queued: 'edge-queued',
  dependency: 'edge-dependency'
};

export function layoutChainGraph(nodes: ChainNode[], lanes: ChainLane[], edges: ChainEdge[]): ChainLayout {
  const orderedLanes = [...lanes].sort((a, b) => (a.order ?? lanes.indexOf(a)) - (b.order ?? lanes.indexOf(b)));
  const laneIndex = new Map(orderedLanes.map((lane, index) => [lane.id, index]));
  const rowOf = (node: ChainNode) => node.row ?? laneIndex.get(node.lane) ?? orderedLanes.length;
  const positioned = nodes.map((node) => ({
    ...node,
    position: {
      x: LEFT_GUTTER + node.order * (CHAIN_NODE_SIZE.width + COLUMN_GAP),
      y: TOP_GUTTER + rowOf(node) * LANE_HEIGHT
    }
  }));
  const columns = Math.max(1, ...nodes.map((node) => node.order + 1));
  const rows = nodes.some((node) => node.row !== undefined) ? Math.max(...nodes.map(rowOf)) + 1 : Math.max(1, orderedLanes.length);
  return {
    nodes: positioned,
    edges: edges.map((edge) => ({
      ...edge,
      class: edgeClass[edge.state ?? 'queued'],
      animated: edge.state === 'running'
    })),
    width: Math.max(616, LEFT_GUTTER + columns * (CHAIN_NODE_SIZE.width + COLUMN_GAP) + 136),
    height: Math.max(220, TOP_GUTTER + rows * LANE_HEIGHT + 28)
  };
}
