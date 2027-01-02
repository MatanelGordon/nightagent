import { describe, expect, it } from 'vitest';
import { MODEL_SECRET_MASK } from '../../lib/models';
import { advancedSummary, bodyProblem, headerProblem, headersObject } from './model-extras';
import { mergeModelDraft, modelChanged, modelConnectionKey, modelDraft, modelProblems, modelRefusedFields, submittedModel } from './model-utils';
import { fields, lab, modelList } from './model-test-data';

const row = (name: string, value: string, id = 0, old = false) => ({ id, name, value, old });
const list = modelList();

describe('extra headers', () => {
  it('leaves wholly empty rows out and ignores the order', () => {
    expect(headersObject([row('B', '2', 1), row('', '', 2), row('a', '1', 3)])).toEqual({ a: '1', B: '2' });
    expect(JSON.stringify(headersObject([row('B', '2'), row('a', '1')]))).toBe(JSON.stringify(headersObject({ a: '1', B: '2' })));
  });
  it.each([
    [[row('', 'x')], /no name|a name/],
    [[row('X-Key', '')], /Give X-Key a value/],
    [[row('Bad Name', 'x')], /not a header name/],
    [[row('host', 'x')], /set by NightAgent/],
    [[row('Proxy-Thing', 'x')], /set by NightAgent/],
    [[row('X-A', '1', 1), row('x-a', '2', 2)], /listed twice/],
    [[row('X-A', ' 1')], /start or end with a space/],
    [[row('X-A', 'é')], /printable ASCII/]
  ])('refuses %j', (rows, text) => {
    const problem = headerProblem(rows);
    expect(problem).toMatch(text);
    expect(problem).not.toContain('secret-value');
  });
  it('accepts an Authorization header and the mask of a saved value', () => {
    expect(headerProblem([row('Authorization', 'Bearer x'), row('X-Key', MODEL_SECRET_MASK, 1, true)])).toBe('');
  });
});

describe('extra body', () => {
  it('accepts empty and objects, with the parser message for bad text', () => {
    expect(bodyProblem('')).toBe('');
    expect(bodyProblem('{"top_k": 20}')).toBe('');
    expect(bodyProblem('{"top_k": ')).toMatch(/^This is not valid JSON: .+\.$/);
    expect(bodyProblem('[1]')).toMatch(/one JSON object/);
    expect(bodyProblem('{"Model": "x"}')).toBe('NightAgent needs Model for itself, so it cannot be in the extra body.');
  });
  it('sends the text as typed, only trimmed', () => {
    const draft = { ...modelDraft(lab), fields: { ...lab.fields, extra_body: '  {"big": 12345678901234567890}\n' } };
    expect(submittedModel(draft, list).fields.extra_body).toBe('{"big": 12345678901234567890}');
  });
});

describe('extras in the model draft', () => {
  const base = modelDraft({ ...lab, fields: { ...lab.fields, extra_headers: { 'X-A': MODEL_SECRET_MASK, 'X-B': MODEL_SECRET_MASK } } });
  it('counts a changed order as no change, and a changed value as a change and a new test', () => {
    const same = { ...base, fields: { ...base.fields, extra_headers: [row('X-B', MODEL_SECRET_MASK, 1, true), row('X-A', MODEL_SECRET_MASK, 0, true)] } };
    expect(modelChanged(same, base, list)).toBe(false);
    expect(modelConnectionKey(same)).toBe(modelConnectionKey(base));
    const typed = { ...base, fields: { ...base.fields, extra_headers: [row('X-A', 'new', 0, true), row('X-B', MODEL_SECRET_MASK, 1, true)] } };
    expect(modelChanged(typed, base, list)).toBe(true);
    expect(modelConnectionKey(typed)).not.toBe(modelConnectionKey(base));
    const body = { ...base, fields: { ...base.fields, extra_body: '{"top_k": 1}' } };
    expect(modelConnectionKey(body)).not.toBe(modelConnectionKey(base));
  });
  it('keeps typed rows over a live model that did not change them', () => {
    const typed = { ...base, fields: { ...base.fields, extra_headers: [row('X-A', 'new', 0, true), row('X-B', MODEL_SECRET_MASK, 1, true)] } };
    const live = { ...lab, fields: { ...lab.fields, extra_headers: { 'X-A': MODEL_SECRET_MASK, 'X-B': MODEL_SECRET_MASK } } };
    expect(mergeModelDraft(base, typed, live, list).fields.extra_headers).toEqual(typed.fields.extra_headers);
    expect(headersObject(mergeModelDraft(base, base, { ...live, fields: { ...live.fields, extra_body: '{}' } }, list).fields.extra_headers)).toEqual({ 'X-A': MODEL_SECRET_MASK, 'X-B': MODEL_SECRET_MASK });
  });
  it('checks both fields before Test and Save', () => {
    const bad = { ...base, fields: { ...base.fields, extra_headers: [row('host', 'x')], extra_body: '{' } };
    expect(Object.keys(modelProblems(bad, base, list, false, {}))).toEqual(['extra_headers', 'extra_body']);
  });
  it('puts a refusal of the service on the field', () => {
    expect(modelRefusedFields('models.lab.extra_headers: enter the value of X-A', base, fields)).toEqual({ extra_headers: 'Extra headers: enter the value of X-A.' });
    expect(modelRefusedFields('models.lab.extra_body: must be a JSON object', base, fields)).toEqual({ extra_body: 'Extra body (JSON): must be a JSON object.' });
  });
});

describe('the summary of Advanced', () => {
  it('says what is set', () => {
    expect(advancedSummary({}, '')).toBe('Advanced');
    expect(advancedSummary({ a: '1', b: '2' }, '{"a": 1}')).toBe('Advanced · 2 headers, extra body');
    expect(advancedSummary([row('a', '1')], '')).toBe('Advanced · 1 header');
  });
});
