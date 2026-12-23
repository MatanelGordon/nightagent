import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import ChainGraph from './ChainGraph.svelte';
import ChainNodeView from './ChainNode.svelte';
import type { ChainNode } from './types';

const nodes: ChainNode[] = [
  { id: 'one', lane: 'a', order: 0, label: '1a-budget.md', state: 'done', attempts: 1, maxAttempts: 3, duration: '6m 48s', href: '#step/run/1a-budget.md', logHref: '#step/run/1a-budget.md', reportHref: '#report/run/1a-budget.md', selectable: true },
  { id: 'two', lane: 'a', order: 1, label: '2a-follow-up.md', state: 'running', summary: 'resumed after a usage limit', attempts: 1, maxAttempts: 3 }
];
const canvasSource = readFileSync(resolve(process.cwd(), 'src/lib/flow/FlowCanvas.svelte'), 'utf8');

describe('chain flow components', () => {
  it('keeps the graph border in its container and colors the zoom controls', () => {
    expect(canvasSource).toContain('min-w-[616px] max-w-full');
    expect(canvasSource).toMatch(/\.svelte-flow__controls-button[^}]+color: var\(--color-muted\)/);
  });

  it('ChainNode exposes a full link label and selection control', async () => {
    const select = vi.fn();
    render(ChainNodeView, { id: 'one', data: { node: nodes[0], selectable: true, onselect: select }, selected: false, standalone: true });
    expect(screen.getByRole('link', { name: /1a-budget.md, chain a, done, attempt 1 of 3/i })).toHaveAttribute('href', '#step/run/1a-budget.md');
    expect(screen.getByRole('link', { name: 'Log' })).toHaveAttribute('href', '#step/run/1a-budget.md');
    expect(screen.getByRole('link', { name: 'Report' })).toHaveAttribute('href', '#report/run/1a-budget.md');
    await userEvent.setup().click(screen.getByRole('button', { name: /select 1a-budget.md/i }));
    expect(select).toHaveBeenCalledWith('one');
  });

  it('ChainNode makes only pickable steps buttons, dims the rest, and shows its chip', () => {
    const pick = { ...nodes[0], pickLabel: 'Run after 1a budget.md', selected: true, chip: 'Inbox' };
    const { unmount } = render(ChainNodeView, { id: 'one', data: { node: pick, selectable: true }, selected: false, standalone: true });
    expect(screen.getByRole('button', { name: 'Run after 1a budget.md' })).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByText('Inbox')).toBeVisible();
    unmount();
    const { container } = render(ChainNodeView, { id: 'two', data: { node: { ...nodes[0], selectable: false }, selectable: true }, selected: false, standalone: true });
    expect(screen.queryByRole('button', { name: /select|run after/i })).toBeNull();
    expect(screen.getByRole('button', { name: /cannot be picked: only the last step of a chain can/ })).toBeDisabled();
    expect(container.querySelector('article')).toHaveClass('opacity-50');
  });

  it('switches to the screen-reader List view with the keyboard', async () => {
    render(ChainGraph, { label: 'Run graph', nodes, lanes: [{ id: 'a', label: 'Chain a' }], edges: [{ id: 'edge', source: 'one', target: 'two', state: 'running' }] });
    const flow = screen.getByRole('button', { name: 'Flow' });
    flow.focus();
    await fireEvent.keyDown(flow, { key: 'ArrowRight' });
    const list = screen.getByRole('button', { name: 'List' });
    expect(list).toHaveFocus();
    expect(list).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByRole('list', { name: 'Run graph as a list' })).toBeVisible();
  });

  it('names every dependency of a joined step in the list representation', () => {
    const joined = [
      { ...nodes[0], id: 'parent-one', label: 'Parent one' },
      { ...nodes[0], id: 'parent-two', order: 1, label: 'Parent two' },
      { ...nodes[1], id: 'join', order: 2, label: 'Join results' }
    ];
    render(ChainGraph, {
      label: 'Joined run',
      nodes: joined,
      lanes: [{ id: 'a', label: 'Chain a' }],
      edges: [
        { id: 'one-join', source: 'parent-one', target: 'join' },
        { id: 'two-join', source: 'parent-two', target: 'join' }
      ],
      initialView: 'list'
    });
    const join = screen.getByRole('listitem', { name: /join results.*after parent one and parent two/i });
    expect(within(join).getByText('After Parent one and Parent two')).toBeVisible();
  });

  it('announces an empty graph and renders the lazy canvas when populated', async () => {
    const view = render(ChainGraph, { label: 'Empty run', nodes: [], lanes: [], edges: [] });
    expect(screen.getByRole('status')).toHaveTextContent('No steps in this run');
    await view.rerender({ label: 'Run graph', nodes, lanes: [{ id: 'a', label: 'Chain a' }], edges: [] });
    await waitFor(() => expect(screen.getByLabelText('Run graph flow canvas')).toBeInTheDocument());
    const vertical = screen.getByRole('list', { name: 'Run graph as a vertical flow' });
    expect(within(vertical).getByRole('list', { name: 'Chain a steps, in order' }).children).toHaveLength(2);
  });
});
