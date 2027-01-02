// The logo has three actions: a click goes to the main page, a double-click or a long press opens the sheep.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { logoPress } from './logo-press';

let node: HTMLAnchorElement;
let go: ReturnType<typeof vi.fn<() => void>>;
let sheep: ReturnType<typeof vi.fn<() => void>>;
let action: { update(next: { go(): void; sheep(): void }): void; destroy(): void };

beforeEach(() => {
  vi.useFakeTimers();
  node = document.createElement('a');
  node.href = '#prompts';
  document.body.append(node);
  go = vi.fn<() => void>();
  sheep = vi.fn<() => void>();
  action = logoPress(node, { go, sheep }) as never;
});
afterEach(() => {
  action.destroy();
  node.remove();
  vi.useRealTimers();
});

const fire = (target: EventTarget, event: Event) => { target.dispatchEvent(event); return event; };
const click = (init: MouseEventInit = {}) => fire(node, new MouseEvent('click', { bubbles: true, cancelable: true, detail: 1, ...init }));
const pointer = (target: EventTarget, type: string, init: PointerEventInit = {}) =>
  fire(target, new PointerEvent(type, { bubbles: true, cancelable: true, isPrimary: true, pointerId: 1, pointerType: 'mouse', button: 0, ...init }));
const down = (init: PointerEventInit = {}) => pointer(node, 'pointerdown', init);
const up = () => pointer(window, 'pointerup');
const press = (init: PointerEventInit = {}) => { down(init); up(); click(); };

describe('a click', () => {
  it('waits for a second click, then goes once', () => {
    const event = click();
    expect(event.defaultPrevented).toBe(true);
    vi.advanceTimersByTime(299);
    expect(go).not.toHaveBeenCalled();
    vi.advanceTimersByTime(1);
    expect(go).toHaveBeenCalledOnce();
    vi.advanceTimersByTime(1000);
    expect(go).toHaveBeenCalledOnce();
    expect(sheep).not.toHaveBeenCalled();
  });

  it('goes at once for assistive technology (detail 0)', () => {
    click({ detail: 0 });
    expect(go).toHaveBeenCalledOnce();
  });

  it('is left to the browser with a modifier, or with another button', () => {
    for (const init of [{ ctrlKey: true }, { metaKey: true }, { shiftKey: true }, { altKey: true }, { button: 1 }]) {
      expect(click(init).defaultPrevented).toBe(false);
    }
    vi.advanceTimersByTime(1000);
    expect(go).not.toHaveBeenCalled();
    expect(sheep).not.toHaveBeenCalled();
  });

  it('is left alone when a handler before it took it, as the guards of the pages do', () => {
    window.addEventListener('click', (event) => event.preventDefault(), { once: true, capture: true });
    click();
    vi.advanceTimersByTime(1000);
    expect(go).not.toHaveBeenCalled();
    window.addEventListener('click', (event) => event.preventDefault(), { once: true, capture: true });
    click();
    click();
    expect(sheep).not.toHaveBeenCalled();
  });
});

describe('a double-click', () => {
  it('opens the sheep once and never goes', () => {
    click();
    click();
    expect(sheep).toHaveBeenCalledOnce();
    vi.advanceTimersByTime(1000);
    expect(go).not.toHaveBeenCalled();
  });

  it('counts when the second press is held past the window, for it is the press that started in time', () => {
    press();
    down();
    vi.advanceTimersByTime(500); // the first click would have gone by now
    up();
    click();
    expect(sheep).toHaveBeenCalledOnce();
    expect(go).not.toHaveBeenCalled();
  });

  it('is two clicks apart when the window is over', () => {
    click();
    vi.advanceTimersByTime(300);
    click();
    vi.advanceTimersByTime(300);
    expect(go).toHaveBeenCalledTimes(2);
    expect(sheep).not.toHaveBeenCalled();
  });

  it('does not lose the first click when the second press ends without a click', () => {
    click();
    down();
    vi.advanceTimersByTime(200);
    pointer(window, 'pointercancel');
    vi.advanceTimersByTime(299);
    expect(go).not.toHaveBeenCalled();
    vi.advanceTimersByTime(1);
    expect(go).toHaveBeenCalledOnce();
  });

  it('forgets the first click when the address changes meanwhile', () => {
    click();
    window.dispatchEvent(new HashChangeEvent('hashchange'));
    vi.advanceTimersByTime(1000);
    expect(go).not.toHaveBeenCalled();
    click();
    expect(sheep).not.toHaveBeenCalled();
  });
});

