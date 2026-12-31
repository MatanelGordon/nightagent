import { onDestroy } from 'svelte';
import { writable, type Readable } from 'svelte/store';
import { APIError } from '../api';
import { logUI } from '../uilog';

export type Tone = 'error' | 'warning' | 'success' | 'info';
export type Notice = {
  id: string;
  tone: Tone;
  text: string;
  detail?: string;
  key?: string;
  link?: { href: string; label: string };
  action?: { label: string; run: () => void };
};
export type NoticeInput = Omit<Notice, 'id'>;

type TimerState = {
  timer?: ReturnType<typeof setTimeout>;
  remaining: number;
  started: number;
};

const store = writable<Notice[]>([]);
const timers = new Map<string, TimerState>();
// How many things hold a notice open: the pointer over it, a drag, the focus in it.
const holds = new Map<string, number>();
let current: Notice[] = [];
let nextID = 1;
store.subscribe((value) => { current = value; });

export const notices: Readable<Notice[]> = { subscribe: store.subscribe };

// An error or a warning stays until the person closes it.
export const stays = (tone: Tone): boolean => tone === 'error' || tone === 'warning';

export function actionErrorDetail(caught: unknown): string | undefined {
  if (!(caught instanceof Error)) return undefined;
  const status = caught instanceof APIError
    ? caught.status
    : 'status' in caught && typeof caught.status === 'number' ? caught.status : 0;
  if (status < 400 || status > 499) return undefined;
  return caught.message.trim() || undefined;
}

function clearTimer(id: string): void {
  const state = timers.get(id);
  if (state?.timer) clearTimeout(state.timer);
  timers.delete(id);
}

function forget(id: string): void {
  clearTimer(id);
  holds.delete(id);
}

function startTimer(id: string, remaining = 6_000): void {
  clearTimer(id);
  const state: TimerState = { remaining, started: Date.now() };
  if (!holds.has(id)) state.timer = setTimeout(() => dismiss(id), remaining);
  timers.set(id, state);
}

export function notify(input: NoticeInput): string {
  const existing = input.key ? current.find((notice) => notice.key === input.key) : undefined;
  const id = existing?.id ?? `notice-${nextID++}`;
  const notice: Notice = { id, ...input };
  let removed: Notice | undefined;

  store.update((items) => {
    const next = existing
      ? items.map((item) => item.id === existing.id ? notice : item)
      : [notice, ...items];
    if (next.length <= 4) return next;
    const oldestPassing = next.findLastIndex((item) => !stays(item.tone));
    const index = oldestPassing >= 0 ? oldestPassing : next.length - 1;
    removed = next[index];
    return next.filter((_, itemIndex) => itemIndex !== index);
  });

  if (removed) forget(removed.id);
  if (stays(input.tone)) {
    clearTimer(id);
    if (input.tone === 'error' && (!existing || existing.text !== input.text || existing.tone !== 'error')) {
      logUI({ event: 'ui.notice', message: input.text });
    }
  } else if (current.some((item) => item.id === id)) {
    startTimer(id);
  }
  return id;
}

export function dismiss(id: string): void {
  forget(id);
  store.update((items) => items.filter((notice) => notice.id !== id));
}

export function resolve(key: string): void {
  const match = current.find((notice) => notice.key === key);
  if (match) dismiss(match.id);
}

export function resolveLoadsOnDestroy(...names: Array<string | (() => string)>): () => boolean {
  let active = true;
  onDestroy(() => {
    active = false;
    for (const name of names) resolve(`load:${typeof name === 'function' ? name() : name}`);
  });
  return () => active;
}

export function pause(id: string): void {
  if (!current.some((notice) => notice.id === id)) return;
  const held = holds.get(id) ?? 0;
  holds.set(id, held + 1);
  const state = timers.get(id);
  if (!state || held) return;
  if (state.timer) clearTimeout(state.timer);
  state.timer = undefined;
  state.remaining = Math.max(0, state.remaining - (Date.now() - state.started));
}

export function resume(id: string): void {
  const held = holds.get(id) ?? 0;
  if (held > 1) holds.set(id, held - 1);
  else holds.delete(id);
  const state = timers.get(id);
  if (!state || held !== 1) return;
  state.started = Date.now();
  state.timer = setTimeout(() => dismiss(id), state.remaining);
}
