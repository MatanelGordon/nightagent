// The moon in its looks. Look 1 and 2 are one sphere with other numbers; look 3 has its own geometry. The stone is rock.ts.
import { BufferAttribute, Color, IcosahedronGeometry, Mesh, RepeatWrapping, SphereGeometry, SRGBColorSpace, TextureLoader, Vector3, type BufferGeometry, type Material, type Scene, type Texture } from 'three';
import albedoUrl from '../assets/moon-albedo.webp';
import facetsUrl from '../assets/moon-facets.webp';
import normalUrl from '../assets/moon-normal.webp';
import type { LookID } from '../contracts';
import { createRock, type Rock, type Shared, type StoneTextures } from './rock';

// One sun for all looks (tuning.ts says where it stands); a look only says how strong and how warm it is.
// sky, ground, fill: earthshine, the weak cool light on the night side. rim: the edge of the moon against the sky.
export type Look = {
  sea?: string; land?: string; relief?: number; sunlight: string; power: number; sky: string; ground: string; fill: number;
  rim: string; rimPower: number; rimGain: number; halo: string; haloGain: number; haloWidth: number; ring: string;
};
export const looks: Record<LookID, Look> = {
  // Realistic
  1: {
    sea: '#4c4e53', land: '#d4d2cd', relief: 1.35, sunlight: '#fff7ec', power: 5, sky: '#7d98cc', ground: '#2c3a5c', fill: 0.5,
    rim: '#9fb6dd', rimPower: 4, rimGain: 0.03, halo: '#8fa9d8', haloGain: 0.12, haloWidth: 0.26, ring: '#9fb4d8'
  },
  // Blue night
  2: {
    sea: '#2f5084', land: '#b9d8f5', relief: 1.5, sunlight: '#fff6ea', power: 5.4, sky: '#4f8fe6', ground: '#17346e', fill: 0.42,
    rim: '#63bfff', rimPower: 3.4, rimGain: 0.3, halo: '#5aa2ea', haloGain: 0.34, haloWidth: 0.6, ring: '#8fdcff'
  },
  // Low poly
  3: {
    sunlight: '#fff2e0', power: 4.2, sky: '#8f8ce6', ground: '#3a3a78', fill: 0.5,
    rim: '#b3a2ff', rimPower: 3, rimGain: 0.2, halo: '#8f8bff', haloGain: 0.34, haloWidth: 0.55, ring: '#b3b0ff'
  }
};
export const facetTones: readonly string[] = ['#575d86', '#7a80ab', '#a3a8cd', '#cfd2ea', '#f1f1fb']; // look 3, dark to light

export type MoonKind = 'globe' | 'facets';
export type Moon = { kind: MoonKind; mesh: Mesh<BufferGeometry, Material>; textures?: StoneTextures; uniforms: Rock['uniforms'] };
export type Moons = { show(id: LookID): Promise<Moon | null>; dispose(): void };

const kindOf = (id: LookID): MoonKind => (id === 3 ? 'facets' : 'globe');

// TextureLoader loads through an Image, as the policy of the app allows pictures from its own address only.
async function texture(url: string, srgb: boolean, anisotropy: number): Promise<Texture> {
  const map = await new TextureLoader().loadAsync(url);
  if (srgb) map.colorSpace = SRGBColorSpace;
  map.wrapS = RepeatWrapping; // The little moons show another side of the same map.
  map.anisotropy = anisotropy;
  return map;
}

async function globe(anisotropy: number, shared: Shared): Promise<Moon> {
  const [albedo, normal] = await Promise.all([texture(albedoUrl, true, anisotropy), texture(normalUrl, false, anisotropy)]);
  const textures = { albedo, normal }, { material, uniforms } = createRock({ shared, textures });
  return { kind: 'globe', mesh: new Mesh(new SphereGeometry(1, 96, 64), material), textures, uniforms };
}

type Sample = { height: number; grey: number };

