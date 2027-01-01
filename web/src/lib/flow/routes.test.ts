import { describe, expect, it } from 'vitest';
import { CHAIN_NODE_SIZE as CARD } from './dimensions';
import { BADGE_WIDTH, routeEdges, type Point, type RouteEdge, type RouteNode, type Routing } from './routes';

const origin = { x: 100, y: 50 };
const at = (id: string, column: number, row: number): RouteNode => ({ id, column, row });
const edge = (source: string, target: string, badge = 0): RouteEdge => ({ id: `${source}-${target}`, source, target, badge });

type Segment = { x1: number; x2: number; y1: number; y2: number };
const segments = (points: Point[]): Segment[] => points.slice(1).map((point, index) => ({
  x1: Math.min(points[index].x, point.x), x2: Math.max(points[index].x, point.x), y1: Math.min(points[index].y, point.y), y2: Math.max(points[index].y, point.y)
}));
const flat = (segment: Segment) => segment.y1 === segment.y2;
// Two lines share a stretch when they lie on each other, and cross when one passes through the inside of the other.
const share = (a: Segment, b: Segment) => flat(a) === flat(b) && (flat(a)
  ? a.y1 === b.y1 && Math.min(a.x2, b.x2) > Math.max(a.x1, b.x1)
  : a.x1 === b.x1 && Math.min(a.y2, b.y2) > Math.max(a.y1, b.y1));
const cross = (a: Segment, b: Segment) => flat(a) !== flat(b) && Math.min(a.x2, b.x2) >= Math.max(a.x1, b.x1) && Math.min(a.y2, b.y2) >= Math.max(a.y1, b.y1);
const hits = (a: Segment, b: Segment) => a.x1 < b.x2 && a.x2 > b.x1 && a.y1 < b.y2 && a.y2 > b.y1;

// An arrow that points back, or to a step of its own column, has to cross others; it must still not lie on them.
const pointsBack = (nodes: RouteNode[], item: RouteEdge) => {
  const column = (id: string) => nodes.find((node) => node.id === id)!.column;
  return column(item.target) <= column(item.source);
};

// What must hold in every drawing; the answer is what is wrong with this one.
function faults(nodes: RouteNode[], edges: RouteEdge[], routing: Routing): string[] {
  const found: string[] = [];
  const cards = nodes.map((node) => ({ id: node.id, x1: routing.left[node.column], x2: routing.left[node.column] + CARD.width, y1: routing.top[node.row], y2: routing.top[node.row] + CARD.height }));
  const badges = edges.filter((item) => item.badge).map((item) => {
    const { x, y } = routing.routes.get(item.id)!.label;
    return { id: item.id, x1: x - BADGE_WIDTH / 2, x2: x + BADGE_WIDTH / 2, y1: y - item.badge / 2, y2: y + item.badge / 2 };
  });
  edges.forEach((one, index) => {
    const lines = segments(routing.routes.get(one.id)!.points);
    if (lines.some((line) => line.x1 !== line.x2 && line.y1 !== line.y2)) found.push(`${one.id} is not upright or level`);
    for (const card of cards) if (lines.some((line) => hits(line, card))) found.push(`${one.id} runs behind ${card.id}`);
    for (const other of edges.slice(index + 1)) {
      const others = segments(routing.routes.get(other.id)!.points);
      if (lines.some((line) => others.some((item) => share(line, item)))) found.push(`${one.id} lies on ${other.id}`);
      const related = (one.source === other.source || one.target === other.target) && !pointsBack(nodes, one) && !pointsBack(nodes, other);
      if (related && lines.some((line) => others.some((item) => cross(line, item)))) found.push(`${one.id} crosses ${other.id}`);
    }
  });
  for (const item of edges) {
    const inside = (x: number, y: number) => x > 0 && x < routing.right && y > 0 && y < routing.bottom;
    if (!routing.routes.get(item.id)!.points.every(({ x, y }) => inside(x, y))) found.push(`${item.id} leaves the drawing`);
  }
  for (const badge of badges) if (badge.x1 < 0 || badge.x2 > routing.right) found.push(`the badge of ${badge.id} leaves the drawing`);
  badges.forEach((badge, index) => {
    for (const card of cards) if (hits(badge, card)) found.push(`the badge of ${badge.id} covers ${card.id}`);
    for (const other of badges.slice(index + 1)) if (hits(badge, other)) found.push(`the badge of ${badge.id} covers that of ${other.id}`);
  });
  return found;
}

const widths = (routing: Routing) => routing.left.slice(1).map((left, index) => left - routing.left[index] - CARD.width);
const bands = (routing: Routing) => routing.top.slice(1).map((top, index) => top - routing.top[index] - CARD.height);

