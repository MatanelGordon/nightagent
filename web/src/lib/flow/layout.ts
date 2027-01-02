import type { ChainEdge, ChainLane, ChainLayout, ChainNode, EdgeState } from './types';
import { requiresWords } from './requires';
import { routeEdges } from './routes';

const LEFT_GUTTER = 176;
const TOP_GUTTER = 48;
// The heights of the words on an arrow: the badge has two short lines, a reason up to six.
const BADGE_HEIGHT = 34;
const REASON_HEIGHT = 96;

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
  const rows = nodes.some((node) => node.row !== undefined) ? Math.max(...nodes.map(rowOf)) + 1 : Math.max(1, orderedLanes.length);
  const routing = routeEdges(
    nodes.map((node) => ({ id: node.id, column: node.order, row: rowOf(node) })),
    edges.map((edge) => ({ id: edge.id, source: edge.source, target: edge.target, badge: edge.label ? REASON_HEIGHT : edge.requires ? BADGE_HEIGHT : 0 })),
    { x: LEFT_GUTTER, y: TOP_GUTTER }, rows
  );
  const labels = new Map(nodes.map((node) => [node.id, node.label]));
  return {
    nodes: nodes.map((node) => ({ ...node, position: { x: routing.left[node.order], y: routing.top[rowOf(node)] } })),
    edges: edges.flatMap((edge) => {
      const route = routing.routes.get(edge.id);
      return route ? [{
        ...edge, class: edgeClass[edge.state ?? 'queued'], animated: edge.state === 'running',
        name: `From ${labels.get(edge.source)} to ${labels.get(edge.target)}${edge.requires ? `. ${requiresWords.tooltip}` : ''}`,
        path: route.path, labelX: route.label.x, labelY: route.label.y
      }] : [];
    }),
    width: Math.max(616, routing.right + 136),
    height: Math.max(220, routing.bottom + 28)
  };
}
