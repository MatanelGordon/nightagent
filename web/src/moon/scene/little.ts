// The little moons: one sphere and one texture for all of them, and an engraving of 256 pixels for each.
import { BufferAttribute, Color, DataTexture, IcosahedronGeometry, LinearFilter, LinearMipmapLinearFilter, Mesh, Quaternion, RGBAFormat, SphereGeometry, Vector3, Vector4, type BufferGeometry, type IUniform, type Scene } from 'three';
import type { ColourLevel, IconID, MoonWord, Tuning } from '../contracts';
import { EXTENT, SIZE, engrave } from './engrave';
import { icons, PEN } from './icons';
import type { MoonKind } from './moon';
import { EYE, type Point } from './orbit';
import { levels, tintOf } from './palette';
import { createRock, type Rock, type Shared, type StoneTextures } from './rock';

const REACH = 0.64; // the icon fills this much of the radius

// What only one little moon has: its engraving, the sun and the eye as it sees them, and its colour.
type Own = { uCut: IUniform<DataTexture>; uSunHere: IUniform<Vector3>; uEyeHere: IUniform<Vector3>; uCarve: IUniform<number>; uBoost: IUniform<number>; uTint: IUniform<Vector4> };
type LittleOptions = { scene: Scene; words: MoonWord[]; shared: Shared; anisotropy: number; tones: readonly string[] };
export type Little = {
  wear(next: MoonKind, textures: StoneTextures | undefined, relief: number): void;
  paint(level: ColourLevel): void;
  lite(on: boolean): void;
  tune(tuning: Tuning): void;
  place(index: number, at: Point, radius: number, spin: number, boost: number, flat?: number): void;
  dispose(): void;
};

function drawing(): CanvasRenderingContext2D {
  const canvas = document.createElement('canvas');
  canvas.width = canvas.height = SIZE;
  const context = canvas.getContext('2d', { willReadFrequently: true });
  if (!context) throw new Error('This browser cannot draw the icons of the little moons.');
  return context;
}

// The icon as a mask: white where the stone is cut away.
function maskOf(icon: IconID, context: CanvasRenderingContext2D): Uint8ClampedArray {
  const unit = REACH / 12 / EXTENT * SIZE / 2;
  context.setTransform(1, 0, 0, 1, 0, 0);
  context.fillStyle = '#000'; context.fillRect(0, 0, SIZE, SIZE);
  context.setTransform(unit, 0, 0, unit, SIZE / 2 - 12 * unit, SIZE / 2 - 12 * unit);
  context.fillStyle = context.strokeStyle = '#fff'; context.lineWidth = PEN; context.lineCap = context.lineJoin = 'round';
  icons[icon].line.forEach((d) => context.stroke(new Path2D(d)));
  icons[icon].solid?.forEach((d) => context.fill(new Path2D(d)));
  return context.getImageData(0, 0, SIZE, SIZE).data.filter((_, i) => i % 4 === 0);
}

function engraving(icon: IconID, context: CanvasRenderingContext2D, anisotropy: number): DataTexture {
  const map = new DataTexture(engrave(maskOf(icon, context)), SIZE, SIZE, RGBAFormat);
  map.magFilter = LinearFilter; map.minFilter = LinearMipmapLinearFilter; map.generateMipmaps = true; map.anisotropy = anisotropy; map.needsUpdate = true;
  return map;
}

const hash = (n: number): number => { const s = Math.sin(n * 127.1 + 11.7) * 43758.5453; return s - Math.floor(s); };

// Look 3: few faces, in one tone on the side of the icon and with dark seas on the plain side.
function pebble(tones: readonly string[]): BufferGeometry {
  const geometry = new IcosahedronGeometry(1, 3), position = geometry.getAttribute('position'), tone = new Float32Array(position.count * 3), corner = new Vector3(), middle = new Vector3();
  const colours = tones.map((value) => new Color(value));
  const key = (p: Vector3, n: number) => hash(Math.round(p.x * 50) * 3.1 + Math.round(p.y * 50) * 7.7 + Math.round(p.z * 50) * 13.3 + n);
  for (let face = 0; face < position.count; face += 3) {
    middle.set(0, 0, 0);
    for (let i = face; i < face + 3; i++) {
      corner.fromBufferAttribute(position, i);
      const calm = corner.z > 0.3 ? 0.35 : 1;
      corner.add(new Vector3(key(corner, 1) - 0.5, key(corner, 2) - 0.5, key(corner, 3) - 0.5).multiplyScalar(0.16 * calm)).normalize().multiplyScalar(1 + (key(corner, 4) - 0.6) * 0.07 * calm);
      position.setXYZ(i, corner.x, corner.y, corner.z); middle.add(corner);
    }
    middle.normalize();
    const pick = key(middle, 5), sea = Math.sin(middle.x * 3.1 + 0.6) + Math.sin(middle.y * 3.7 + 1.9) + (pick - 0.5) * 0.7 > 0.55;
    const colour = colours[middle.z > 0.1 ? 3 : sea ? (pick > 0.5 ? 1 : 2) : (pick > 0.55 ? 4 : 3)];
    for (let i = face; i < face + 3; i++) colour.toArray(tone, i * 3);
  }
  geometry.setAttribute('color', new BufferAttribute(tone, 3));
  geometry.computeVertexNormals();
  return geometry;
}