describe('a long press', () => {
  it('opens the sheep after 600 ms with a mouse, and swallows the click after it', () => {
    down();
    vi.advanceTimersByTime(599);
    expect(sheep).not.toHaveBeenCalled();
    vi.advanceTimersByTime(1);
    expect(sheep).toHaveBeenCalledOnce();
    up();
    const event = click();
    expect(event.defaultPrevented).toBe(true);
    vi.advanceTimersByTime(1000);
    expect(go).not.toHaveBeenCalled();
    expect(sheep).toHaveBeenCalledOnce();
  });

  it('opens the sheep with a finger, and the touchend is stopped so no mouse events reach the page below', () => {
    down({ pointerType: 'touch' });
    vi.advanceTimersByTime(600);
    expect(sheep).toHaveBeenCalledOnce();
    expect(fire(node, new Event('touchend', { bubbles: true, cancelable: true })).defaultPrevented).toBe(true);
  });

  it('leaves the touchend alone after a short touch', () => {
    down({ pointerType: 'touch' });
    up();
    expect(fire(node, new Event('touchend', { bubbles: true, cancelable: true })).defaultPrevented).toBe(false);
  });

  it('forgets a waiting first click', () => {
    click();
    down();
    vi.advanceTimersByTime(600);
    up();
    click();
    vi.advanceTimersByTime(1000);
    expect(sheep).toHaveBeenCalledOnce();
    expect(go).not.toHaveBeenCalled();
  });

  it('can be released elsewhere', () => {
    down();
    vi.advanceTimersByTime(100);
    up(); // on window, as a release outside the logo
    vi.advanceTimersByTime(1000);
    expect(sheep).not.toHaveBeenCalled();
  });

  it('does not open after a release before 600 ms, a cancel, or a move of more than 10 px', () => {
    down();
    vi.advanceTimersByTime(599);
    up();
    vi.advanceTimersByTime(1000);
    down();
    pointer(window, 'pointercancel');
    vi.advanceTimersByTime(1000);
    down({ clientX: 5, clientY: 5 });
    pointer(window, 'pointermove', { clientX: 5 + 11, clientY: 5 });
    vi.advanceTimersByTime(1000);
    expect(sheep).not.toHaveBeenCalled();
  });

  it('puts up with a move of 10 px or less', () => {
    down({ clientX: 5, clientY: 5 });
    pointer(window, 'pointermove', { clientX: 15, clientY: 5 });
    vi.advanceTimersByTime(600);
    expect(sheep).toHaveBeenCalledOnce();
  });

  it('ignores a second pointer, a right button and a press with a modifier', () => {
    down({ isPrimary: false });
    down({ button: 2 });
    down({ shiftKey: true });
    vi.advanceTimersByTime(1000);
    expect(sheep).not.toHaveBeenCalled();
  });

  it('does not swallow the click of the next, short press', async () => {
    down();
    vi.advanceTimersByTime(600);
    up();
    click();
    await vi.advanceTimersByTimeAsync(0); // the sheep are there: every real event comes in a turn of its own
    press();
    vi.advanceTimersByTime(300);
    expect(go).toHaveBeenCalledOnce();
  });

  it('stops the drag of the link, which a mouse would begin', () => {
    expect(fire(node, new Event('dragstart', { bubbles: true, cancelable: true })).defaultPrevented).toBe(true);
  });
});

describe('the menu of the link', () => {
  const menu = () => fire(node, new Event('contextmenu', { bubbles: true, cancelable: true })).defaultPrevented;

  it('is stopped while a touch or a pen is pressed, and after it opened the sheep', () => {
    down({ pointerType: 'touch' });
    expect(menu()).toBe(true);
    vi.advanceTimersByTime(600);
    up();
    expect(menu()).toBe(true);
    down({ pointerType: 'pen' });
    expect(menu()).toBe(true);
  });

  it('stays for a right-click, the menu key and a mouse, also after a long press with it', () => {
    expect(menu()).toBe(false);
    down();
    expect(menu()).toBe(false);
    vi.advanceTimersByTime(600);
    up();
    expect(menu()).toBe(false);
  });

  it('stays after a touch that was short', () => {
    down({ pointerType: 'touch' });
    up();
    expect(menu()).toBe(false);
  });
});

