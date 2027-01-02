// Where a message box stands. Every number counts pixels as position: fixed does.
export type Point = { x: number; y: number };
export type Size = { width: number; height: number };
export type View = Point & Size;

export const EDGE = 8;
// A box that would cover another one stands this far beside and below it: its title bar stays in sight.
export const STEP: Point = { x: 24, y: 32 };
// A page marks a fixed bar that a box must not cover (the phone navigation, the Save bar of Settings) with this attribute.
const FLOOR = '[data-notice-floor]';
// The phone navigation is 64 px high: without a marked bar the boxes stand above it.
const NAVIGATION = 64;
// Room for the boxes that follow: each stands STEP.y lower than the one before, and three steps are shown.
const FOLLOWING = 3;

// Where a box was last moved to. The next message opens there, until the page is loaded again.
export const lastPlace: { at: Point | null } = { at: null };

// The part of the window that is in sight: without what an on-screen keyboard or a zoom hides.
export function view(): View {
  const seen = window.visualViewport;
  return seen
    ? { x: seen.offsetLeft, y: seen.offsetTop, width: seen.width, height: seen.height }
    : { x: 0, y: 0, width: window.innerWidth, height: window.innerHeight };
}

function within(at: number, length: number, start: number, room: number): number {
  return Math.round(Math.max(start + EDGE, Math.min(at, start + room - EDGE - length)));
}

// The nearest place at which the whole box is in sight. A box larger than the view keeps its top left corner in it.
export function clamp(at: Point, box: Size, seen: View): Point {
  return { x: within(at.x, box.width, seen.x, seen.width), y: within(at.y, box.height, seen.y, seen.height) };
}

// The lowest line a box may reach: the top of the highest bar that is in sight, or the navigation's height above the lower edge.
// A marked row that scrolls with its page does not count: it moves, and a box beside it must not jump with it.
export function floor(seen: View): number {
  const edge = seen.y + seen.height;
  const tops = [...document.querySelectorAll(FLOOR)]
    .filter((bar) => ['fixed', 'sticky'].includes(getComputedStyle(bar).position))
    .map((bar) => bar.getBoundingClientRect())
    .filter((rect) => rect.width > 0 && rect.height > 0 && rect.bottom > seen.y && rect.top < edge)
    .map((rect) => rect.top);
  return Math.min(edge - NAVIGATION, ...tops);
}

// The usual place: low, at the left edge of the page beside the navigation.
export function home(box: Size, seen: View): Point {
  const page = document.getElementById('main')?.getBoundingClientRect().left ?? 0;
  // In a low view it begins at the top edge: the boxes that follow step down from there, each at a place of its own.
  return { x: page + 2 * EDGE, y: Math.max(seen.y + EDGE, floor(seen) - FOLLOWING * STEP.y - box.height) };
}

export function stepped(from: Point, step: number): Point {
  return { x: from.x + step * STEP.x, y: from.y + step * STEP.y };
}

const STEPS = [0, 1, 2, 3, -1, -2, -3];

// How many steps from its place a new box goes, so that it covers no title bar. At the lower edge it goes up.
// taken: where every open box stands. held: the steps that open boxes with the same starting place stand at.
// Best first: a step nobody holds that leaves every title bar in sight (STEP.y below it, above the box or beside it), then one that keeps STEP.y from every box,
// then any step nobody holds.
export function freeStep(from: Point, box: Size, seen: View, taken: Point[], held: number[] = []): number {
  const at = (step: number) => clamp(stepped(from, step), box, seen);
  const apart = (a: Point, b: Point) => Math.abs(a.x - b.x) >= box.width;
  const titles = (step: number) => taken.every((other) => {
    const mine = at(step);
    return mine.y - other.y >= STEP.y || mine.y + box.height <= other.y || apart(mine, other);
  });
  const distant = (step: number) => taken.every((other) => Math.abs(other.y - at(step).y) >= STEP.y || apart(at(step), other));
  const loose = STEPS.filter((step) => !held.includes(step));
  return loose.find(titles) ?? loose.find(distant) ?? loose[0] ?? 0;
}