// Reads height and light of the real moon at a point of the sphere.
async function readFacets(): Promise<(p: Vector3) => Sample> {
  const image = new Image();
  image.src = facetsUrl;
  await image.decode();
  const canvas = document.createElement('canvas');
  [canvas.width, canvas.height] = [image.width, image.height];
  const context = canvas.getContext('2d', { willReadFrequently: true });
  if (!context) throw new Error('This browser cannot read the heights of the moon.');
  context.drawImage(image, 0, 0);
  const pixels = context.getImageData(0, 0, image.width, image.height).data;
  return (p) => {
    const u = (Math.atan2(p.z, -p.x) / (Math.PI * 2) + 1) % 1, v = Math.acos(Math.max(-1, Math.min(1, p.y))) / Math.PI;
    const at = (Math.min(image.height - 1, Math.floor(v * image.height)) * image.width + Math.min(image.width - 1, Math.floor(u * image.width))) * 4;
    return { height: pixels[at] / 255, grey: pixels[at + 1] / 255 };
  };
}

const hash = (p: Vector3, seed: number): number => {
  const s = Math.sin(Math.round(p.x * 999) * 12.9898 + Math.round(p.y * 999) * 78.233 + Math.round(p.z * 999) * 37.719 + seed) * 43758.5453;
  return s - Math.floor(s) - 0.5;
};
const AROUND = [[0, 0, 0], [0.07, 0, 0], [-0.07, 0, 0], [0, 0.07, 0], [0, -0.07, 0]].map(([x, y, z]) => new Vector3(x, y, z));

// Facets: an icosahedron whose corners are moved a little, lifted by the real heights, one tone for each face.
async function facets(shared: Shared): Promise<Moon> {
  const sample = await readFacets();
  const geometry = new IcosahedronGeometry(1, 9), position = geometry.getAttribute('position'), tone = new Float32Array(position.count * 3);
  const tones = facetTones.map((value) => new Color(value)), corner = new Vector3(), middle = new Vector3();
  for (let face = 0; face < position.count; face += 3) {
    middle.set(0, 0, 0);
    for (let i = face; i < face + 3; i++) {
      corner.fromBufferAttribute(position, i).normalize();
      const shift = new Vector3(hash(corner, 1), hash(corner, 2), hash(corner, 3)).multiplyScalar(0.07);
      corner.add(shift).normalize();
      middle.add(corner);
      corner.multiplyScalar(1 + (sample(corner).height - 0.45) * 0.2);
      position.setXYZ(i, corner.x, corner.y, corner.z);
    }
    // The mean of five points, so that a sea is one calm field and not a scatter of single dark faces.
    middle.normalize();
    const grey = AROUND.reduce((sum, shift) => sum + sample(corner.copy(middle).add(shift).normalize()).grey, 0) / AROUND.length;
    const colour = tones[Math.max(0, Math.min(4, Math.floor((grey - 0.4) / 0.075)))];
    for (let i = face; i < face + 3; i++) colour.toArray(tone, i * 3);
  }
  geometry.setAttribute('color', new BufferAttribute(tone, 3));
  geometry.computeVertexNormals();
  const { material, uniforms } = createRock({ shared, facets: true });
  return { kind: 'facets', mesh: new Mesh(geometry, material), uniforms };
}

// Only the look on screen is loaded and kept: look 3 never downloads the two large textures, and a look that is left gives
// back what it had on the graphics card.
export function createMoons(scene: Scene, anisotropy: number, shared: Shared): Moons {
  const loading = new Map<MoonKind, Promise<Moon | null>>();
  let current: Moon | null = null, wanted: LookID | null = null, gone = false;
  const free = ({ mesh, textures }: Moon) => {
    scene.remove(mesh); mesh.geometry.dispose(); mesh.material.dispose();
    textures?.albedo.dispose(); textures?.normal.dispose();
  };
  const load = async (kind: MoonKind): Promise<Moon | null> => {
    try {
      const moon = await (kind === 'facets' ? facets(shared) : globe(anisotropy, shared));
      if (gone || wanted === null || kindOf(wanted) !== kind) { free(moon); return null; } // Another look was asked for.
      if (current) free(current);
      current = moon;
      scene.add(moon.mesh);
      return moon;
    } finally { loading.delete(kind); }
  };
  return {
    // Answers null when another look was asked for while this one loaded.
    async show(id) {
      wanted = id;
      const kind = kindOf(id);
      if (!loading.has(kind) && current?.kind !== kind) loading.set(kind, load(kind));
      const moon = current?.kind === kind ? current : await loading.get(kind);
      if (!moon || gone || wanted !== id) return null;
      moon.uniforms.uRelief.value = looks[id].relief ?? 1;
      return moon;
    },
    dispose() { gone = true; if (current) free(current); current = null; }
  };
}
