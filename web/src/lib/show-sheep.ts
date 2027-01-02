// Opens the sheep page from the logo, in either interface. It lives outside src/sheep, which the build keeps out of the
// first load. `asleep` tells a home that draws by itself to stop while the sheep cover the window.
import { notify } from './notices';

export function showSheep(asleep?: (on: boolean) => void): Promise<void> {
  asleep?.(true);
  return import('../sheep/open')
    .then((sheep) => sheep.openSheep(() => asleep?.(false)))
    .catch(() => {
      asleep?.(false);
      notify({ tone: 'error', text: 'The sheep page could not load', detail: 'NightAgent was updated, or the connection was lost.' });
    });
}
