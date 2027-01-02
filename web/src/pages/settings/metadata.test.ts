import { describe, expect, it } from 'vitest';
import { helpFor, keysFor, labelFor, sectionFor } from './metadata';

describe('settings metadata', () => {
  it('shows the output folder in Harness, after the working folder', () => {
    expect(labelFor('harness.output_dir')).toBe('Output folder');
    expect(helpFor('harness.output_dir')).toBe('Where a prompt without a project puts new files. Empty adds no note.');
    expect(sectionFor('harness', 'output_dir')).toBe('harness');
    const keys = keysFor({ harness: { workdir: '.', output_dir: '' } }, 'harness');
    expect(keys.indexOf('harness.output_dir')).toBe(keys.indexOf('harness.workdir') + 1);
  });

  it('keeps the extra headers and body of the built-in model off the plain fields of every section', () => {
    const values = { report: { parallel: 2, extra_headers: { 'X-A': '••••••••' }, extra_body: '{}' } };
    expect(keysFor(values, 'models')).toEqual(['report.parallel']);
    expect(labelFor('report.extra_headers')).toBe('Extra headers');
    expect(labelFor('report.extra_body')).toBe('Extra body (JSON)');
    expect(helpFor('report.extra_body')).toMatch(/not secret/);
  });
});