export function createLittle({ scene, words, shared, anisotropy, tones }: LittleOptions): Little {
  const eye = new Vector3(0, 0, EYE), back = new Quaternion(), context = drawing();
  const shapes = { ball: new SphereGeometry(1, 56, 36), lite: new SphereGeometry(1, 28, 18), pebble: pebble(tones) };
  const moons = words.map(({ icon, stone }) => {
    const mesh = new Mesh<BufferGeometry>(shapes.ball);
    mesh.visible = false; scene.add(mesh);
    const own: Own = { uCut: { value: engraving(icon, context, anisotropy) }, uSunHere: { value: new Vector3() }, uEyeHere: { value: new Vector3() }, uCarve: { value: 1 }, uBoost: { value: 0 }, uTint: { value: new Vector4() } };
    return { stone, mesh, own };
  });
  let rocks: Rock[] = []; // one material for each little moon, of the kind of stone on screen
  let kind: MoonKind | null = null, lite = false, carve = 1;
  const shape = () => moons.forEach(({ mesh }) => { mesh.geometry = kind === 'facets' ? shapes.pebble : lite ? shapes.lite : shapes.ball; });
  const shed = () => { rocks.forEach(({ material }) => material.dispose()); rocks = []; };

  return {
    // Look 1 and 2 share one stone. Another kind of stone comes with its own textures, and the old one is given back.
    wear(next, textures, relief) {
      if (next !== kind) {
        shed();
        kind = next;
        rocks = moons.map(({ mesh, own }, index) => {
          const rock = createRock({ shared, textures, facets: kind === 'facets', engraved: true, own });
          // The icon is cut into the far side of the moon, which has no dark seas; the plain side is the face everybody knows.
          rock.uniforms.uTurn.value = -0.25 + (hash(index + 1) - 0.5) * 0.12;
          mesh.material = rock.material;
          return rock;
        });
        shape();
      }
      rocks.forEach(({ uniforms }) => { uniforms.uRelief.value = relief * 1.5; });
    },
    paint(level) { moons.forEach(({ stone, own }) => own.uTint.value.set(...tintOf(stone, level), levels[level] ? 1 : 0)); },
    lite(on) { if (on !== lite) { lite = on; shape(); } },
    tune(tuning) { carve = tuning.carve; },
    // at: in radii of the big moon; flat: a pressed moon is flattened into the line; spin: π shows the plain side.
    place(index, at, radius, spin, boost, flat = 0) {
      const { mesh, own } = moons[index];
      mesh.visible = radius > 0.001 && flat < 1;
      shared.uBalls.value[index].set(at.x, at.y, at.z, mesh.visible ? radius * (1 - flat) : 0);
      if (!mesh.visible) return;
      mesh.position.set(at.x, at.y, at.z);
      mesh.lookAt(eye); // so that an icon at the edge of the window looks at you as well, and not past you
      mesh.rotateY(spin);
      back.copy(mesh.quaternion).invert();
      own.uSunHere.value.copy(shared.uSun.value).applyQuaternion(back);
      own.uEyeHere.value.copy(eye).sub(mesh.position).normalize().applyQuaternion(back);
      own.uCarve.value = carve; own.uBoost.value = boost;
      mesh.scale.setScalar(radius);
      if (flat) { mesh.quaternion.identity(); mesh.scale.set(radius * (1 + flat * 2.2), radius * (1 - flat * 0.97), radius * (1 - flat * 0.97)); }
    },
    dispose() {
      shed();
      moons.forEach(({ mesh, own }) => { scene.remove(mesh); own.uCut.value.dispose(); });
      Object.values(shapes).forEach((geometry) => geometry.dispose());
    }
  };
}
