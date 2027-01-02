import type { ChainEdge, ChainNode } from './types';

// What a step waits for, in words: where it stands, or the steps before it. Flow, List and the phone cards all
// say it with this one function.
export function waitsFor(node: ChainNode, nodes: ChainNode[], edges: ChainEdge[]): string {
  if (node.standing) return node.standing;
  const labels = edges
    .filter((edge) => edge.target === node.id)
    .map((edge) => nodes.find((candidate) => candidate.id === edge.source)?.label)
    .filter((candidate): candidate is string => !!candidate);
  return labels.length ? `After ${labels.join(' and ')}` : '';
}
