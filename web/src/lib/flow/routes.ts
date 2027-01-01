// The way of every arrow of a graph. Each arrow has its own port on a card, its own upright track in the gap
// between two columns and, where it passes a column, its own slot in the band between two rows. So no two arrows
// lie on each other, none runs behind a step, and a badge covers neither a badge nor a step. An arrow can point back:
// the Queue draws a run that finished left of one that a Retry opened again.
import { CHAIN_NODE_SIZE as CARD } from './dimensions';

export type RouteNode = { id: string; column: number; row: number };
// badge: the height of the words on the arrow, 0 without words.
export type RouteEdge = { id: string; source: string; target: string; badge: number };
export type Point = { x: number; y: number };
export type Route = { points: Point[]; path: string; label: Point };
// left and top are where the columns and rows begin; right and bottom include the gap and band after the last one.
export type Routing = { left: number[]; top: number[]; right: number; bottom: number; routes: Map<string, Route> };

const COLUMN_GAP = 72;
const ROW_BAND = 24;
const TRACK = 8;
const SLOT = 6;
const MARGIN = 20;
// The room of a badge in a gap: at most BADGE_WIDTH of it is the badge, the rest shows the line and the arrow head.
export const BADGE_WIDTH = 66;
const SOURCE_ZONE = BADGE_WIDTH + 8;
const TARGET_ZONE = BADGE_WIDTH + 16;
// The place of the track, from the right, in a gap without a split, where the badges stand left of it and the gap
// keeps its size.
const LAST_TRACK = 10;
// Ports of arrows that arrive are a little lower than those that leave, so the two never meet at one height.
const ARRIVAL = 5.25;
const CORNER = 6;
// An arrow ends this far before the card, so that its head is seen.
const HEAD = 3;

type Way = {
  edge: RouteEdge; from: RouteNode; to: RouteNode;
  straight: boolean;
  // band: the band it runs along, counted by the row under it. A short arrow has none.
  band?: number; slot: number;
  leaves: number; arrives: number;
  // split: another arrow leaves the same step.
  split: boolean;
  // badgeAt: the end where the arrow is alone, or else its own upright part.
  badgeAt?: 'source' | 'target' | 'middle';
};
type Upright = { way: Way; start: number; end: number; badge: number; x: number };
type Gap = { width: number; uprights: Map<Way, Upright>; sourceBadge: number; targetBadge: number };

// Gap n is the one after column n, and gap -1 the margin before the first column. An arrow that points back, or to
// a step of its own column, ends in a gap left of the one it begins in.
const firstGap = (way: Way) => way.from.column;
const lastGap = (way: Way) => way.to.column - 1;
const leftGap = (way: Way) => Math.min(firstGap(way), lastGap(way));
const rightGap = (way: Way) => Math.max(firstGap(way), lastGap(way));

// stacked gives every item the first free place after all earlier items that it must not share one with.
function stacked<T>(items: T[], meet: (a: T, b: T) => boolean): number[] {
  const places: number[] = [];
  for (const item of items) places.push(Math.max(-1, ...places.filter((_, earlier) => meet(items[earlier], item))) + 1);
  return places;
}

// spread gives the heights of count ports around the middle of a card.
function spread(count: number): number[] {
  const step = count <= 7 ? 16 : count <= 13 ? 8 : count <= 25 ? 4 : 96 / (count - 1);
  return Array.from({ length: count }, (_, index) => (index - (count - 1) / 2) * step);
}

const grouped = (ways: Way[], key: (way: Way) => string) => ways.reduce((groups, way) => groups.set(key(way), [...(groups.get(key(way)) ?? []), way]), new Map<string, Way[]>());

function waysOf(nodes: RouteNode[], edges: RouteEdge[]): Way[] {
  const byID = new Map(nodes.map((node) => [node.id, node]));
  const taken = new Set(nodes.map((node) => `${node.row}:${node.column}`));
  const ways = edges.flatMap((edge): Way[] => {
    const from = byID.get(edge.source);
    const to = byID.get(edge.target);
    return from && to ? [{ edge, from, to, straight: false, split: false, slot: 0, leaves: 0, arrives: 0 }] : [];
  });
  const out = grouped(ways, (way) => way.from.id);
  const into = grouped(ways, (way) => way.to.id);
  for (const way of ways) {
    const aloneOut = out.get(way.from.id)!.length === 1;
    const aloneIn = into.get(way.to.id)!.length === 1;
    const clear = Array.from({ length: Math.max(0, way.to.column - way.from.column - 1) }, (_, index) => `${way.from.row}:${way.from.column + index + 1}`).every((cell) => !taken.has(cell));
    way.straight = way.to.column > way.from.column && way.from.row === way.to.row && (aloneOut || aloneIn) && clear;
    // It runs beside the row of its target, on the side it comes from, and under a row that it does not leave.
    if (!way.straight && way.to.column - way.from.column !== 1) way.band = way.from.row < way.to.row ? way.to.row : way.to.row + 1;
    way.split = !aloneOut;
    if (way.edge.badge) way.badgeAt = aloneOut ? 'source' : aloneIn ? 'target' : 'middle';
  }
  return ways;
}

