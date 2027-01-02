import { get } from 'svelte/store';
import { fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { dismiss, notices } from '../../../lib/notices';
import type { QueueEntry, QueueState } from '../../../lib/queue';
import { json as projectJSON, project } from '../../projects/project-test-data';
import AddPrompt from './AddPrompt.svelte';
import { api, confirmTiming, empty, history, json, nextNight, props, queued, sent, share, tail, waiting } from './test-fixtures';

const shop = project('shop', 'Web shop', '/srv/work/shop');
const blog = project('blog', 'Blog', '/srv/work/blog');
const inText = (id: string) => `---\nproject: ${id}\n---\n# Next\n`;
const select = () => screen.getByRole('combobox', { name: 'Where it works' });
const picked = async (label: string) => { await userEvent.setup().selectOptions(select(), label); };
const settle = () => waitFor(() => expect(screen.getByRole('status', { name: 'When it starts' })).not.toHaveTextContent('Checking'));
const dryRuns = () => sent('POST', '/api/queue').filter((body) => body.dry_run);
const realAdds = () => sent('POST', '/api/queue').filter((body) => !body.dry_run);
const projectReads = () => vi.mocked(fetch).mock.calls.filter(([url, init]) => new URL(String(url)).pathname === '/api/projects' && (!init?.method || init.method === 'GET')).length;

type Serve = {
  projects?: unknown[]; texts?: Record<string, Response | Promise<Response>>; queue?: (body: Record<string, unknown>) => Response | Promise<Response> | undefined;
  waiting?: unknown; runs?: Response; history?: Record<string, unknown>;
};
// serve answers what the page asks of the service, and Add a prompt's own questions the way api() does.
function serve({ projects = [shop, blog], texts = {}, queue, waiting: list, runs, history: detail }: Serve = {}) {
  const normal = api();
  vi.mocked(fetch).mockImplementation(async (input, init) => {
    const url = new URL(String(input));
    const method = init?.method ?? 'GET';
    if (url.pathname === '/api/projects' && method === 'GET') return projectJSON({ items: projects, machines: [], managed_root: '/home/night/projects', disk: null, issue: null });
    const text = texts[decodeURIComponent(url.pathname.replace('/api/prompts/', ''))];
    if (url.pathname.startsWith('/api/prompts/') && method === 'PUT') return json({ name: decodeURIComponent(url.pathname.replace('/api/prompts/', '')) });
    if (url.pathname.startsWith('/api/prompts/') && method === 'GET') return text ? (await text).clone() : json({ name: 'next.md', content: '# Next\n' });
    if (url.pathname.endsWith('/api/queue') && method === 'POST') {
      const answer = queue?.(JSON.parse(String(init?.body)));
      if (answer) return answer;
    }
    if (url.pathname.endsWith('/api/runs') && method === 'POST' && runs) return runs;
    if (url.pathname.endsWith('/api/queue/waiting') && list) return json(list);
    const found = detail && url.pathname.endsWith(`/api/history/${history[0].run}/${history[0].step}`);
    return found ? json({ ...history[0], ...detail }) : normal(input, init);
  });
}
const answer = (more: Record<string, unknown> = {}) => (body: Record<string, unknown>) => json({ entry: { ...tail, when: { code: 'hours', at: nextNight.at } }, queue: queued, ...more }, body.dry_run ? 200 : 201);

const view = (more: Record<string, unknown> = {}) => render(AddPrompt, { props: props({ queue: empty, params: { name: 'next.md' }, sources: [share], ...more }) });

describe('AddPrompt with a project', () => {
  beforeEach(() => {
    location.hash = '#prompts/add';
    vi.stubGlobal('ResizeObserver', class { observe() {} unobserve() {} disconnect() {} });
    vi.stubGlobal('fetch', vi.fn());
    serve();
  });
  afterEach(() => {
    for (const notice of get(notices)) dismiss(notice.id);
    vi.unstubAllGlobals();
  });

  it('shows the picker only once a prompt is chosen, as a panel without a number or a heading', async () => {
    view({ params: {} });
    expect(screen.queryByRole('combobox', { name: 'Where it works' })).toBeNull();
    expect(projectReads()).toBe(0);
    await userEvent.setup().click(screen.getByRole('button', { name: 'Upload' }));
    await userEvent.setup().upload(await screen.findByLabelText('Choose a Markdown file'), new File(['# Go'], 'go.md'));
    const box = (await screen.findByRole('combobox', { name: 'Where it works' })).closest('.panel')!;
    expect(box).toHaveClass('mt-4', 'px-4', 'py-3');
    expect(within(box as HTMLElement).queryByRole('heading')).toBeNull();
    expect(box.textContent).not.toMatch(/^\d/);
    expect(screen.getAllByRole('heading', { level: 3 }).map((heading) => heading.textContent)).not.toContain('Where it works');
    expect(box.compareDocumentPosition(screen.getByRole('heading', { name: 'When it runs' })) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it('sends no project while none is chosen', async () => {
    view();
    await screen.findByRole('combobox', { name: 'Where it works' });
    await settle();
    expect(dryRuns().at(-1)).toMatchObject({ source: '', file: 'next.md', new_chain: true });
    expect(dryRuns().at(-1)).not.toHaveProperty('project');
    await userEvent.setup().click(screen.getByRole('button', { name: 'Add to queue' }));
    await waitFor(() => expect(realAdds()).toHaveLength(1));
    expect(realAdds()[0]).toMatchObject({ source: '', file: 'next.md', new_chain: true });
    expect(realAdds()[0]).not.toHaveProperty('project');
  });

  it('asks NightAgent again with the choice, then adds with it', async () => {
    const user = userEvent.setup();
    const { props: shown } = { props: props() };
    view({ ondone: shown.ondone });
    await screen.findByRole('option', { name: 'Web shop' });
    await picked('Web shop');
    await waitFor(() => expect(dryRuns().at(-1)).toMatchObject({ project: { use: 'project', id: 'shop' } }));
    await settle();
    await user.click(screen.getByRole('button', { name: 'Add to queue' }));
    await waitFor(() => expect(realAdds()).toHaveLength(1));
    expect(realAdds()[0]).toMatchObject({ source: '', file: 'next.md', new_chain: true, project: { use: 'project', id: 'shop' } });
  });

  it('sends the choice with Run now', async () => {
    const user = userEvent.setup();
    view();
    await screen.findByRole('option', { name: 'Blog' });
    await picked('Blog');
    await confirmTiming(user, 'Run now');
    await waitFor(() => expect(sent('POST', '/api/runs')).toEqual([{ source: '', file: 'next.md', project: { use: 'project', id: 'blog' } }]));
  });

  it('sends nothing more with Run now without a choice', async () => {
    view();
    await screen.findByRole('combobox', { name: 'Where it works' });
    await confirmTiming(userEvent.setup(), 'Run now');
    await waitFor(() => expect(sent('POST', '/api/runs')).toEqual([{ source: '', file: 'next.md' }]));
  });

  it('sends the choice for a step of an old run and for several steps, and only with a choice', async () => {
    const user = userEvent.setup();
    const one = render(AddPrompt, { props: props({ params: { run: history[0].run, steps: history[0].step } }) });
    await screen.findByRole('option', { name: 'Web shop' });
    await settle();
    expect(dryRuns().at(-1)).not.toHaveProperty('project');
    await picked('Web shop');
    await waitFor(() => expect(dryRuns().at(-1)).toMatchObject({ history: { run: history[0].run, step: history[0].step }, project: { use: 'project', id: 'shop' } }));
    one.unmount();
    const steps = history.map((item) => item.step).join(',');
    render(AddPrompt, { props: props({ params: { run: history[0].run, steps } }) });
    await screen.findByRole('option', { name: 'Blog' });
    await user.selectOptions(select(), 'Blog');
    await waitFor(() => expect(dryRuns().at(-1)).toMatchObject({ history_steps: { run: history[0].run, steps: history.map((item) => item.step) }, project: { use: 'project', id: 'blog' } }));
  });

  it('keeps the choice beside the prompt and says so, and says that a draft does not keep it', async () => {
    const user = userEvent.setup();
    view();
    await screen.findByRole('option', { name: 'Web shop' });
    const kept = 'This choice is kept beside the prompt and not in its text. Save draft and Put back do not keep it.';
    expect(screen.queryByText(kept)).toBeNull();
    await user.click(await screen.findByRole('radio', { name: 'Save draft' }));
    expect(screen.getByText(/^Nothing runs it until you choose when\./)).not.toHaveTextContent('The project chosen here is not kept.');
    await picked('Web shop');
    expect(screen.getByText(kept)).toBeVisible();
    expect(screen.getByText(/^Nothing runs it until you choose when\./)).toHaveTextContent('The project chosen here is not kept.');
    await user.click(screen.getByRole('radio', { name: /Add to queue|When working hours open/ }));
    expect(screen.getByText(/^Nothing runs it until you choose when\./)).not.toHaveTextContent('The project chosen here is not kept.');
  });

  it('puts the draft sentence after the place of a kept prompt', async () => {
    const user = userEvent.setup();
    render(AddPrompt, { props: props({ params: { run: history[0].run, steps: history[0].step } }) });
    await screen.findByRole('option', { name: 'Web shop' });
    await picked('Web shop');
    await user.click(screen.getByRole('radio', { name: 'Save draft' }));
    expect(screen.getByText(/^Nothing runs it until you choose when\./)).toHaveTextContent('It goes back to where it came from. The project chosen here is not kept.');
  });

  describe('what the prompt says', () => {
    it('reads the text that was written', async () => {
      render(AddPrompt, { props: props({ queue: empty, sources: [share] }) });
      await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Go' } });
      await fireEvent.input(screen.getByLabelText('Prompt text'), { target: { value: inText('shop') } });
      await screen.findByRole('option', { name: 'As the prompt says: Web shop' });
      await fireEvent.input(screen.getByLabelText('Prompt text'), { target: { value: '# Plain' } });
      await waitFor(() => expect(screen.queryByRole('option', { name: /As the prompt says/ })).toBeNull());
      expect(select()).toHaveValue('none');
    });

    it('keeps the choice while the text is written, and sends it when it is saved and added', async () => {
      const user = userEvent.setup();
      render(AddPrompt, { props: props({ queue: empty, sources: [share] }) });
      await fireEvent.input(screen.getByLabelText('Name'), { target: { value: 'Go' } });
      await fireEvent.input(screen.getByLabelText('Prompt text'), { target: { value: '# Plain' } });
      await screen.findByRole('option', { name: 'Blog' });
      await picked('Blog');
      await fireEvent.input(screen.getByLabelText('Prompt text'), { target: { value: '# Plain more' } });
      expect(select()).toHaveValue('id:blog');
      await settle();
      await waitFor(() => expect(screen.getByRole('button', { name: 'Add to queue' })).toBeEnabled());
      await user.click(screen.getByRole('button', { name: 'Add to queue' }));
      await waitFor(() => expect(realAdds()).toHaveLength(1));
      expect(realAdds()[0]).toMatchObject({ file: 'Go.md', project: { use: 'project', id: 'blog' } });
    });

    it('reads an uploaded file', async () => {
      const user = userEvent.setup();
      view({ params: {} });
      await user.click(screen.getByRole('button', { name: 'Upload' }));
      await user.upload(await screen.findByLabelText('Choose a Markdown file'), new File([inText('shop')], 'go.md'));
      await screen.findByRole('option', { name: 'As the prompt says: Web shop' });
    });

    it('reads the waiting file once it is there, and does not know before', async () => {
      let answer!: (response: Response) => void;
      serve({ texts: { 'next.md': new Promise<Response>((done) => { answer = done; }) } });
      view();
      expect(await screen.findByRole('option', { name: 'As the prompt says' })).toBeVisible();
      answer(json({ name: 'next.md', content: inText('shop') }));
      await screen.findByRole('option', { name: 'As the prompt says: Web shop' });
    });

    it('shows no error when the waiting file cannot be read', async () => {
      serve({ texts: { 'next.md': Promise.resolve(json({ error: 'down', code: 'x' }, 500)) } });
      view();
      expect(await screen.findByRole('option', { name: 'As the prompt says' })).toBeVisible();
      await settle();
      expect(screen.queryByRole('alert')).toBeNull();
    });

    it('drops a late text of a file that is not chosen any more', async () => {
      const user = userEvent.setup();
      let late!: (response: Response) => void;
      serve({
        texts: { 'next.md': new Promise<Response>((done) => { late = done; }), 'other.md': Promise.resolve(json({ name: 'other.md', content: '# Plain' })) },
        waiting: { ...waiting, items: [...waiting.items, { ...waiting.items[0], name: 'other.md' }] }
      });
      view();
      await screen.findByRole('option', { name: 'As the prompt says' });
      await user.click(screen.getByRole('button', { name: 'Change' }));
      await user.click(await screen.findByRole('option', { name: /other\.md/ }));
      await waitFor(() => expect(select()).toHaveValue('none'));
      late(json({ name: 'next.md', content: inText('blog') }));
      await settle();
      expect(screen.queryByRole('option', { name: /As the prompt says/ })).toBeNull();
      expect(select()).toHaveValue('none');
    });

    it('takes the project of a step of an old run, and the edited text when it names another', async () => {
      serve({ history: { project: { id: 'shop', name: 'Web shop' } } });
      render(AddPrompt, { props: props({ params: { run: history[0].run, steps: history[0].step }, initialHistoryContent: history[0].content }) });
      await screen.findByRole('option', { name: 'As in that run: Web shop' });
      const editor = await screen.findByLabelText('Prompt text');
      await fireEvent.input(editor, { target: { value: inText('blog') } });
      await screen.findByRole('option', { name: 'As the prompt says: Blog' });
      await fireEvent.input(editor, { target: { value: `${history[0].content}\nMore.` } });
      await screen.findByRole('option', { name: 'As in that run: Web shop' });
    });

    it('does not read a second time what the list of kept prompts read', async () => {
      render(AddPrompt, { props: props({ params: { run: history[0].run, steps: history[0].step } }) });
      await screen.findByRole('option', { name: 'As in that run' });
      await screen.findByText('Check the budget');
      expect(vi.mocked(fetch).mock.calls.filter(([url]) => new URL(String(url)).pathname === `/api/history/${history[0].run}/${history[0].step}`)).toHaveLength(1);
    });

    it('does not know the project of several steps', async () => {
      render(AddPrompt, { props: props({ params: { run: history[0].run, steps: history.map((item) => item.step).join(',') } }) });
      expect(await screen.findByRole('option', { name: 'As in that run' })).toBeVisible();
    });

    it('says when the text names an output_dir that a project makes useless', async () => {
      serve({ texts: { 'next.md': Promise.resolve(json({ name: 'next.md', content: '---\noutput_dir: out\n---\n# Next' })) } });
      view();
      await screen.findByRole('combobox', { name: 'Where it works' });
      await settle();
      expect(screen.queryByText(/has no effect with a project/)).toBeNull();
      await screen.findByRole('option', { name: 'Web shop' });
      await picked('Web shop');
      expect(await screen.findByText(/has no effect with a project/)).toBeVisible();
    });
  });

  describe('what NightAgent says', () => {
    it('shows the warnings of the check in the picker, and takes them away when the next answer has none', async () => {
      const user = userEvent.setup();
      serve({ queue: (body) => answer(body.project ? { warnings: ['The folder of Web shop is missing now.'] } : {})(body) });
      view();
      await screen.findByRole('option', { name: 'Web shop' });
      await picked('Web shop');
      expect(await screen.findByText('The folder of Web shop is missing now.')).toBeVisible();
      await user.selectOptions(select(), 'None: plain folder');
      await waitFor(() => expect(screen.queryByText('The folder of Web shop is missing now.')).toBeNull());
    });

    it('takes the warnings of one project away at once when another is picked', async () => {
      serve({ queue: (body) => body.project ? answer({ warnings: ['The folder of Web shop is missing now.'] })(body) : new Promise<Response>(() => undefined) });
      view();
      await screen.findByRole('option', { name: 'Web shop' });
      await picked('Web shop');
      await screen.findByText('The folder of Web shop is missing now.');
      await userEvent.setup().selectOptions(select(), 'None: plain folder');
      expect(screen.queryByText('The folder of Web shop is missing now.')).toBeNull();
    });

    it('tells the warnings of an add in the notice, with the tone of a warning', async () => {
      serve({ queue: (body) => answer(body.dry_run ? {} : { warnings: ['The folder of Web shop is missing now.'] })(body) });
      const shown = props();
      render(AddPrompt, { props: { ...shown, queue: empty, params: { name: 'next.md' }, sources: [share] } });
      await screen.findByRole('option', { name: 'Web shop' });
      await picked('Web shop');
      await settle();
      await userEvent.setup().click(screen.getByRole('button', { name: 'Add to queue' }));
      await waitFor(() => expect(shown.ondone).toHaveBeenCalled());
      const notice = get(notices).find((item) => item.key === 'add-prompt')!;
      expect(notice.tone).toBe('warning');
      expect(notice.text).toBe('next.md was added. Starts Fri 25 Dec 22:30 UTC, when working hours begin. The folder of Web shop is missing now.');
    });

    it('keeps the notice of an add as it was without warnings', async () => {
      const shown = props();
      render(AddPrompt, { props: { ...shown, queue: empty, params: { name: 'next.md' }, sources: [share] } });
      await screen.findByRole('option', { name: 'Web shop' });
      await settle();
      await userEvent.setup().click(screen.getByRole('button', { name: 'Add to queue' }));
      await waitFor(() => expect(shown.ondone).toHaveBeenCalled());
      const notice = get(notices).find((item) => item.key === 'add-prompt')!;
      expect(notice.tone).toBe('success');
      expect(notice.text).toBe('next.md was added. Starts Fri 25 Dec 22:30 UTC, when working hours begin.');
    });

    const refusal = (body: Record<string, unknown>) => body.project
      ? json({ error: 'The project shop is not there any more.', code: 'invalid_prompt', fields: { project: 'The project shop is not there any more.' } }, 422) : undefined;

    it('shows a refused project in the alert and reads the list of projects again', async () => {
      serve({ queue: refusal });
      view();
      await screen.findByRole('option', { name: 'Web shop' });
      const before = projectReads();
      await picked('Web shop');
      expect(await screen.findByRole('alert')).toHaveTextContent('The project shop is not there any more.');
      await waitFor(() => expect(projectReads()).toBe(before + 1));
    });

    it('reads the list again when the add is refused', async () => {
      serve({ queue: (body) => body.project && !body.dry_run ? refusal(body) : answer()(body) });
      view();
      await screen.findByRole('option', { name: 'Web shop' });
      await picked('Web shop');
      await settle();
      await waitFor(() => expect(screen.getByRole('button', { name: 'Add to queue' })).toBeEnabled());
      const before = projectReads();
      await userEvent.setup().click(screen.getByRole('button', { name: 'Add to queue' }));
      expect(await screen.findByRole('alert')).toHaveTextContent('The project shop is not there any more.');
      await waitFor(() => expect(projectReads()).toBe(before + 1));
    });

    it('does not read the list again for another refusal', async () => {
      serve({ queue: () => json({ error: 'Too long.', code: 'invalid_prompt', fields: { content: 'Too long.' } }, 422) });
      view();
      await screen.findByRole('alert');
      await waitFor(() => expect(projectReads()).toBe(1));
      await settle();
      expect(projectReads()).toBe(1);
    });
  });

  describe('the choice', () => {
    it('is taken back when another waiting file is chosen', async () => {
      const user = userEvent.setup();
      serve({ waiting: { ...waiting, items: [...waiting.items, { ...waiting.items[0], name: 'other.md' }] } });
      view();
      await screen.findByRole('option', { name: 'Web shop' });
      await picked('Web shop');
      expect(select()).toHaveValue('id:shop');
      await user.click(screen.getByRole('button', { name: 'Change' }));
      await user.click(await screen.findByRole('option', { name: /other\.md/ }));
      await waitFor(() => expect(select()).toHaveValue('none'));
      await waitFor(() => expect(dryRuns().at(-1)).toMatchObject({ file: 'other.md' }));
      expect(dryRuns().at(-1)).not.toHaveProperty('project');
    });

    it('is taken back when a file is uploaded over it and when another is uploaded', async () => {
      const user = userEvent.setup();
      view();
      await screen.findByRole('option', { name: 'Web shop' });
      await picked('Web shop');
      await user.click(screen.getByRole('button', { name: 'Upload' }));
      await user.upload(await screen.findByLabelText('Choose a Markdown file'), new File(['# One'], 'one.md'));
      await screen.findByText('one.md');
      await waitFor(() => expect(select()).toHaveValue('none'));
      await picked('Blog');
      await user.upload(screen.getByLabelText('Choose a Markdown file'), new File(['# Two'], 'two.md'));
      await waitFor(() => expect(dryRuns().at(-1)).toMatchObject({ name: 'two.md' }));
      expect(select()).toHaveValue('none');
      expect(dryRuns().at(-1)).not.toHaveProperty('project');
    });

    it('is gone when the choice of the prompt is cleared and the route changes', async () => {
      const shown = view();
      await screen.findByRole('option', { name: 'Web shop' });
      await picked('Web shop');
      await shown.rerender(props({ queue: empty, params: { name: 'other.md' }, sources: [share] }));
      await waitFor(() => expect(select()).toHaveValue('none'));
    });

    it('counts as a change that is asked about before leaving', async () => {
      const user = userEvent.setup();
      const shown = props();
      render(AddPrompt, { props: { ...shown, queue: empty, params: { name: 'next.md' }, sources: [share] } });
      await screen.findByRole('option', { name: 'Web shop' });
      await user.click(screen.getByRole('button', { name: 'Cancel' }));
      expect(shown.oncancel).toHaveBeenCalledOnce();
      await picked('Web shop');
      await user.click(screen.getByRole('button', { name: 'Cancel' }));
      expect(screen.getByRole('alertdialog', { name: 'Discard unsaved prompt changes?' })).toBeVisible();
      expect(shown.oncancel).toHaveBeenCalledOnce();
    });
  });

  describe('next steps', () => {
    const follower: QueueEntry = { ...tail, id: '2222222222222222', name: 'second.md', chain: 'b', label: '2b', title: 'Second', after: [tail.id] };
    const chained: QueueState = { ...queued, chains: [{ id: 'a', entries: [tail.id, follower.id] }], entries: [{ ...tail, last: false }, follower] };
    const hint = () => screen.getByRole('note', { name: 'Next steps' });

    it('keeps its words without a project and says they take turns in one project', async () => {
      render(AddPrompt, { props: props({ queue: chained, params: { name: 'next.md' }, sources: [share] }) });
      await screen.findByRole('option', { name: 'Web shop' });
      await userEvent.setup().click(screen.getAllByRole('button', { name: /Run after 1a first\.md/ })[0]);
      expect(hint()).toHaveTextContent(/Both start when it ends, side by side if a lane is free\.$/);
      await picked('Web shop');
      await waitFor(() => expect(hint()).toHaveTextContent('Both start when it ends, side by side if a lane is free and they do not work in the same project.'));
    });

    it('keeps its words in a project where prompts may work side by side', async () => {
      serve({ projects: [{ ...shop, one_at_a_time: false }] });
      render(AddPrompt, { props: props({ queue: chained, params: { name: 'next.md' }, sources: [share] }) });
      await screen.findByRole('option', { name: 'Web shop' });
      await userEvent.setup().click(screen.getAllByRole('button', { name: /Run after 1a first\.md/ })[0]);
      await picked('Web shop');
      await settle();
      expect(hint()).toHaveTextContent(/Both start when it ends, side by side if a lane is free\.$/);
    });

    it('says it too when the text of the prompt names the project', async () => {
      serve({ texts: { 'next.md': Promise.resolve(json({ name: 'next.md', content: inText('shop') })) } });
      render(AddPrompt, { props: props({ queue: chained, params: { name: 'next.md' }, sources: [share] }) });
      await userEvent.setup().click((await screen.findAllByRole('button', { name: /Run after 1a first\.md/ }))[0]);
      await waitFor(() => expect(hint()).toHaveTextContent('and they do not work in the same project.'));
    });
  });

  it('does not cancel the page when Escape closes the New project sheet', async () => {
    const user = userEvent.setup();
    const shown = props();
    render(AddPrompt, { props: { ...shown, queue: empty, params: { name: 'next.md' }, sources: [share] } });
    await screen.findByRole('option', { name: 'Web shop' });
    await user.click(screen.getByRole('button', { name: 'New project…' }));
    await screen.findByRole('dialog', { name: 'New project' });
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New project' })).toBeNull());
    expect(shown.oncancel).not.toHaveBeenCalled();
    expect(screen.queryByRole('alertdialog')).toBeNull();
  });
});
