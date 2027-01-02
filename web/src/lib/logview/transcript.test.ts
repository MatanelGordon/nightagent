import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { transcriptLine } from './transcript';

const recorded = (name: string) => readFileSync(`../testdata/harness/${name}.jsonl`, 'utf8').split('\n').filter(Boolean);
const read = (name: string) => recorded(name).map(transcriptLine).filter(Boolean);

describe('transcriptLine', () => {
  it.each(['claude', 'claude-tools', 'claude-limit', 'codex', 'codex-tools', 'codex-limit', 'copilot', 'copilot-tools', 'copilot-limit', 'pi', 'pi-tools', 'pi-limit'])(
    'shows no JSON for the recorded output of %s', (name) => {
      const lines = read(name);
      expect(lines.length).toBeGreaterThan(0);
      expect(lines.filter((line) => line.startsWith('{'))).toEqual([]);
    });

  it('reads tool calls and their results in one short line each', () => {
    expect(read('claude-tools').slice(0, 2)).toEqual(['Tool: Bash', 'Tool result: tools-ok']);
    expect(read('codex-tools')).toContain("$ /bin/bash -lc 'echo tools-ok'\ntools-ok");
    expect(read('copilot-tools').slice(0, 2)).toEqual(['Tool: bash', 'Tool result: tools-ok']);
    expect(read('pi-tools').slice(0, 2)).toEqual(['Tool: bash', 'Tool result: tools-ok']);
  });

  it('says why a harness stopped', () => {
    expect(read('codex-limit').at(-1)).toMatch(/^Error: exceeded retry limit/);
    expect(read('copilot-limit')).toContainEqual(expect.stringMatching(/^Error: Failed to get response/));
    expect(transcriptLine('{"type":"result","subtype":"error_max_turns","is_error":true,"errors":[]}')).toBe('Ended: error max turns');
    expect(transcriptLine('{"type":"user","message":{"content":[{"type":"tool_result","content":[{"type":"text","text":"\\nno such file"}],"is_error":true}]}}')).toBe('Tool error: no such file');
  });

  it.each(['plain text', '', '42', '{"cut":', '{"type":"something.new","data":1}', '{"type":"item.completed","item":{"type":"new_item"}}', '{"type":"user"}'])('keeps %j as it is', (line) => {
    expect(transcriptLine(line)).toBe(line);
  });
});
