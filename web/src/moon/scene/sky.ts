// What is around the moon: stars, the halo and the two lines of the orbits. All of it only adds light to the page.
import { AdditiveBlending, BufferAttribute, BufferGeometry, Color, DoubleSide, Mesh, PlaneGeometry, Points, ShaderMaterial, Vector3, Vector4, type IUniform, type ShaderMaterialParameters } from 'three';

export type Sky<Names extends string> = ShaderMaterial & { uniforms: Record<Names, IUniform> };
export type Stars = Points<BufferGeometry, Sky<'uTime' | 'uPixel'>>;
export type Halo = Mesh<PlaneGeometry, Sky<'uColour' | 'uSun' | 'uGain' | 'uWidth'>>;
export type OrbitLine = Mesh<BufferGeometry, Sky<'uShape' | 'uGrow' | 'uColour' | 'uBoxes' | 'uWords' | 'uDiscs' | 'uCount' | 'uSpeed' | 'uGain'>>;

export const SLOTS = 8; // names and moons that the shader of a ring has room for

// On a transparent canvas, light with alpha 0 is added to the page below it.
const light = <Names extends string>(shaders: { vertexShader: string; fragmentShader: string }, uniforms: Record<Names, IUniform>, extra: ShaderMaterialParameters = {}) =>
  new ShaderMaterial({ ...shaders, uniforms, transparent: true, premultipliedAlpha: true, depthWrite: false, blending: AdditiveBlending, ...extra }) as Sky<Names>;

export function createStars(count: number): Stars {
  let seed = 7;
  const random = () => { seed = (seed * 16807) % 2147483647; return seed / 2147483647; };
  const position = new Float32Array(count * 3), trait = new Float32Array(count * 3);
  for (let i = 0; i < count; i++) {
    // A third of the stars lie near one plane: a faint milky way across the corner.
    const around = random() * Math.PI * 2, band = i % 3 === 0;
    const up = band ? (random() + random() + random() - 1.5) * 0.22 : random() * 2 - 1, flat = Math.sqrt(1 - Math.min(0.999, up * up));
    const [x, y, z] = [Math.cos(around) * flat, up, Math.sin(around) * flat], [c, s] = [Math.cos(0.7), Math.sin(0.7)];
    position.set([(x * c - y * s) * 30, (x * s + y * c) * 30, z * 30], i * 3);
    trait.set([band ? 0.5 + random() * 0.7 : 0.6 + random() ** 7 * 2.4, random() * 6.28, random()], i * 3);
  }
  const geometry = new BufferGeometry();
  geometry.setAttribute('position', new BufferAttribute(position, 3));
  geometry.setAttribute('trait', new BufferAttribute(trait, 3));
  return new Points(geometry, light({
    vertexShader: /* glsl */ `
      attribute vec3 trait; uniform float uTime, uPixel; varying vec3 vColour; varying float vSize;
      void main() {
        gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0);
        vSize = trait.x * 2.1 * uPixel;
        gl_PointSize = max(vSize, 2.0);
        float twinkle = 0.78 + 0.22 * sin(uTime * (0.4 + trait.z) + trait.y);
        vColour = mix(vec3(0.66, 0.79, 1.0), vec3(0.96, 0.93, 1.0), trait.z) * twinkle * min(1.0, 0.34 + trait.x * 0.4);
      }`,
    fragmentShader: /* glsl */ `
      varying vec3 vColour; varying float vSize;
      void main() {
        float away = length(gl_PointCoord - 0.5) * 2.0;
        gl_FragColor = vec4(vColour * smoothstep(1.0, 0.1, away) * min(1.0, vSize / 2.0), 0.0);
      }`
  }, { uTime: { value: 0 }, uPixel: { value: 1 } }));
}

