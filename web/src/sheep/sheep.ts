// One low-poly sheep, built from boxes, icosahedra and cylinders (no models, no textures). It looks toward -x, the way
// it runs, with its head turned a little to the camera so that both eyes show. The kit shares geometry and the dark
// materials; the wool material belongs to each sheep, because its colour follows its mood.
import { BoxGeometry, CylinderGeometry, Group, IcosahedronGeometry, Mesh, MeshBasicMaterial, MeshLambertMaterial, type BufferGeometry, type Material } from 'three';
import { maxLevel, moodLook, type Eye } from './mood';

export type Sheep = {
  group: Group;
  hit: Mesh; // invisible and generous: a finger must be able to hit a jumping sheep
  look(level: number): void;
  /** `stride` is how far it has run (legs), `air` 0 on the ground to 1 at the top of the jump. */
  tick(time: number, stride: number, air: number, level: number): void;
};
export type Kit = { build(): Sheep; dispose(): void };

const openness: Record<Eye, number> = { closed: 0.22, half: 0.5, open: 1, wide: 1.3 };
const skin = '#3b3442', cream = '#eadfcf', ink = '#1b1722', brow = '#d9c7ae', steam = '#f3f5ff';

export function createKit(): Kit {
  const geometries: BufferGeometry[] = [];
  const materials: Material[] = [];
  const geo = <T extends BufferGeometry>(g: T): T => (geometries.push(g), g);
  const mat = (color: string, extra: { transparent?: boolean; opacity?: number } = {}) => {
    const m = new MeshLambertMaterial({ color, flatShading: true, ...extra });
    materials.push(m);
    return m;
  };

  const body = geo(new IcosahedronGeometry(0.55, 1));
  const lump = geo(new IcosahedronGeometry(0.27, 0));
  const head = geo(new BoxGeometry(0.4, 0.42, 0.38));
  const ear = geo(new BoxGeometry(0.07, 0.22, 0.2));
  const leg = geo(new CylinderGeometry(0.1, 0.08, 0.5, 5).translate(0, -0.25, 0));
  const eye = geo(new BoxGeometry(0.03, 0.14, 0.14));
  const pupil = geo(new BoxGeometry(0.02, 0.08, 0.08));
  const bar = geo(new BoxGeometry(0.035, 0.06, 0.2));
  const puff = geo(new IcosahedronGeometry(0.17, 0));
  const hitBox = geo(new BoxGeometry(2.4, 1.9, 1.5));
  const dark = mat(skin), white = mat(cream), black = mat(ink), lash = mat(brow), mist = new MeshBasicMaterial({ color: steam, transparent: true, opacity: 0.75 });
  materials.push(mist);
  const invisible = new MeshLambertMaterial({ visible: false });
  materials.push(invisible);

  const mesh = (g: BufferGeometry, m: Material, x = 0, y = 0, z = 0) => {
    const o = new Mesh(g, m);
    o.position.set(x, y, z);
    return o;
  };

  function build(): Sheep {
    const wool = mat('#eef1f8');
    const group = new Group();
    const torso = mesh(body, wool, 0, 0.95, 0);
    torso.scale.set(1.25, 0.95, 0.95);
    group.add(torso);
    for (const [x, y, z] of [[0.3, 1.38, 0.12], [-0.1, 1.42, -0.15], [0.55, 1.05, -0.2], [-0.35, 1.3, 0.2], [0.72, 1.18, 0.1]]) group.add(mesh(lump, wool, x, y, z));

    const legs: Mesh[] = [];
    for (const [x, z] of [[-0.42, 0.24], [-0.42, -0.24], [0.42, 0.24], [0.42, -0.24]]) {
      const l = mesh(leg, dark, x, 0.5, z);
      legs.push(l);
      group.add(l);
    }

    const neck = new Group();
    neck.position.set(-0.68, 1.1, 0);
    neck.rotation.y = 0.95;
    neck.scale.setScalar(1.3);
    const face = mesh(head, dark, -0.12, 0, 0);
    neck.add(face);
    const cap = mesh(lump, wool, -0.02, 0.26, 0);
    cap.scale.set(0.85, 0.55, 0.85);
    neck.add(cap);
    const ears = [1, -1].map((side) => {
      const e = mesh(ear, dark, 0.05, 0.05, side * 0.27);
      neck.add(e);
      return e;
    });
    const eyes: Mesh[] = [], pupils: Mesh[] = [], brows: Mesh[] = [];
    for (const side of [1, -1]) {
      const e = mesh(eye, white, -0.325, 0.05, side * 0.1);
      const p = mesh(pupil, black, -0.34, 0.06, side * 0.1);
      const b = mesh(bar, lash, -0.335, 0.2, side * 0.1);
      eyes.push(e); pupils.push(p); brows.push(b);
      neck.add(e, p, b);
    }
    group.add(neck);

    const puffs = [0, 1].map((k) => {
      const p = mesh(puff, mist, -1.0 - k * 0.22, 1.5, 0.1);
      p.visible = false;
      group.add(p);
      return p;
    });
    const hit = mesh(hitBox, invisible, 0, 0.95, 0);
    group.add(hit);

    return {
      group, hit,
      look(level) {
        const look = moodLook(level);
        wool.color.set(look.wool);
        const open = openness[look.eye];
        for (let i = 0; i < 2; i++) {
          eyes[i].scale.y = open;
          pupils[i].visible = look.eye !== 'closed';
          pupils[i].scale.setScalar(look.eye === 'wide' ? 1.3 : 1);
          const side = i === 0 ? 1 : -1;
          brows[i].visible = look.brow > 0.05;
          brows[i].rotation.x = -side * (0.15 + look.brow * 0.7); // the inner ends down
          brows[i].position.y = 0.17 + open * 0.05;
        }
        neck.rotation.z = 0.32 - 0.42 * (level / maxLevel); // the nose sinks when asleep
      },
      tick(time, stride, air, level) {
        const trot = air > 0 ? 0 : Math.sin(stride * 9) * 0.5;
        legs.forEach((l, i) => { l.rotation.z = air > 0 ? (i < 2 ? 0.7 : -0.7) * air : (i % 3 === 0 ? trot : -trot); });
        const perk = 0.6 - 0.5 * (level / maxLevel);
        ears[0].rotation.x = -perk; ears[1].rotation.x = perk;
        const furious = level >= maxLevel;
        puffs.forEach((p, k) => {
          p.visible = furious;
          if (!furious) return;
          const s = (time * 1.4 + k * 0.5) % 1;
          p.position.y = 1.5 + s * 0.5;
          p.scale.setScalar(Math.max(0.05, 1 - s));
        });
        group.userData.shake = furious ? 0.035 : level === maxLevel - 1 ? 0.012 : 0;
      }
    };
  }

  return {
    build,
    dispose() {
      for (const g of geometries) g.dispose();
      for (const m of materials) m.dispose();
    }
  };
}
