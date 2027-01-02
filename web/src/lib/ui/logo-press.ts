// What a click, a double-click and a long press on the logo do, in both interfaces. It lives outside src/sheep, which
// the build keeps out of the first load: the sheep themselves come through the dynamic import that `sheep` makes.
//   click          go: the main page
//   double-click   sheep
//   long press     sheep (about 600 ms, touch and mouse)
//   Enter          go at once; Shift+Enter: sheep
export type LogoActions = { go: () => void; sheep: () => void };

const DOUBLE = 300; // ms between two clicks of a double-click
const LONG = 600; // ms of a long press
const SLOP = 10; // px a press may move and still be a long press

export function logoPress(node: HTMLElement, initial: LogoActions) {
  let actions = initial;
  // A click waits for a second one: going at once would ask about unsaved work, or change the page under the sheep,
  // on the way to a double-click.
  let first = false; // a first click is waiting, or is remembered while a second press is down
  let firstClock: ReturnType<typeof setTimeout> | undefined;
  let pressClock: ReturnType<typeof setTimeout> | undefined;
  let press: { id: number; x: number; y: number } | null = null;
  let kind = 'mouse'; // the pointer type of the last press
  let opened = false; // the last press opened the sheep: its click is swallowed

  const stopFirstClock = () => { clearTimeout(firstClock); firstClock = undefined; };
  const forgetFirst = () => { first = false; stopFirstClock(); };
  const startFirstClock = () => {
    stopFirstClock();
    firstClock = setTimeout(() => { first = false; firstClock = undefined; actions.go(); }, DOUBLE);
  };
  const modified = (event: MouseEvent | KeyboardEvent) => event.metaKey || event.ctrlKey || event.shiftKey || event.altKey;

  // Not every browser gives a pressed link or button the focus, and the sheep page gives it back to what had it.
  function open() {
    node.focus({ preventScroll: true });
    actions.sheep();
  }

  function click(event: MouseEvent) {
    if (modified(event) || event.button !== 0 || event.defaultPrevented) return;
    event.preventDefault();
    if (opened && event.detail !== 0) return;
    if (first) {
      forgetFirst();
      open();
    } else if (event.detail === 0) actions.go();
    else {
      first = true;
      startFirstClock();
    }
  }

  function release(event: PointerEvent) {
    if (!press || event.pointerId !== press.id) return;
    clearTimeout(pressClock);
    press = null;
    window.removeEventListener('pointerup', release);
    window.removeEventListener('pointercancel', release);
    window.removeEventListener('pointermove', move);
    if (first) startFirstClock();
  }

  function move(event: PointerEvent) {
    if (!press || event.pointerId !== press.id) return;
    if (Math.hypot(event.clientX - press.x, event.clientY - press.y) > SLOP) clearTimeout(pressClock);
  }

  function pointerdown(event: PointerEvent) {
    if (!event.isPrimary || event.button !== 0 || modified(event)) return;
    opened = false;
    kind = event.pointerType;
    if (first) stopFirstClock();
    clearTimeout(pressClock);
    press = { id: event.pointerId, x: event.clientX, y: event.clientY };
    window.addEventListener('pointerup', release);
    window.addEventListener('pointercancel', release);
    window.addEventListener('pointermove', move);
    pressClock = setTimeout(() => {
      opened = true;
      forgetFirst();
      open();
    }, LONG);
  }

  function keydown(event: KeyboardEvent) {
    if (event.key !== 'Enter' || !event.shiftKey || event.ctrlKey || event.metaKey || event.altKey) return;
    event.preventDefault();
    if (!event.repeat) open();
  }

  // A right-click and the menu key keep the menu of the link; a long press with a finger must not bring it up.
  function contextmenu(event: Event) {
    if (kind !== 'mouse' && (press || opened)) event.preventDefault();
  }

  // No mouse events follow on the page under the finger.
  function touchend(event: Event) {
    if (opened) event.preventDefault();
  }

  // A long press with a mouse would drag the link.
  const dragstart = (event: Event) => event.preventDefault();
  const hashchange = () => forgetFirst(); // another way was chosen meanwhile

  node.style.touchAction = 'manipulation';
  node.style.userSelect = 'none';
  node.style.setProperty('-webkit-user-select', 'none');
  node.style.setProperty('-webkit-touch-callout', 'none');
  node.addEventListener('click', click);
  node.addEventListener('pointerdown', pointerdown);
  node.addEventListener('keydown', keydown);
  node.addEventListener('contextmenu', contextmenu);
  node.addEventListener('touchend', touchend, { passive: false });
  node.addEventListener('dragstart', dragstart);
  window.addEventListener('hashchange', hashchange);

  return {
    update(next: LogoActions) { actions = next; },
    destroy() {
      forgetFirst();
      clearTimeout(pressClock);
      press = null;
      node.removeEventListener('click', click);
      node.removeEventListener('pointerdown', pointerdown);
      node.removeEventListener('keydown', keydown);
      node.removeEventListener('contextmenu', contextmenu);
      node.removeEventListener('touchend', touchend);
      node.removeEventListener('dragstart', dragstart);
      window.removeEventListener('hashchange', hashchange);
      window.removeEventListener('pointerup', release);
      window.removeEventListener('pointercancel', release);
      window.removeEventListener('pointermove', move);
    }
  };
}