describe('the keyboard', () => {
  const key = (init: KeyboardEventInit) => fire(node, new KeyboardEvent('keydown', { bubbles: true, cancelable: true, key: 'Enter', ...init }));

  it('opens the sheep on Shift+Enter, once, also when the key repeats', () => {
    expect(key({ shiftKey: true }).defaultPrevented).toBe(true);
    key({ shiftKey: true, repeat: true });
    expect(sheep).toHaveBeenCalledOnce();
  });

  // Firefox sends the click of Enter on a link with detail 1, like one of the mouse: the key itself is what counts.
  it('goes at once on Enter, once while it is held, and sends no click', () => {
    expect(key({}).defaultPrevented).toBe(true);
    expect(key({ repeat: true }).defaultPrevented).toBe(true);
    expect(go).toHaveBeenCalledOnce();
    vi.advanceTimersByTime(1000);
    expect(go).toHaveBeenCalledOnce();
    expect(sheep).not.toHaveBeenCalled();
  });

  it('goes on Enter right after a long press', async () => {
    down();
    vi.advanceTimersByTime(600);
    up();
    await vi.advanceTimersByTimeAsync(0);
    key({});
    expect(go).toHaveBeenCalledOnce();
  });

  it('leaves another key or modifier alone', () => {
    expect(key({ ctrlKey: true }).defaultPrevented).toBe(false);
    expect(key({ shiftKey: true, ctrlKey: true }).defaultPrevented).toBe(false);
    expect(key({ shiftKey: true, key: 'a' }).defaultPrevented).toBe(false);
    expect(sheep).not.toHaveBeenCalled();
  });
});

describe('opening', () => {
  it('ignores every further click and key until the sheep are there', async () => {
    let there = () => {};
    sheep.mockImplementation(() => new Promise<void>((done) => { there = done; }));
    click();
    click();
    expect(click().defaultPrevented).toBe(true);
    click({ detail: 0 });
    fire(node, new KeyboardEvent('keydown', { bubbles: true, cancelable: true, key: 'Enter' }));
    vi.advanceTimersByTime(1000);
    expect(go).not.toHaveBeenCalled();
    expect(sheep).toHaveBeenCalledOnce();
    there();
    await vi.advanceTimersByTimeAsync(0);
    click();
    vi.advanceTimersByTime(300);
    expect(go).toHaveBeenCalledOnce();
  });

  it('takes a click some time after a long press as a new one, when the press brought none', async () => {
    down();
    vi.advanceTimersByTime(600);
    up(); // over the sheep page, so no click comes to the logo
    await vi.advanceTimersByTimeAsync(400);
    click();
    vi.advanceTimersByTime(300);
    expect(go).toHaveBeenCalledOnce();
  });

  it('gives the logo the focus first, so the sheep page can give it back', () => {
    const order: string[] = [];
    node.focus = vi.fn(() => { order.push('focus'); });
    sheep.mockImplementation(() => { order.push('sheep'); });
    click();
    click();
    expect(node.focus).toHaveBeenCalledWith({ preventScroll: true });
    expect(order).toEqual(['focus', 'sheep']);
  });

  it('keeps the node from selecting text, and lets a touch zoom nothing', () => {
    expect(node.style.touchAction).toBe('manipulation');
    expect(node.style.userSelect).toBe('none');
  });
});

describe('update and destroy', () => {
  it('calls the new actions after an update', () => {
    const other = vi.fn<() => void>();
    action.update({ go: other, sheep });
    click({ detail: 0 });
    expect(other).toHaveBeenCalledOnce();
    expect(go).not.toHaveBeenCalled();
  });

  it('removes every listener and clock', () => {
    click();
    down();
    action.destroy();
    vi.advanceTimersByTime(2000);
    up();
    click();
    click({ detail: 0 });
    fire(node, new KeyboardEvent('keydown', { bubbles: true, cancelable: true, key: 'Enter', shiftKey: true }));
    expect(go).not.toHaveBeenCalled();
    expect(sheep).not.toHaveBeenCalled();
    expect(click().defaultPrevented).toBe(false);
  });
});