// The order of the arrows in one band, from the top: those that come from above and go back up, the shortest
// first; those that go down, the longest way right first; those that go up, the other way round. In this order
// arrows of one step do not cross.
function placeInBands(ways: Way[]): Map<number, number> {
  const counts = new Map<number, number>();
  const kind = (way: Way) => way.from.row === way.to.row ? 0 : way.from.row < way.to.row ? 1 : 2;
  const reach = (way: Way) => firstGap(way) + lastGap(way);
  for (const [band, along] of grouped(ways.filter((way) => way.band !== undefined), (way) => String(way.band))) {
    const ordered = [...along].sort((a, b) => kind(a) - kind(b)
      || (kind(a) === 0 ? rightGap(a) - leftGap(a) - rightGap(b) + leftGap(b) : kind(a) === 1 ? reach(b) - reach(a) : reach(a) - reach(b))
      || a.from.row - b.from.row);
    const places = stacked(ordered, (a, b) => leftGap(a) <= rightGap(b) && leftGap(b) <= rightGap(a));
    ordered.forEach((way, index) => { way.slot = places[index]; });
    counts.set(Number(band), Math.max(...places) + 1);
  }
  return counts;
}

function placePorts(ways: Way[]) {
  // Where an arrow goes to or comes from in the gap beside the card: a row, or a slot of the band above a row.
  const height = (way: Way, row: number) => way.band === undefined ? row : way.band - 0.5 + way.slot / 1000;
  const out = grouped(ways, (way) => way.from.id);
  const into = grouped(ways, (way) => way.to.id);
  for (const group of out.values()) {
    const ports = spread(group.length);
    [...group].sort((a, b) => height(a, a.to.row) - height(b, b.to.row)).forEach((way, index) => { way.leaves = ports[index]; });
  }
  for (const group of into.values()) {
    const ports = spread(group.length);
    [...group].sort((a, b) => height(a, a.from.row) - height(b, b.from.row)).forEach((way, index) => { way.arrives = ports[index] + ARRIVAL; });
  }
  for (const way of ways.filter((item) => item.straight)) {
    if (into.get(way.to.id)!.length === 1) way.arrives = way.leaves; else way.leaves = way.arrives;
  }
}

// gapOf places the upright parts in one gap. Going down, the one that starts and ends lowest stands leftmost;
// going up, the one that starts and ends highest. So arrows of one step do not cross.
function gapOf(uprights: Upright[], badges: { source: boolean; target: boolean }, split: boolean): Gap {
  const down = (item: Upright) => item.end > item.start;
  const sum = (item: Upright) => item.start + item.end;
  const ordered = [...uprights].sort((a, b) => Number(down(b)) - Number(down(a)) || (down(a) ? sum(b) - sum(a) : sum(a) - sum(b)));
  const span = (item: Upright): [number, number] => {
    const middle = sum(item) / 2;
    return [Math.min(item.start, item.end, middle - item.badge / 2) - 4, Math.max(item.start, item.end, middle + item.badge / 2) + 4];
  };
  const places = stacked(ordered, (a, b) => span(a)[0] <= span(b)[1] && span(b)[0] <= span(a)[1]);
  const tracks = Array.from({ length: Math.max(0, ...places.map((place) => place + 1)) }, (_, track) =>
    ordered.some((item, index) => places[index] === track && item.badge) ? SOURCE_ZONE : TRACK);
  // One track beside the badges fits in the gap as it always was.
  if (badges.source && tracks.length === 1 && !split) {
    for (const item of ordered) item.x = COLUMN_GAP - LAST_TRACK;
    return { width: COLUMN_GAP, uprights: new Map(ordered.map((item) => [item.way, item])), sourceBadge: BADGE_WIDTH / 2, targetBadge: BADGE_WIDTH / 2 };
  }
  const before = tracks.length && badges.source ? SOURCE_ZONE : MARGIN;
  const after = tracks.length && badges.target ? TARGET_ZONE : MARGIN;
  const needed = before + tracks.reduce((total, track) => total + track, 0) + after;
  const width = Math.max(COLUMN_GAP, needed);
  const lead = before + (width - needed) / 2;
  ordered.forEach((item, index) => { item.x = lead + tracks.slice(0, places[index]).reduce((total, track) => total + track, 0) + tracks[places[index]] / 2; });
  return {
    width, uprights: new Map(ordered.map((item) => [item.way, item])),
    sourceBadge: tracks.length ? SOURCE_ZONE / 2 : width / 2, targetBadge: tracks.length ? width - TARGET_ZONE / 2 - 4 : width / 2
  };
}

