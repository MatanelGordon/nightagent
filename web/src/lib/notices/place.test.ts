import { afterEach, describe, expect, it, vi } from 'vitest';
import { clamp, EDGE, floor, freeStep, home, STEP, stepped, view } from './place';

const box = { width: 300, height: 120 };
const wide = { x: 0, y: 0, width: 1414, height: 900 };

afterEach(() => { vi.unstubAllGlobals(); document.body.replaceChildren(); });

describe('the place of a message box', () => {
  it.each([
    ['left', { x: -500, y: 200 }, { x: EDGE, y: 200 }],
    ['top', { x: 200, y: -500 }, { x: 200, y: EDGE }],
    ['right', { x: 5_000, y: 200 }, { x: 1414 - EDGE - 300, y: 200 }],
    ['bottom', { x: 200, y: 5_000 }, { x: 200, y: 900 - EDGE - 120 }]
  ])('stops at the %s edge', (_edge, to, at) => {
    expect(clamp(to, box, wide)).toEqual(at);
  });

  it('leaves a place in sight alone, in whole pixels', () => {
    expect(clamp({ x: 200.4, y: 99.6 }, box, wide)).toEqual({ x: 200, y: 100 });
  });

  it('comes back into a window that became smaller', () => {
    const at = clamp({ x: 1_100, y: 700 }, box, wide);
    expect(clamp(at, box, { x: 0, y: 0, width: 390, height: 844 })).toEqual({ x: 82, y: 700 });
    expect(clamp(at, box, { x: 0, y: 0, width: 844, height: 390 })).toEqual({ x: 536, y: 262 });
  });

  it('keeps the title bar in a view smaller than the box', () => {
    expect(clamp({ x: 400, y: 400 }, box, { x: 0, y: 0, width: 120, height: 80 })).toEqual({ x: EDGE, y: EDGE });
  });

  it('follows the part of the window that is in sight', () => {
    const zoomed = { x: 500, y: 300, width: 400, height: 250 };
    expect(clamp({ x: 0, y: 0 }, box, zoomed)).toEqual({ x: 508, y: 308 });
    expect(clamp({ x: 5_000, y: 5_000 }, box, zoomed)).toEqual({ x: 592, y: 422 });
  });

  it('measures the visual viewport, and the window where there is none', () => {
    vi.stubGlobal('visualViewport', { offsetLeft: 3, offsetTop: 4, width: 390, height: 500 });
    expect(view()).toEqual({ x: 3, y: 4, width: 390, height: 500 });
    vi.stubGlobal('visualViewport', null);
    expect(view()).toEqual({ x: 0, y: 0, width: window.innerWidth, height: window.innerHeight });
  });

  it('begins at the left edge of the page, above the Save bar', () => {
    expect(home(box, wide)).toEqual({ x: 16, y: 620 });
    const main = document.createElement('main');
    main.id = 'main';
    main.getBoundingClientRect = () => ({ left: 232 }) as DOMRect;
    document.body.append(main);
    expect(home(box, wide)).toEqual({ x: 248, y: 620 });
  });

  const bar = (top: number, size = { width: 390, height: 64 }, attribute = true, position = 'fixed') => {
    const element = document.createElement('div');
    if (attribute) element.setAttribute('data-notice-floor', '');
    element.style.position = position;
    element.getBoundingClientRect = () => ({ top, bottom: top + size.height, ...size }) as DOMRect;
    document.body.append(element);
  };
  const phone = { x: 0, y: 0, width: 390, height: 844 };

  it('stands above a marked bar with room for three more boxes', () => {
    bar(780);
    expect(floor(phone)).toBe(780);
    expect(home(box, phone).y).toBe(780 - 3 * STEP.y - box.height);
  });

  it('takes no notice of a marked bar that is not shown', () => {
    bar(780, { width: 0, height: 0 });
    bar(900);
    bar(-100);
    bar(700, { width: 390, height: 64 }, false);
    expect(floor(phone)).toBe(844 - 64);
    expect(home(box, phone).y).toBe(844 - 64 - 3 * STEP.y - box.height);
  });

  it('begins inside a low view with a bar, so that the boxes that follow keep a place of their own', () => {
    const low = { x: 0, y: 0, width: 512, height: 288 };
    bar(154);
    const start = home(box, low);
    expect(start.y).toBe(EDGE);
    const taken: Array<{ x: number; y: number }> = [];
    for (const step of [0, 1, 2, 3]) {
      expect(freeStep(start, box, low, taken)).toBe(step);
      taken.push(clamp(stepped(start, step), box, low));
    }
    expect(home(box, { ...low, y: 40 }).y).toBe(40 + EDGE);
  });

  it('takes no notice of a marked row that scrolls with its sheet, and counts one that sticks', () => {
    bar(700, { width: 390, height: 64 }, true, 'static');
    expect(floor(phone)).toBe(844 - 64);
    bar(740, { width: 390, height: 64 }, true, 'sticky');
    expect(floor(phone)).toBe(740);
  });

  it('takes the highest of two bars', () => {
    bar(780);
    bar(710);
    expect(floor(phone)).toBe(710);
  });

  it('leaves the lower edge of the view 64 px below where a page without a bar puts it', () => {
    expect(floor(wide)).toBe(900 - 64);
  });

  it('steps down from a box that is in the way and shows every title bar', () => {
    const from = { x: 100, y: 100 };
    const taken = [from];
    expect(freeStep(from, box, wide, [])).toBe(0);
    for (const step of [1, 2, 3]) {
      expect(freeStep(from, box, wide, taken)).toBe(step);
      taken.push(stepped(from, step));
    }
    expect(freeStep(from, box, wide, [{ x: 100 + box.width, y: 100 }])).toBe(0);
  });

  it('steps up where there is no room below', () => {
    const corner = clamp({ x: 5_000, y: 5_000 }, box, wide);
    expect(freeStep(corner, box, wide, [corner])).toBe(-1);
    expect(clamp(stepped(corner, -1), box, wide)).toEqual({ x: corner.x - STEP.x, y: corner.y - STEP.y });
  });

  it('still answers when no place is free', () => {
    const tiny = { x: 0, y: 0, width: 120, height: 80 };
    expect(freeStep({ x: 0, y: 0 }, box, tiny, [{ x: EDGE, y: EDGE }])).toBe(0);
  });

  describe('with boxes that started at another place', () => {
    const small = { x: 0, y: 0, width: 390, height: 844 };
    const wideBox = { width: 326, height: 150 };
    const usual = { x: 16, y: 464 };

    it('leaves the title bar of the older box in sight on a phone, where the older one stands lower', () => {
      const older = { x: 16, y: 534 };
      // Step 3 would stand 26 px below the older box and cut into its title bar; three steps up clears the box.
      expect(freeStep(usual, wideBox, small, [older], [0])).toBe(-3);
      const at = clamp(stepped(usual, -3), wideBox, small);
      expect(at.y + wideBox.height).toBeLessThanOrEqual(older.y);
      // With 32 px of room the step below is the first that fits.
      expect(freeStep(usual, wideBox, small, [{ x: 16, y: 528 }], [0])).toBe(3);
    });

    it('never takes a step that an open box holds at the same starting place', () => {
      expect(freeStep(usual, wideBox, small, [], [0])).toBe(1);
      expect(freeStep(usual, wideBox, small, [], [0, 1, 2])).toBe(3);
    });

    it('takes a step above a box when none below leaves its title bar in sight', () => {
      const older = { x: 16, y: 534 };
      expect(freeStep(usual, wideBox, small, [older], [0, 3])).toBe(-3);
    });

    it('falls back to the old rule: free steps that keep STEP.y away from every box', () => {
      // Each free step covers a title bar, so the first free step that is STEP.y away from every box wins.
      const others = [{ x: 16, y: 480 }, { x: 16, y: 530 }];
      expect(freeStep(usual, wideBox, small, others, [3, -3])).toBe(-1);
    });

    it('falls back to the first step that is not held, then to 0', () => {
      const tiny = { x: 0, y: 0, width: 120, height: 80 };
      const at = { x: EDGE, y: EDGE };
      expect(freeStep({ x: 0, y: 0 }, box, tiny, [at], [0])).toBe(1);
      expect(freeStep({ x: 0, y: 0 }, box, tiny, [at], [0, 1, 2, 3, -1, -2, -3])).toBe(0);
    });
  });
});
