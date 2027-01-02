// Wheel, trackpad, mouse and finger on the home. Everything ends as a push or a drag of the orbit.
import type { Stage } from '../contracts';

export const CLICK = 6; // px: under this a press is a click on a word

export type Hooks = { stage(): Stage | null; active(): boolean; nudges(): boolean };
type Held = { id: number; x: number; startX: number; startY: number; time: number; speed: number; moved: boolean };

const clamp = (value: number, low: number, high: number) => Math.max(low, Math.min(high, value));
// The push of one wheel event: lines and pages count more than pixels, and the larger axis wins.
export function wheelPush(deltaX: number, deltaY: number, deltaMode: number): number {
  const unit = deltaMode === 1 ? 33 : deltaMode === 2 ? 400 : 1;
  return clamp((Math.abs(deltaX) > Math.abs(deltaY) ? deltaX : deltaY) * unit * 0.0075, -1.6, 1.6);
}
export const isDrag = (dx: number, dy: number): boolean => Math.hypot(dx, dy) >= CLICK;
// The speed of a drag follows the finger with some memory.
export const smoothSpeed = (speed: number, pixels: number, seconds: number): number => speed + (pixels / Math.max(0.004, seconds) - speed) * 0.35;
export const tilt = (distance: number): number => clamp(distance * 0.0016, -0.3, 0.3);

export function listen(room: HTMLElement, { stage, active, nudges }: Hooks): () => void {
  let held: Held | null = null;
  const on = <K extends keyof HTMLElementEventMap>(type: K, run: (event: HTMLElementEventMap[K]) => void, options?: AddEventListenerOptions) => {
    room.addEventListener(type, run as EventListener, options);
    return () => room.removeEventListener(type, run as EventListener, options);
  };
  const release = (event: PointerEvent) => {
    if (!held || event.pointerId !== held.id) return;
    const live = stage();
    if (held.moved) {
      // A finger that rested before it let go throws nothing.
      if (event.timeStamp - held.time > 90) live?.drag(0, 0);
      live?.grab(false);
      live?.lean(0, 0);
      room.dataset.dragged = '';
      setTimeout(() => delete room.dataset.dragged, 0);
    }
    delete room.dataset.dragging;
    held = null;
  };

  const offs = [
    on('wheel', (event) => {
      const live = stage();
      if (event.ctrlKey || !active() || !live) return; // Ctrl and wheel is the browser's zoom.
      event.preventDefault();
      live.touch();
      live.push(wheelPush(event.deltaX, event.deltaY, event.deltaMode));
    }, { passive: false }),

    on('pointerdown', (event) => {
      const live = stage();
      if (event.button || !event.isPrimary || !active() || !live || (event.target as Element | null)?.closest?.('[data-still]')) return;
      held = { id: event.pointerId, x: event.clientX, startX: event.clientX, startY: event.clientY, time: event.timeStamp, speed: 0, moved: false };
      live.touch();
    }),

    on('pointermove', (event) => {
      const live = stage();
      if (!live || !active()) return;
      if (!held) {
        if (event.pointerType !== 'mouse') return;
        live.touch();
        live.lean((event.clientX / innerWidth - 0.5) * -0.07, (event.clientY / innerHeight - 0.5) * 0.12);
        // Near a word the orbit stays calm: nobody should have to chase what they want to press.
        if (nudges() && !live.near(event.clientX, event.clientY)) live.push(event.movementX * 0.0016);
        return;
      }
      if (event.pointerId !== held.id) return;
      if (!held.moved && !isDrag(event.clientX - held.startX, event.clientY - held.startY)) return;
      if (!held.moved) {
        held.moved = true; held.x = event.clientX; held.time = event.timeStamp;
        room.setPointerCapture?.(held.id);
        room.dataset.dragging = '';
        live.grab(true);
        return;
      }
      const pixels = event.clientX - held.x;
      held.speed = smoothSpeed(held.speed, pixels, (event.timeStamp - held.time) / 1000);
      held.x = event.clientX; held.time = event.timeStamp;
      live.touch();
      live.drag(pixels, held.speed);
      live.lean(0, tilt(event.clientY - held.startY));
    }),

    on('pointerup', release), on('pointercancel', release),
    // The click that ends a drag must not open the word under the pointer.
    on('click', (event) => { if (room.dataset.dragged === undefined) return; event.stopPropagation(); event.preventDefault(); }, { capture: true })
  ];

  return () => offs.forEach((off) => off());
}
