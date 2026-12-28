import { render, screen } from '@testing-library/svelte';
import { describe, expect, it } from 'vitest';
import NotFoundPage from './NotFoundPage.svelte';

describe('NotFoundPage', () => {
  it('says that no page is there and leads to the first page', () => {
    render(NotFoundPage, { title: 'Page not found' });
    expect(screen.getByRole('heading', { level: 2, name: 'Page not found' })).toBeVisible();
    expect(screen.getByRole('link', { name: 'Go to Prompts' })).toHaveAttribute('href', '#prompts');
  });
});