export function createHalo(): Halo {
  const mesh = new Mesh(new PlaneGeometry(9, 9), light({
    vertexShader: 'varying vec2 vAt; void main() { vAt = position.xy; gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0); }',
    fragmentShader: /* glsl */ `
      varying vec2 vAt; uniform vec3 uColour, uSun; uniform float uGain, uWidth;
      float grain(vec2 p) { return fract(sin(dot(p, vec2(12.9898, 78.233))) * 43758.5453); }
      void main() {
        float r = length(vAt), out1 = max(r - 0.97, 0.0);
        float side = 0.5 + 0.5 * dot(normalize(vAt), normalize(uSun.xy + vec2(0.0001, 0.0)));
        float glow = exp(-out1 / (uWidth * 0.16)) * 0.62 + exp(-out1 / uWidth) * 0.42;
        glow *= mix(0.28, 1.0, side * side) * uGain * smoothstep(4.5, 2.0, r);
        gl_FragColor = vec4(uColour * glow + (grain(gl_FragCoord.xy) - 0.5) / 255.0, 0.0);
      }`
  }, { uColour: { value: new Color() }, uSun: { value: new Vector3() }, uGain: { value: 0 }, uWidth: { value: 0.4 } }));
  mesh.position.z = -0.25;
  return mesh;
}

// One orbit: a narrow band around the unit circle. Each word leaves a tail of light that grows with its speed.
// boxes: where all the names stand on the canvas, in its pixels: middle and half size. uDiscs: the same for the moons of this ring.
export function createRing(boxes: Vector4[]): OrbitLine {
  const steps = 256, along = new Float32Array((steps + 1) * 6), index: number[] = [];
  for (let i = 0; i <= steps; i++) {
    along.set([i / steps * Math.PI * 2, 1, 0, i / steps * Math.PI * 2, -1, 0], i * 6);
    if (i < steps) index.push(i * 2, i * 2 + 1, i * 2 + 2, i * 2 + 1, i * 2 + 3, i * 2 + 2);
  }
  const geometry = new BufferGeometry();
  geometry.setAttribute('position', new BufferAttribute(along, 3));
  geometry.setIndex(index);
  const mesh = new Mesh(geometry, light({
    vertexShader: /* glsl */ `
      uniform vec4 uShape; uniform float uGrow; varying float vAngle, vAcross, vFront;
      void main() {
        float a = position.x, w = 1.0 + position.y * 0.0042;
        float x = uShape.x * uGrow * w * sin(a), d = uShape.y * uGrow * w * cos(a);
        float y = -d * sin(uShape.z), z = d * cos(uShape.z), c = cos(uShape.w), s = sin(uShape.w);
        vAngle = a; vAcross = position.y; vFront = 0.5 + 0.5 * cos(a);
        gl_Position = projectionMatrix * modelViewMatrix * vec4(x * c - y * s, x * s + y * c, z, 1.0);
      }`,
    fragmentShader: /* glsl */ `
      uniform vec4 uBoxes[${SLOTS}]; uniform vec3 uColour, uDiscs[${SLOTS}]; uniform float uWords[${SLOTS}], uCount, uSpeed, uGain; varying float vAngle, vAcross, vFront;
      void main() {
        float tail = 0.0, way = uSpeed < 0.0 ? -1.0 : 1.0, speed = min(abs(uSpeed), 4.0);
        for (int i = 0; i < ${SLOTS}; i++) {
          if (float(i) >= uCount) break;
          float behind = mod((uWords[i] - vAngle) * way, 6.2831853);
          tail += exp(-behind * (5.0 - speed));
        }
        float line = (1.0 - vAcross * vAcross) * (0.2 + 0.26 * vFront + tail * (0.55 + speed * 0.25));
        // A moon hides its own orbit, also where the line comes out of it towards you.
        for (int i = 0; i < ${SLOTS}; i++) { if (float(i) >= uCount) break; line *= smoothstep(0.985, 1.05, length(gl_FragCoord.xy - uDiscs[i].xy) / max(uDiscs[i].z, 0.001)); }
        // The line opens where a name stands, so that it never runs through the letters.
        for (int i = 0; i < ${SLOTS}; i++) {
          vec2 off = abs(gl_FragCoord.xy - uBoxes[i].xy) / max(uBoxes[i].zw, vec2(0.001));
          line *= smoothstep(0.85, 1.3, max(off.x, off.y));
        }
        gl_FragColor = vec4(uColour * line * uGain, 0.0);
      }`
  }, {
    uShape: { value: [1, 1, 0, 0] }, uGrow: { value: 1 }, uColour: { value: new Color() }, uBoxes: { value: boxes }, uWords: { value: new Float32Array(SLOTS) },
    uDiscs: { value: Array.from({ length: SLOTS }, () => new Vector3()) }, uCount: { value: 0 }, uSpeed: { value: 0 }, uGain: { value: 1 }
  }, { side: DoubleSide }));
  mesh.frustumCulled = false;
  return mesh;
}
