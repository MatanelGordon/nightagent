import { describe, expect, it } from 'vitest';
import { helpFor, isAdvanced, keysFor, labelFor, plainKeysFor, sectionFor, unitFor } from './metadata';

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

  const projectKeys = ['projects.temporary_days', 'projects.warn_days', 'projects.trash_days', 'projects.min_free_gb', 'projects.clone_timeout'];

  it.each(projectKeys.slice(2))('says that %s has no effect yet', (key) => {
    expect(labelFor(key)).not.toBe(key.split('.')[1].replaceAll('_', ' ').replace(/^./, (letter) => letter.toUpperCase()));
    expect(helpFor(key)).toMatch(/No effect (until NightAgent|yet)/);
  });

  it('says that there is no trash yet and nothing is deleted', () => {
    expect(helpFor('projects.trash_days')).toContain('No effect yet: this release has no trash and deletes nothing.');
    expect(helpFor('projects.trash_days')).not.toContain('until NightAgent has temporary projects');
  });

  it.each(['projects.temporary_days', 'projects.warn_days'])('has an effect now for %s', (key) => {
    expect(helpFor(key)).not.toContain('No effect');
  });

  it('says what the projects folder does and what moving it means', () => {
    expect(helpFor('folders.projects')).not.toContain('No effect');
    expect(helpFor('folders.projects')).toContain('keeps its full path');
    expect(helpFor('projects.min_free_gb')).toContain('only a clone will be refused');
  });

  it('puts the projects settings in Folders & history, after the files settings', () => {
    for (const key of projectKeys) expect(sectionFor('projects', key.split('.')[1])).toBe('folders');
    const values = { files: { max_mb: 1, max_count: 1 }, projects: { temporary_days: 7, warn_days: 2, trash_days: 3, min_free_gb: 5, clone_timeout: '10m' } };
    const keys = keysFor(values, 'folders');
    expect(keys).toEqual(['files.max_mb', 'files.max_count', ...projectKeys]);
    expect(unitFor('projects.temporary_days')).toBe('days');
    expect(unitFor('projects.min_free_gb')).toBe('GB');
    expect(unitFor('projects.clone_timeout')).toBe('');
  });

  it('shows the projects folder as a folder row and not as a plain field', () => {
    expect(labelFor('folders.projects')).toBe('Projects folder');
    expect(plainKeysFor({ folders: { projects: 'projects' }, projects: { warn_days: 2 } }, 'folders')).toEqual(['projects.warn_days']);
  });
});

describe('the switch for a folder of its own', () => {
  it('is shown in Harness right after the output folder and not under Advanced', () => {
    expect(labelFor('harness.output_per_step')).toBe('A folder for each prompt');
    expect(helpFor('harness.output_per_step')).toBe('Each prompt gets its own new folder in the output folder, with a generated name.');
    expect(sectionFor('harness', 'output_per_step')).toBe('harness');
    expect(isAdvanced('harness.output_per_step')).toBe(false);
    const keys = keysFor({ harness: { output_dir: '', output_per_step: true } }, 'harness');
    expect(keys.indexOf('harness.output_per_step')).toBe(keys.indexOf('harness.output_dir') + 1);
  });
});
