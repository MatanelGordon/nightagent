import { describe, expect, it, vi } from 'vitest';
import type { Stage } from '../contracts';
import { CLICK, isDrag, listen, smoothSpeed, tilt, wheelPush } from './input';

const fakeStage = () => ({ touch: vi.fn(), push: vi.fn(), drag: vi.fn(), grab: vi.fn(), lean: vi.fn(), near: vi.fn(() => false) }) as unknown as Stage & Record<string, ReturnType<typeof vi.fn>>;

describe('pure parts', () => {
  it('turns wheel deltas into a capped push, by the larger axis and the unit', () => {
    expect(wheelPush(0, 100, 0)).toBeCloseTo(0.75);
    expect(wheelPush(-200, 10, 0)).toBeCloseTo(-1.5);
    expect(wheelPush(0, 10000, 0)).toBe(1.6);
    expect(wheelPush(0, -3, 1)).toBeCloseTo(-0.7425);
    expect(wheelPush(0, 1, 2)).toBe(1.6); // a page is capped too
  });
  it('tells a click from a drag at 6 px', () => {
    expect(isDrag(CLICK - 1, 0)).toBe(false);
    expect(isDrag(3, 5.2)).toBe(true);
    expect(isDrag(0, CLICK)).toBe(true);
  });
  it('smooths speed and caps the tilt', () => {
    expect(smoothSpeed(0, 10, 0.01)).toBeCloseTo(350);
    expect(smoothSpeed(0, 10, 0)).toBeCloseTo(875); // a zero time still counts as 4 ms
    expect(tilt(1000)).toBe(0.3);
    expect(tilt(-1000)).toBe(-0.3);
  });
});

describe('listen', () => {
  it('pushes the orbit on a wheel only while active, and leaves Ctrl and wheel alone', () => {
    const room = document.createElement('div'), stage = fakeStage();
    let active = true;
    const off = listen(room, { stage: () => stage, active: () => active, nudges: () => false });
    const wheel = (init: WheelEventInit) => { const event = new WheelEvent('wheel', { cancelable: true, ...init }); room.dispatchEvent(event); return event; };
    expect(wheel({ deltaY: 100 }).defaultPrevented).toBe(true);
    expect(stage.push).toHaveBeenCalledTimes(1);
    expect(wheel({ deltaY: 100, ctrlKey: true }).defaultPrevented).toBe(false);
    active = false;
    expect(wheel({ deltaY: 100 }).defaultPrevented).toBe(false);
    expect(stage.push).toHaveBeenCalledTimes(1);
    off();
    active = true;
    wheel({ deltaY: 100 });
    expect(stage.push).toHaveBeenCalledTimes(1);
  });
  it('does nothing without a stage', () => {
    const room = document.createElement('div');
    listen(room, { stage: () => null, active: () => true, nudges: () => true });
    expect(room.dispatchEvent(new WheelEvent('wheel', { deltaY: 5, cancelable: true }))).toBe(true);
  });
});
