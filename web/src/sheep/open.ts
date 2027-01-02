// The one way in to the sheep page: the logo calls this through a dynamic import, so nothing of the sheep is in the first load.
// The page is an overlay with a history entry of its own (not a route: routes are fetched ahead), so Back closes it.
import { mount, unmount } from 'svelte';
import SheepPage from './SheepPage.svelte';

let shown = false;

export async function openSheep(onclosed?: () => void): Promise<void> {
  if (shown) return;
  shown = true;
  const host = document.createElement('div');
  document.body.append(host);
  window.history.pushState({ ...window.history.state, nightagentSheep: true, nightagentSheepAt: window.location.href }, '', window.location.href);

  const app = mount(SheepPage, { target: host, props: { onclose: () => close(true) } });
  // Any step in the history leaves the entry and closes the page. The entry below may carry the mark too (a reload, or
  // Forward, comes back to one), so the mark does not say which it is.
  const popped = () => close(false);
  window.addEventListener('popstate', popped);

  function close(takeBack: boolean) {
    if (!shown) return;
    shown = false;
    window.removeEventListener('popstate', popped);
    void unmount(app);
    host.remove();
    onclosed?.();
    if (takeBack && window.history.state?.nightagentSheep) window.history.back();
  }
}
