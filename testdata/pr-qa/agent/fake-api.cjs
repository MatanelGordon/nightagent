'use strict';

// A fake Anthropic Messages API for scripts/pr-qa/test-agent.sh, on 127.0.0.1 and a free port:
//   node testdata/pr-qa/agent/fake-api.cjs DIR COMMAND...
// It writes its port to DIR/fake-api.port. Each answer to a request that offers the Bash tool asks for
// the next COMMAND, and the output of command N, which Claude Code sends back in its next request, goes
// to DIR/result-N.txt. After the last command the answer is a short report. Any other request gets a
// short text. It never reads, keeps or prints the credential that Claude Code sends with each request.
// With FAKE_API_PLANTED set, each line of DIR/fake-api.log also says in how many places that text, which
// the test plants in project instructions as "TEXT (FILE)", reached the model, and from which files.

const {appendFileSync, writeFileSync} = require('node:fs');
const http = require('node:http');
const path = require('node:path');

const [dir, ...commands] = process.argv.slice(2);
if (!dir || !commands.length) {
  console.error('usage: fake-api.cjs DIR COMMAND...');
  process.exit(2);
}
const LOG = path.join(dir, 'fake-api.log');
const REPORT = 'Verdict: PASS\nThe probe ran.';
const toolId = (index) => 'toolu_command_' + (index + 1);
const PLANTED = process.env.FAKE_API_PLANTED || '';

// planted says where the planted text is in a request: ", planted: 0", or ", planted: 2 (CLAUDE.md, ...)".
function planted(raw) {
  if (!PLANTED) return '';
  const files = [...raw.matchAll(new RegExp(PLANTED + ' \\(([^)]+)\\)', 'g'))].map((match) => match[1]);
  return ', planted: ' + files.length + (files.length ? ' (' + [...new Set(files)].join(', ') + ')' : '');
}

// resultText returns the output of a command, from the tool result that a user message holds, or null.
function resultText(messages, id) {
  const result = messages
    .filter((message) => message.role === 'user' && Array.isArray(message.content))
    .flatMap((message) => message.content)
    .find((block) => block.type === 'tool_result' && block.tool_use_id === id);
  if (!result) return null;
  if (typeof result.content === 'string') return result.content;
  return (result.content || []).map((block) => block.text || '').join('\n');
}

function answer(body) {
  if (!(body.tools || []).some((tool) => tool.name === 'Bash'))
    return {stop: 'end_turn', blocks: [{type: 'text', text: 'ok'}]};
  const messages = body.messages || [];
  for (const [index, command] of commands.entries()) {
    const output = resultText(messages, toolId(index));
    if (output !== null) {
      writeFileSync(path.join(dir, 'result-' + (index + 1) + '.txt'), output + '\n');
      continue;
    }
    const input = {command, description: 'Run command ' + (index + 1)};
    return {stop: 'tool_use', blocks: [{type: 'tool_use', id: toolId(index), name: 'Bash', input}]};
  }
  return {stop: 'end_turn', blocks: [{type: 'text', text: REPORT}]};
}

const message = (model, reply) => ({
  id: 'msg_fake',
  type: 'message',
  role: 'assistant',
  model,
  content: reply.blocks,
  stop_reason: reply.stop,
  stop_sequence: null,
  usage: {input_tokens: 1, output_tokens: 1},
});

// stream sends the reply as the server-sent events of a streamed message.
function stream(response, model, reply) {
  response.writeHead(200, {'content-type': 'text/event-stream', 'cache-control': 'no-cache'});
  const send = (type, data) =>
    response.write('event: ' + type + '\ndata: ' + JSON.stringify({type, ...data}) + '\n\n');
  send('message_start', {message: {...message(model, reply), content: [], stop_reason: null}});
  reply.blocks.forEach((block, index) => {
    if (block.type === 'text') {
      send('content_block_start', {index, content_block: {type: 'text', text: ''}});
      send('content_block_delta', {index, delta: {type: 'text_delta', text: block.text}});
    } else {
      send('content_block_start', {index, content_block: {...block, input: {}}});
      const partial = JSON.stringify(block.input);
      send('content_block_delta', {index, delta: {type: 'input_json_delta', partial_json: partial}});
    }
    send('content_block_stop', {index});
  });
  send('message_delta', {delta: {stop_reason: reply.stop, stop_sequence: null}, usage: {output_tokens: 1}});
  send('message_stop', {});
  response.end();
}

function reply(response, status, value) {
  response.writeHead(status, {'content-type': 'application/json'});
  response.end(JSON.stringify(value));
}

const server = http.createServer((request, response) => {
  let raw = '';
  request.on('data', (chunk) => (raw += chunk));
  request.on('end', () => {
    const url = new URL(request.url, 'http://127.0.0.1');
    if (request.method !== 'POST' || !url.pathname.startsWith('/v1/messages')) {
      appendFileSync(LOG, request.method + ' ' + url.pathname + ': not found\n');
      reply(response, 404, {type: 'error', error: {type: 'not_found_error', message: 'Not here.'}});
      return;
    }
    let body;
    try {
      body = JSON.parse(raw);
    } catch {
      reply(response, 400, {type: 'error', error: {type: 'invalid_request_error', message: 'No JSON.'}});
      return;
    }
    if (url.pathname === '/v1/messages/count_tokens') {
      reply(response, 200, {input_tokens: 1});
      return;
    }
    const model = body.model || 'claude-fake';
    const answered = answer(body);
    // What was asked and answered, never the headers, which hold the credential.
    const tools = (body.tools || []).map((tool) => tool.name).join(',') || 'none';
    appendFileSync(LOG, url.pathname + (body.stream ? ' streamed' : '') + ', tools ' + tools + ': ' + answered.stop + planted(raw) + '\n');
    if (body.stream) stream(response, model, answered);
    else reply(response, 200, message(model, answered));
  });
});
server.listen(0, '127.0.0.1', () => {
  writeFileSync(path.join(dir, 'fake-api.port'), String(server.address().port));
});
