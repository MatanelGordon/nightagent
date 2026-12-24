// For tests: real steps in the browser's history, each awaited until the page was told.
function step(take: () => void): Promise<void> {
  return new Promise((resolve) => {
    window.addEventListener('popstate', () => { setTimeout(resolve); }, { once: true });
    window.addEventListener('hashchange', () => { setTimeout(resolve); }, { once: true, capture: true });
    take();
  });
}

export async function visit(...hashes: string[]) {
  for (const hash of hashes) if (window.location.hash !== hash) await step(() => { window.location.hash = hash; });
}
export const goBack = () => step(() => window.history.back());
export const goForward = () => step(() => window.history.forward());
