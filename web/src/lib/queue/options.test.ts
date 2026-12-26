import { describe, expect, it } from 'vitest';
import { optionsProblem } from './options';

const prompt = (...options: string[]) => ['---', ...options, '---', 'Say hello.'].join('\n');

describe('the options of a whole prompt', () => {
  it('names the first one that NightAgent would refuse', () => {
    expect(optionsProblem(prompt('timeout: abc', 'max_retries: 2'))).toContain('Timeout');
    expect(optionsProblem(prompt('timeout: 25m', 'max_retries: -1'))).toContain('Max retries');
  });

  it('refuses a quoted number of retries, as NightAgent does', () => {
    expect(optionsProblem(prompt('max_retries: "2"'))).toContain('Max retries');
    expect(optionsProblem(prompt("max_retries: '2'"))).toContain('Max retries');
  });

  it('accepts right values, no value and a prompt without front matter', () => {
    expect(optionsProblem(prompt('timeout: "1h15m" # long', 'max_retries: 2'))).toBe('');
    expect(optionsProblem(prompt('timeout:', 'model: fast', 'max_retries:', 'harness: claude'))).toBe('');
    expect(optionsProblem('timeout: abc')).toBe('');
  });
});
