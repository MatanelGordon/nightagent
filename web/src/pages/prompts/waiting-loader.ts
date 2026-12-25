import { getContext, setContext } from 'svelte';
import { getWaiting, relistSource, type WaitingList } from '../../lib/queue';
import { createSerialLoader } from '../../lib/serial-loader';

export type WaitingRead = 'refresh' | 'afterWrite';

function loader(id: string) {
  const turn = createSerialLoader();
  let pending: Promise<WaitingList> | undefined;

  // Share an outstanding read. Explicit refreshes and reads after a write need a new turn.
  function read(mode?: WaitingRead) {
    if (pending && !mode) return pending;
    let list: WaitingList;
    const current = turn.run(async () => {
      if (mode === 'refresh' && id) await relistSource(id);
      list = await getWaiting(id);
    }).then(() => list).finally(() => { if (pending === current) pending = undefined; });
    pending = current;
    return current;
  }

  // A remote count only needs to refresh the service's cached listing.
  const count = () => id ? turn.run(async () => { await relistSource(id); }, true) : read();
  return { read, count };
}

// The page and its picker share one loader per source, for the lifetime of the page.
export function waitingLoaders() {
  type Loaders = Map<string, ReturnType<typeof loader>>;
  const loaders = getContext<Loaders>(waitingLoaders) ?? setContext<Loaders>(waitingLoaders, new Map());
  return (id: string) => {
    const found = loaders.get(id) ?? loader(id);
    loaders.set(id, found);
    return found;
  };
}
