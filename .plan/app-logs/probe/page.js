// Runs in the page. See run.cjs.

// ---- SQLite -----------------------------------------------------------------

// One worker at a time, one call at a time. The page keeps the blobs, so an ended
// worker can be filled again without the server, and calls that waited still run.
class Database {
  constructor(blobs) { this.blobs = blobs; this.calls = new Map(); this.next = 1; this.last = Promise.resolve(); this.start(); }
  start() {
    this.worker = new Worker('/sqlite-worker.js');
    this.worker.onmessage = ({ data }) => {
      const call = this.calls.get(data.call);
      this.calls.delete(data.call);
      data.error === undefined ? call.resolve(data.value) : call.reject(new Error(data.error));
    };
  }
  send(action, input) {
    return new Promise((resolve, reject) => {
      const call = this.next++;
      this.calls.set(call, { resolve, reject });
      this.worker.postMessage({ call, action, input });
    });
  }
  fill() { return this.send('fill', this.blobs); }
  query(sql, limit, timeout) {
    const run = this.last.then(() => this.run(sql, limit, timeout));
    this.last = run.catch(() => {});
    return run;
  }
  // SQLite in a worker cannot be interrupted, so the clock is here. It starts when the query does.
  async run(sql, limit, timeout) {
    let timer;
    const late = new Promise((_, reject) => { timer = setTimeout(() => reject(new Error('stopped')), timeout); });
    try {
      return await Promise.race([this.send('query', { sql, limit }), late]);
    } catch (e) {
      if (e.message !== 'stopped') throw e;
      this.worker.terminate();
      this.calls.clear();
      this.start();
      await this.fill();
      throw e;
    } finally { clearTimeout(timer); }
  }
}

// 200,000 rows of about 350 characters, as the server would send them.
function sampleBlobs(count) {
  const events = ['step.started', 'step.failed', 'step.done', 'session.tool_called', 'session.said', 'session.tool_failed', 'model.called'];
  const blobs = [];
  for (let from = 0; from < count; from += 20000) {
    const lines = [];
    for (let i = from; i < from + 20000; i++) {
      lines.push(JSON.stringify({
        ref: `s:2026-12-18_1700/${i % 12}a-step.md:${i * 412}:0`, ts: 1766080000000 + i * 137, level: i % 97 ? 'info' : 'error', event: events[i % 7],
        run: '2026-12-18_1700', step: `${i % 12}a-step.md`,
        message: `Bash: npm test --filter package-${i % 991} finished with 3 warnings and a fairly normal sentence after it, number ${i}, which goes on for a while`,
        data: { duration_ms: i % 5000, attempt: i % 4, exit_code: 0, tool: 'Bash', call: 'toolu_' + i }, bytes: 900 }) + '\n');
    }
    blobs.push(new Blob(lines));
  }
  return blobs;
}

