// Where a message box stands. Every number counts pixels as position: fixed does.
export type Point = { x: number; y: number };
export type Size = { width: number; height: number };
export type View = Point & Size;

export const EDGE = 8;
// A box that would cover another one stands this far beside and below it: its title bar stays in sight.
export const STEP: Point = { x: 24, y: 32 };
// Below a box at its usual place: the phone navigation, the Save bar of Settings and the boxes that follow.
const BELOW = 160;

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

// The usual place: low, at the left edge of the page beside the navigation.
export function home(box: Size, seen: View): Point {
  const page = document.getElementById('main')?.getBoundingClientRect().left ?? 0;
  return { x: page + 2 * EDGE, y: seen.y + seen.height - BELOW - box.height };
}

export function stepped(from: Point, step: number): Point {
  return { x: from.x + step * STEP.x, y: from.y + step * STEP.y };
}

// How many steps from its place a new box goes, so that it covers no title bar. At the lower edge it goes up.
export function freeStep(from: Point, box: Size, seen: View, taken: Point[]): number {
  const free = (step: number) => {
    const at = clamp(stepped(from, step), box, seen);
    return taken.every((other) => Math.abs(other.y - at.y) >= STEP.y || Math.abs(other.x - at.x) >= box.width);
  };
  return [0, 1, 2, 3, -1, -2, -3].find(free) ?? 0;
}
