import { tick } from 'svelte';

type Options = { onescape: () => void };
// trap: the focus stays inside (a sheet, a dialog). A menu or a popover lets it leave.
type Layer = Options & { node: HTMLElement; trap: boolean };

// Everything that is open on top of the page: sheets, dialogs, menus, popovers and panels, the one on top last.
// Only that one answers Escape.
const layers: Layer[] = [];
const reachable = 'a[href], button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled), summary, [tabindex="0"]';

function keydown(event: KeyboardEvent) {
  let top = layers.at(-1);
  if (!top) return;
  const target = event.target instanceof Element ? event.target : null;
  // A modal outside this stack handles its own keys.
  const other = target?.closest('[aria-modal="true"]');
  if (other && !layers.some((layer) => layer.node === other)) return;
  // So does a menu or a disclosure that is not in the stack and lies beside what is on top, with the focus in it.
  // One that is in the stack, itself or by a mark inside it, closes before what is on top: the focus is in it.
  const beside = target?.closest('[role="menu"], details[open]');
  if (event.key === 'Escape' && beside && !top.node.contains(beside) && !beside.contains(top.node)) {
    top = layers.findLast((layer) => layer.node === beside || beside.contains(layer.node));
    if (!top) return;
  }
  if (event.key === 'Escape') {
    event.preventDefault();
    event.stopImmediatePropagation();
    top.onescape();
    return;
  }
  const held = layers.findLast((layer) => layer.trap);
  if (event.key !== 'Tab' || !held) return;
  const stops = [...held.node.querySelectorAll<HTMLElement>(reachable)].filter(element =>
    element.tabIndex >= 0 && !element.closest('[hidden], [inert]') &&
    (typeof element.checkVisibility !== 'function' || element.checkVisibility()) &&
    getComputedStyle(element).display !== 'none' && getComputedStyle(element).visibility !== 'hidden' &&
    (!element.closest('details:not([open])') || element.matches('summary')));
  const first = stops[0] ?? held.node, last = stops.at(-1) ?? held.node;
  const active = document.activeElement;
  const outside = !held.node.contains(active);
  if (event.shiftKey ? outside || active === first || active === held.node : outside || active === last) {
    event.preventDefault();
    (event.shiftKey ? last : first).focus();
  }
}

// modal keeps the focus inside node while it is shown and gives it back afterwards. The element marked
// data-autofocus gets it first, otherwise node itself. Node needs tabindex="-1" and aria-modal="true".
export function modal(node: HTMLElement, options: Options) {
  return open(node, options, true);
}

// overlay is modal for what does not hold the focus: a menu, a popover, a panel beside the page. Escape closes it
// when it is the one on top, and the focus goes back to what opened it. Where the focus goes first is its own matter.
export function overlay(node: HTMLElement, options: Options) {
  return open(node, options, false);
}

function open(node: HTMLElement, options: Options, trap: boolean) {
  const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  const layer: Layer = { node, onescape: options.onescape, trap };
  if (!layers.length) window.addEventListener('keydown', keydown, true);
  layers.push(layer);
  if (trap) (node.querySelector<HTMLElement>('[data-autofocus]:not(:disabled)') ?? node).focus();

  return {
    update(next: Options) { layer.onescape = next.onescape; },
    destroy() {
      layers.splice(layers.indexOf(layer), 1);
      if (!layers.length) window.removeEventListener('keydown', keydown, true);
      // The page may put the focus somewhere better, and the opener may be gone with what was closed.
      void tick().then(() => {
        const lost = !document.activeElement || document.activeElement === document.body || !document.activeElement.isConnected;
        if (lost && opener?.isConnected) opener.focus();
      });
    }
  };
}
