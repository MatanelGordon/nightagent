import { tick } from 'svelte';

type Options = { onescape: () => void };
type Layer = Options & { node: HTMLElement };

// The open sheets and dialogs, the one on top last. Only that one answers the keyboard.
const layers: Layer[] = [];
const reachable = 'a[href], button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled), summary, [tabindex="0"]';

function keydown(event: KeyboardEvent) {
  const top = layers.at(-1);
  if (!top) return;
  const target = event.target instanceof Element ? event.target : null;
  // A modal outside this stack handles its own keys.
  const other = target?.closest('[aria-modal="true"]');
  if (other && !layers.some((layer) => layer.node === other)) return;
  if (event.key === 'Escape') {
    event.preventDefault();
    event.stopImmediatePropagation();
    top.onescape();
    return;
  }
  if (event.key !== 'Tab') return;
  const stops = [...top.node.querySelectorAll<HTMLElement>(reachable)].filter(element =>
    element.tabIndex >= 0 && !element.closest('[hidden], [inert]') &&
    (typeof element.checkVisibility !== 'function' || element.checkVisibility()) &&
    getComputedStyle(element).display !== 'none' && getComputedStyle(element).visibility !== 'hidden' &&
    (!element.closest('details:not([open])') || element.matches('summary')));
  const first = stops[0] ?? top.node, last = stops.at(-1) ?? top.node;
  const active = document.activeElement;
  const outside = !top.node.contains(active);
  if (event.shiftKey ? outside || active === first || active === top.node : outside || active === last) {
    event.preventDefault();
    (event.shiftKey ? last : first).focus();
  }
}

// modal keeps the focus inside node while it is shown and gives it back afterwards. The element marked
// data-autofocus gets it first, otherwise node itself. Node needs tabindex="-1" and aria-modal="true".
export function modal(node: HTMLElement, options: Options) {
  const opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  const layer: Layer = { node, onescape: options.onescape };
  if (!layers.length) window.addEventListener('keydown', keydown, true);
  layers.push(layer);
  (node.querySelector<HTMLElement>('[data-autofocus]:not(:disabled)') ?? node).focus();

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