window.probeSQLite = async () => {
  const rows = 200000, db = new Database(sampleBlobs(rows)), all = 1e6;
  const filled = await db.fill();
  const times = { ...filled.times };
  const timed = async (name, work) => { const t = performance.now(); const value = await work(); times[name] = Math.round(performance.now() - t); return value; };
  const one = async sql => (await db.query(sql, 1, 15000)).rows[0][0];
  const refusal = sql => db.query(sql, 1, 5000).then(() => 'NOT refused', e => e.message);

  await timed('count by event', () => db.query('select event, count(*) n from logs group by event order by n desc', all, 15000));
  await timed('like, nothing found', () => one("select count(*) from logs where message like '%zebra%'"));
  await timed('regexp', () => one("select count(*) from logs where message regexp 'package-9\\d\\d '"));
  await timed('average of a JSON field', () => one("select avg(data ->> 'duration_ms') from logs where event = 'step.done'"));
  const matches = await timed('filter: half of the rows, numbered', () => db.send('filter', "event like 'session.%'"));
  const jumps = [];
  for (let i = 0; i < 20; i++) {
    const t = performance.now();
    await db.send('page', { from: Math.floor(Math.random() * matches), count: 100 });
    jumps.push(performance.now() - t);
  }
  const refused = {
    plain: await refusal('delete from logs'),
    with: await refusal('with x as (select 1) delete from logs'),
    two: await refusal('select 1; delete from logs'),
    pragma: await refusal('/* x */ pragma query_only = off'),
    explain: await refusal('explain /* x */ pragma query_only = off'),
    explainPlain: await refusal('explain pragma query_only = off'),
    function: await refusal('select * from pragma_query_only(0)'),
    list: await db.send('filterBySQL', 'with x as (select 1 id) delete from logs returning id').then(() => 'NOT refused', e => e.message),
    stillOn: await one('select query_only from pragma_query_only'),
  };
  const listed = await db.send('filterBySQL', "select level, id from logs where level = 'error' order by message desc");
  const errors = await one("select count(*) from logs where level = 'error'");
  const message = await refusal('select levl from logs');
  const rowsAfter = await one('select count(*) from logs');
  const before = await one('select group_concat(id || ref) from (select id, ref from logs where id % 5000 = 0 order by id)');
  const t = performance.now();
  const endless = refusal('with recursive r(n) as (select 1 union all select n + 1 from r) select count(*) from r');
  const waiting = one('select count(*) from logs');
  await endless;
  const ms = Math.round(performance.now() - t - 5000);
  const after = await one('select group_concat(id || ref) from (select id, ref from logs where id % 5000 = 0 order by id)');
  return {
    times, rows, rowsAfter, refused, listed, errors, waited: await waiting, message, slowestJump: Math.max(...jumps), version: await one('select sqlite_version()'),
    memory: await db.send('memory'), refilled: { ms, rows: await one('select count(*) from logs'), same: before === after },
    pageWasm: await WebAssembly.compile(new Uint8Array([0, 97, 115, 109, 1, 0, 0, 0])).then(() => 'allowed', () => 'blocked') };
};

// ---- Monaco -----------------------------------------------------------------

window.probeMonaco = () => new Promise((resolve, reject) => {
  require.config({ paths: { vs: '/vs' } });
  // Without this Monaco starts a worker from a blob: address, which the policy blocks.
  self.MonacoEnvironment = { getWorker: () => new Worker('/vs/assets/editor.worker-Dpo8bqBT.js') };
  // vs/editor alone has no completion and no hover. The second module adds them.
  require(['vs/editor', 'vs/toggleHighContrast-CmI6H2gJ'], monaco => {
    const keywords = ['select', 'from', 'where', 'group', 'by', 'order', 'limit', 'and', 'or', 'like', 'with', 'as'];
    monaco.languages.register({ id: 'sqlite' });
    monaco.languages.setMonarchTokensProvider('sqlite', {
      ignoreCase: true, keywords,
      tokenizer: { root: [
        [/--.*$/, 'comment'], [/'([^']|'')*'/, 'string'], [/\d+/, 'number'],
        [/[a-z_]\w*/, { cases: { '@keywords': 'keyword', '@default': 'identifier' } }]] } });
    monaco.languages.registerCompletionItemProvider('sqlite', {
      provideCompletionItems: (model, position) => {
        const word = model.getWordUntilPosition(position);
        const range = { startLineNumber: position.lineNumber, endLineNumber: position.lineNumber, startColumn: word.startColumn, endColumn: word.endColumn };
        return { suggestions: ['event', 'level', 'message'].map(label => ({ label, kind: monaco.languages.CompletionItemKind.Field, insertText: label, range })) };
      } });
    monaco.languages.registerHoverProvider('sqlite', { provideHover: () => ({ contents: [{ value: 'a **hint**' }] }) });
    const editor = monaco.editor.create(document.getElementById('editor'), {
      value: "select evnt, count(*) from logs where level = 'error' group by event", language: 'sqlite',
      minimap: { enabled: false }, automaticLayout: true, tabFocusMode: true });
    monaco.editor.setModelMarkers(editor.getModel(), 'sqlite', [{
      message: 'no such column: evnt', severity: monaco.MarkerSeverity.Error, startLineNumber: 1, startColumn: 8, endLineNumber: 1, endColumn: 12 }]);
    resolve();
  }, reject);
});
