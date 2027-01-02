import { describe, expect, it } from 'vitest';
import { helpFor, isAdvanced, keysFor, labelFor, sectionFor } from './metadata';

describe('settings metadata', () => {
  it('shows the output folder in Harness, after the working folder', () => {
    expect(labelFor('harness.output_dir')).toBe('Output folder');
    expect(helpFor('harness.output_dir')).toBe('Where a prompt without a project puts new files. Empty adds no note.');
    expect(sectionFor('harness', 'output_dir')).toBe('harness');
    const keys = keysFor({ harness: { workdir: '.', output_dir: '' } }, 'harness');
    expect(keys.indexOf('harness.output_dir')).toBe(keys.indexOf('harness.workdir') + 1);
  });

  it('shows the output note as an advanced Harness setting, after the files note', () => {
    expect(labelFor('harness.output_note')).toBe('Output note');
    expect(helpFor('harness.output_note')).toContain('{output_dir}');
    expect(sectionFor('harness', 'output_note')).toBe('harness');
    expect(isAdvanced('harness.output_note')).toBe(true);
    const keys = keysFor({ harness: { files_note: '', output_note: '' } }, 'harness');
    expect(keys.indexOf('harness.output_note')).toBe(keys.indexOf('harness.files_note') + 1);
  });
});
