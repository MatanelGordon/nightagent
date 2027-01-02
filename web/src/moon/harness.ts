// For MoonApp.test.ts: what its stub page and stub home have done, and whether the page has unsaved work.
export const log: string[] = [];
export const stub: { dirty: boolean; asked: number; go: (() => void) | null } = { dirty: false, asked: 0, go: null };
