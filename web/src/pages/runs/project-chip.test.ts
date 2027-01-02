import { describe, expect, it } from 'vitest';
import type { StepProject } from '../../lib/timeline/run-data';
import { projectLabel } from './project-chip';

const project = (id: string, name = id, path = `/work/${id}`): StepProject => ({ id, name, machine: '', path });

describe('projectLabel', () => {
  it('has nothing for no projects', () => {
    expect(projectLabel([])).toBeNull();
  });

  it('shows the recorded name of one project', () => {
    expect(projectLabel([project('shop', 'Web shop')])).toEqual({ name: 'Web shop', others: '', title: '/work/shop' });
  });

  it('counts one ID once, however many steps have it', () => {
    expect(projectLabel([project('shop', 'Web shop'), project('shop', 'Web shop')])).toMatchObject({ name: 'Web shop', others: '' });
  });

  it('shows the first name and +n for the others, in order', () => {
    const label = projectLabel([project('b', 'Blog'), project('a', 'Api'), project('b', 'Blog'), project('c', 'Cms')]);
    expect(label).toEqual({ name: 'Blog', others: ' +2', title: 'Blog, Api, Cms' });
  });

  it('shows the ID when the name is empty', () => {
    expect(projectLabel([project('shop', '')])?.name).toBe('shop');
    expect(projectLabel([project('shop', ''), project('blog', 'Blog')])?.title).toBe('shop, Blog');
  });
});
