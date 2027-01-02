import { render, screen } from '@testing-library/svelte';
import type { UserEvent } from '@testing-library/user-event';
import { parseHash } from '../../lib/router';
import TopBar from '../../shell/TopBar.svelte';

// The Add a prompt button is in the top bar, not in the page. This draws the real bar for the address that is
// shown and presses its link, so that a test goes the way a person does. A page that was given its params does
// not follow the address: visit the address first.
export async function pressAddPrompt(user: UserEvent) {
  const bar = render(TopBar, { route: parseHash(window.location.hash) });
  await user.click(screen.getByRole('link', { name: 'Add a prompt', exact: true }));
  bar.unmount();
}
