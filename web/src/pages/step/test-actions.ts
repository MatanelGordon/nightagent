import { screen, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';

// moreActions opens the menu behind the three dots of the step page and returns its entries by name.
export async function moreActions() {
  await userEvent.setup().click(screen.getByRole('button', { name: 'More actions' }));
  return within(screen.getByRole('menu', { name: 'More actions' }));
}