// A small generator with a seed, so a failure can be repeated.
function numbers(seed: number) {
  let state = seed + 1;
  return () => { state = Math.imul(state ^ state >>> 15, state | 1); state ^= state + Math.imul(state ^ state >>> 7, state | 61); return ((state ^ state >>> 14) >>> 0) / 4294967296; };
}
function randomGraph(seed: number) {
  const next = numbers(seed * 7919);
  const nodes: RouteNode[] = [];
  const rows = 1 + Math.floor(next() * 5);
  const columns = 2 + Math.floor(next() * 5);
  for (let column = 0; column < columns; column += 1) for (let row = 0; row < rows; row += 1) if (next() < 0.7) nodes.push(at(`${column}.${row}`, column, row));
  const edges = nodes.flatMap((from) => nodes.filter((to) => to.column > from.column && next() < (to.column === from.column + 1 ? 0.45 : 0.15))
    .map((to) => edge(from.id, to.id, next() < 0.4 ? (next() < 0.3 ? 96 : 34) : 0)));
  return { nodes, edges };
}

// The same graph with some arrows that point back or stay in their column.
function withArrowsBack(seed: number) {
  const { nodes, edges } = randomGraph(seed);
  const next = numbers(seed * 104729);
  const back = nodes.flatMap((from) => nodes.filter((to) => to !== from && to.column <= from.column && next() < 0.08)
    .map((to) => edge(from.id, to.id, next() < 0.4 ? (next() < 0.3 ? 96 : 34) : 0)));
  return { nodes, edges: [...edges, ...back], back };
}

