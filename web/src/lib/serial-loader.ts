export type SerialLoader = {
  run: (operation: () => Promise<void>, polling?: boolean) => Promise<void>;
  reset: () => void;
};

export function createSerialLoader(): SerialLoader {
  let active: Promise<void> | null = null;

  function run(operation: () => Promise<void>, polling = false): Promise<void> {
    const previous = active;
    if (polling && previous) return previous;
    const current = (async () => {
      if (previous) {
        try { await previous; }
        catch { /* The caller of that load receives its failure; the next load must still run. */ }
      }
      await operation();
    })();
    active = current;
    return current.finally(() => { if (active === current) active = null; });
  }

  return { run, reset: () => { active = null; } };
}