// roundedPath draws the points as one line with small round corners.
export function roundedPath(points: Point[]): string {
  const towards = (from: Point, to: Point, distance: number) => {
    const length = Math.hypot(to.x - from.x, to.y - from.y) || 1;
    return `${from.x + (to.x - from.x) * distance / length},${from.y + (to.y - from.y) * distance / length}`;
  };
  return points.map((point, index) => {
    if (index === 0) return `M${point.x},${point.y}`;
    const next = points[index + 1];
    if (!next) return `L${point.x},${point.y}`;
    const before = points[index - 1];
    const radius = Math.min(CORNER, Math.hypot(point.x - before.x, point.y - before.y) / 2, Math.hypot(next.x - point.x, next.y - point.y) / 2);
    return `L${towards(point, before, radius)}Q${point.x},${point.y} ${towards(point, next, radius)}`;
  }).join('');
}

export function routeEdges(nodes: RouteNode[], edges: RouteEdge[], origin: Point, rows = 1): Routing {
  const ways = waysOf(nodes, edges);
  const slots = placeInBands(ways);
  placePorts(ways);

  const rowCount = Math.max(rows, ...nodes.map((node) => node.row + 1));
  const band = (row: number) => Math.max(ROW_BAND, 12 + SLOT * (slots.get(row) ?? 0));
  const top = [origin.y];
  for (let row = 1; row < rowCount; row += 1) top.push(top[row - 1] + CARD.height + band(row));
  const middle = (node: RouteNode) => top[node.row] + CARD.height / 2;
  const along = (way: Way) => {
    const row = way.band!;
    return top[row - 1] + CARD.height + (band(row) - SLOT * (slots.get(row)! - 1)) / 2 + SLOT * way.slot;
  };

  const columns = Math.max(1, ...nodes.map((node) => node.column + 1));
  const gapAfter = (column: number): Gap => {
    const uprights = ways.filter((way) => !way.straight && (firstGap(way) === column || lastGap(way) === column)).map((way): Upright => ({
      way, x: 0,
      start: firstGap(way) === column ? middle(way.from) + way.leaves : along(way),
      end: lastGap(way) === column ? middle(way.to) + way.arrives : along(way),
      badge: way.badgeAt === 'middle' && lastGap(way) === column ? way.edge.badge : 0
    }));
    return gapOf(uprights, {
      source: ways.some((way) => way.badgeAt === 'source' && firstGap(way) === column),
      target: ways.some((way) => way.badgeAt === 'target' && lastGap(way) === column)
    }, ways.some((way) => way.split && (firstGap(way) === column || lastGap(way) === column)));
  };
  const gaps = Array.from({ length: columns }, (_, column) => gapAfter(column));
  const margin = gapAfter(-1);
  const gapOn = (column: number) => gaps[column] ?? margin;
  // The margin is as wide as the origin leaves it, and wider where the arrows in it need more.
  const left = [margin.uprights.size ? Math.max(origin.x, margin.width) : origin.x];
  for (let column = 1; column < columns; column += 1) left.push(left[column - 1] + CARD.width + gaps[column - 1].width);
  const edgeOf = (column: number) => column < 0 ? left[0] - margin.width : left[column] + CARD.width;

  const routes = new Map(ways.map((way): [string, Route] => {
    const start = { x: edgeOf(way.from.column), y: middle(way.from) + way.leaves };
    const end = { x: left[way.to.column] - HEAD, y: middle(way.to) + way.arrives };
    const first = gapOn(firstGap(way));
    const last = gapOn(lastGap(way));
    if (way.straight) {
      const label = way.badgeAt === 'source' ? { x: start.x + first.sourceBadge, y: start.y } : { x: edgeOf(lastGap(way)) + last.targetBadge, y: end.y };
      return [way.edge.id, { points: [start, end], path: roundedPath([start, end]), label }];
    }
    const down = start.x + first.uprights.get(way)!.x;
    const upright = last.uprights.get(way)!;
    const up = edgeOf(lastGap(way)) + upright.x;
    const points = way.band === undefined
      ? [start, { x: down, y: start.y }, { x: down, y: end.y }, end]
      : [start, { x: down, y: start.y }, { x: down, y: along(way) }, { x: up, y: along(way) }, { x: up, y: end.y }, end];
    const label = way.badgeAt === 'target' ? { x: edgeOf(lastGap(way)) + last.targetBadge, y: end.y }
      : way.badgeAt === 'source' ? { x: start.x + first.sourceBadge, y: start.y }
        : { x: up, y: (upright.start + upright.end) / 2 };
    return [way.edge.id, { points, path: roundedPath(points), label }];
  }));
  return {
    left, top, routes, right: edgeOf(columns - 1) + gaps[columns - 1].width, bottom: top[rowCount - 1] + CARD.height + band(rowCount)
  };
}
