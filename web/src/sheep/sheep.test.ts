// The geometry of a sheep needs no WebGL: these tests build it in jsdom and read its parts.
import { describe, expect, it } from 'vitest';
import type { Mesh, MeshLambertMaterial } from 'three';
import { createKit } from './sheep';

describe('the procedural sheep', () => {
  it('builds a body, a head, four legs, two eyes and a generous hit box', () => {
    const kit = createKit();
    const sheep = kit.build();
    const meshes: Mesh[] = [];
    sheep.group.traverse((o) => { if ((o as Mesh).isMesh) meshes.push(o as Mesh); });
    expect(meshes.length).toBeGreaterThan(15);
    expect(sheep.hit.visible).toBe(true); // the mesh itself; its material draws nothing
    expect((sheep.hit.material as { visible: boolean }).visible).toBe(false);
    kit.dispose();
  });

  it('sleeps when calm and glares when furious', () => {
    const kit = createKit();
    const sheep = kit.build();
    const wool = () => ((sheep.group.children[0] as Mesh).material as MeshLambertMaterial).color.getHexString();
    sheep.look(0);
    const calm = wool();
    sheep.tick(0, 0, 0, 0);
    sheep.look(5);
    sheep.tick(0, 0, 0, 5);
    expect(wool()).not.toBe(calm);
    expect(wool()).toBe('c0392b');
    expect(sheep.group.userData.shake).toBeGreaterThan(0);
    sheep.look(0);
    sheep.tick(0, 0, 0, 0);
    expect(sheep.group.userData.shake).toBe(0);
    kit.dispose();
  });

  it('gives back every geometry and material', () => {
    const kit = createKit();
    const sheep = kit.build();
    let freed = 0;
    const seen = new Set<object>();
    sheep.group.traverse((o) => {
      const mesh = o as Mesh;
      for (const thing of [mesh.geometry, mesh.material as object]) {
        if (!thing || seen.has(thing)) continue;
        seen.add(thing);
        (thing as { addEventListener(type: string, fn: () => void): void }).addEventListener('dispose', () => freed++);
      }
    });
    kit.dispose();
    expect(freed).toBe(seen.size);
  });
});
