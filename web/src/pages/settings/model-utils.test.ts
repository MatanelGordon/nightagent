import { describe, expect, it } from 'vitest';
import { lab, modelList } from './model-test-data';
import { modelProblems } from './model-utils';

describe('model numeric fields', () => {
  it('rejects non-numbers and empty numeric fields without defaults', () => {
    const list = modelList();
    const temperature = list.kinds[0].fields.find((field) => field.key === 'temperature')!;
    const context = list.kinds[0].fields.find((field) => field.key === 'context_window')!;
    temperature.default = undefined;
    context.default = undefined;
    const draft = { ...lab, fields: { ...lab.fields, temperature: 'warm', context_window: '' } };
    const { builtin: _builtin, environment: _environment, ...baseline } = lab;

    expect(modelProblems(draft, baseline, list, false, {})).toMatchObject({
      temperature: 'Enter a number.',
      context_window: 'Context window is needed.'
    });
  });
});