describe('the ways of the arrows', () => {
  it('draws a chain as straight lines, in the sizes it always had', () => {
    const nodes = [at('a', 0, 0), at('b', 1, 0), at('c', 2, 0), at('d', 0, 1), at('e', 1, 1)];
    const routing = routeEdges(nodes, [edge('a', 'b'), edge('b', 'c', 34), edge('d', 'e')], origin);
    expect(widths(routing)).toEqual([72, 72]);
    expect(bands(routing)).toEqual([24]);
    const middle = origin.y + CARD.height / 2;
    expect(routing.routes.get('a-b')!.points).toEqual([{ x: 332, y: middle }, { x: 401, y: middle }]);
    expect(routing.routes.get('b-c')!.label).toEqual({ x: 672, y: middle });
  });

  it('keeps the sizes of a join, with badges and without', () => {
    const nodes = [at('a', 0, 0), at('b', 0, 1), at('c', 1, 0)];
    for (const badge of [0, 34]) {
      const edges = [edge('a', 'c', badge), edge('b', 'c', badge)];
      const routing = routeEdges(nodes, edges, origin);
      expect([widths(routing), bands(routing)]).toEqual([[72], [24]]);
      expect(faults(nodes, edges, routing)).toEqual([]);
    }
  });

  it('gives every arrow of a split its own port and its own track, the farthest target leftmost', () => {
    const nodes = [at('a', 0, 0), at('b', 1, 0), at('c', 1, 1), at('d', 1, 2)];
    const edges = [edge('a', 'd'), edge('a', 'b'), edge('a', 'c')];
    const routing = routeEdges(nodes, edges, origin);
    const way = (id: string) => routing.routes.get(id)!.points;
    expect(faults(nodes, edges, routing)).toEqual([]);
    const ports = ['a-b', 'a-c', 'a-d'].map((id) => way(id)[0].y);
    expect(ports).toEqual([100, 116, 132]);
    expect(way('a-b')).toHaveLength(2);
    expect(way('a-d')[1].x).toBeLessThan(way('a-c')[1].x);
  });

  it('puts the badge of a split beside its target and that of a join beside its source, each where its arrow is alone', () => {
    const nodes = [at('a', 0, 0), at('b', 1, 0), at('c', 1, 1), at('d', 2, 0)];
    const edges = [edge('a', 'b', 34), edge('a', 'c', 34), edge('b', 'd', 34), edge('c', 'd', 34)];
    const routing = routeEdges(nodes, edges, origin);
    const way = (id: string) => routing.routes.get(id)!;
    expect(faults(nodes, edges, routing)).toEqual([]);
    for (const id of ['a-b', 'a-c']) expect(way(id).label.y).toBe(way(id).points.at(-1)!.y);
    expect(way('a-c').label.x).toBeGreaterThan(way('a-c').points[1].x + BADGE_WIDTH / 2);
    for (const id of ['b-d', 'c-d']) expect(way(id).label.y).toBe(way(id).points[0].y);
    expect(way('c-d').label.x).toBeLessThan(way('c-d').points[1].x - 28);
  });

  it('makes room where the badges of a wide join would stand on the other arrows', () => {
    const nodes = [at('a', 0, 0), at('b', 0, 1), at('c', 0, 2), at('d', 1, 0)];
    const edges = [edge('a', 'd', 34), edge('b', 'd', 34), edge('c', 'd', 34)];
    const routing = routeEdges(nodes, edges, origin);
    expect(faults(nodes, edges, routing)).toEqual([]);
    const tracks = ['b-d', 'c-d'].map((id) => routing.routes.get(id)!.points[1].x);
    for (const item of edges) expect(routing.routes.get(item.id)!.label.x + BADGE_WIDTH / 2).toBeLessThan(Math.min(...tracks));
  });

  it('leads an arrow that passes a step through the band between the rows, and straight on where the row is empty', () => {
    const nodes = [at('a', 0, 0), at('b', 1, 0), at('c', 2, 0), at('d', 0, 1), at('e', 2, 1)];
    const edges = [edge('a', 'b'), edge('a', 'c'), edge('b', 'c'), edge('d', 'e')];
    const routing = routeEdges(nodes, edges, origin);
    expect(faults(nodes, edges, routing)).toEqual([]);
    const [, , along] = routing.routes.get('a-c')!.points;
    expect(along.y).toBeGreaterThan(routing.top[0] + CARD.height);
    expect(along.y).toBeLessThan(routing.top[1]);
    expect(routing.routes.get('d-e')!.points).toHaveLength(2);
  });

  it('grows a gap by its tracks and a band by its slots', () => {
    const many = Array.from({ length: 9 }, (_, row) => at(`t${row}`, 1, row));
    const wide = routeEdges([at('s', 0, 0), ...many], many.map((node) => edge('s', node.id)), origin);
    expect(widths(wide)[0]).toBe(40 + 8 * 8);
    const sources = [0, 1, 2, 3].map((column) => at(`s${column}`, column, 0));
    const last = [at('x', 4, 0), at('y', 4, 1)];
    const long = routeEdges([...sources, ...last], sources.map((node) => edge(node.id, 'y')), origin);
    expect(bands(long)).toEqual([12 + 6 * 3]);
  });

  it('draws two hundred random graphs without a fault', () => {
    const wrong = Array.from({ length: 200 }, (_, seed) => {
      const { nodes, edges } = randomGraph(seed);
      return faults(nodes, edges, routeEdges(nodes, edges, origin)).map((fault) => `${seed}: ${fault}`);
    }).flat();
    expect(wrong.slice(0, 20)).toEqual([]);
  });

  it.each([
    ['one column back', at('a', 1, 1), at('b', 0, 0), 1],
    ['one column back in its row', at('a', 1, 0), at('b', 0, 0), 1],
    ['several columns back', at('a', 3, 1), at('b', 1, 0), 1],
    ['several columns back in its row', at('a', 3, 0), at('b', 0, 0), 1],
    ['to a step under it', at('a', 1, 0), at('b', 1, 1), 1],
    ['to a step above it in the first column', at('a', 0, 2), at('b', 0, 0), 1]
  ])('leads an arrow %s out to the right, between two rows and in from the left', (_, from, to, under) => {
    const between = [0, 1, 2, 3].flatMap((column) => [0, 1, 2].map((row) => at(`${column}.${row}`, column, row)))
      .filter((node) => ![from, to].some((end) => end.column === node.column && end.row === node.row));
    const nodes = [from, to, ...between];
    for (const badge of [0, 34, 96]) {
      const edges = [edge('a', 'b', badge)];
      const routing = routeEdges(nodes, edges, origin);
      expect(faults(nodes, edges, routing)).toEqual([]);
      const points = routing.routes.get('a-b')!.points;
      expect(points).toHaveLength(6);
      expect(points[1].x).toBeGreaterThan(points[0].x);
      expect(points[4].x).toBeLessThan(points[5].x);
      expect(points[2].y).toBeGreaterThan(routing.top[under - 1] + CARD.height);
      expect(points[2].y).toBeLessThan(routing.top[under]);
      expect(routing.left[0]).toBe(origin.x);
    }
  });

  it('makes room left of the first column for more arrows than the margin takes', () => {
    const nodes = [at('a', 0, 0), ...Array.from({ length: 12 }, (_, row) => at(`t${row}`, 1, row))];
    const edges = nodes.slice(1).map((node) => edge(node.id, 'a', 34));
    const routing = routeEdges(nodes, edges, origin);
    expect(faults(nodes, edges, routing)).toEqual([]);
    expect(routing.left[0]).toBeGreaterThan(origin.x);
  });

  it('draws two hundred random graphs with arrows back without a fault', () => {
    const drawn = Array.from({ length: 200 }, (_, seed) => ({ seed, ...withArrowsBack(seed) }));
    expect(drawn.filter(({ back }) => back.length).length).toBeGreaterThan(100);
    const wrong = drawn.flatMap(({ seed, nodes, edges }) => faults(nodes, edges, routeEdges(nodes, edges, origin)).map((fault) => `${seed}: ${fault}`));
    expect(wrong.slice(0, 20)).toEqual([]);
  });

  it('survives a circle and an arrow to a step that is not there', () => {
    const routing = routeEdges([at('a', 0, 0), at('b', 0, 1)], [edge('a', 'b', 34), edge('b', 'a'), edge('a', 'gone')], origin);
    expect([...routing.routes.keys()]).toEqual(['a-b', 'b-a']);
  });
});
