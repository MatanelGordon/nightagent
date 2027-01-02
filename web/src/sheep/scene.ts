// The night meadow of the sleepy sheep: a low moon, a wooden fence and a flock that jumps it for ever, right to left,
// along sheepAt. Cheap and polite: the pixel ratio is capped at 2 and steps down when frames are slow, a hidden tab
// draws nothing, a still scene draws one frame, and dispose gives back everything it made.
import {
  AmbientLight, BoxGeometry, Color, CircleGeometry, ConeGeometry, DirectionalLight, Group, HemisphereLight, IcosahedronGeometry, Mesh,
  MeshBasicMaterial, MeshLambertMaterial, PerspectiveCamera, Points, BufferGeometry, Float32BufferAttribute, PointsMaterial, Raycaster,
  Scene, Vector2, Vector3, WebGLRenderer, type Material
} from 'three';
import type { StageStats } from '../moon/contracts';
import { flock, period, sheepAt } from './jump';
import { createKit, type Sheep } from './sheep';

export type SheepStage = {
  press(index: number): void;
  mood(index: number, level: number): void;
  pause(on: boolean): void;
  stats(): StageStats;
  dispose(): void;
};
export type SheepOptions = { canvas: HTMLCanvasElement; still: boolean; onpress(index: number): void };

const ratios = [2, 1.5, 1.25, 1, 0.75];
const slow = 24; // ms: a median frame slower than this steps the ratio down
const hop = 0.4; // seconds of the reaction to a press
const reach = 7; // world units from the fence to where a sheep wraps (sheepAt runs x over -1 to 1); the view is narrower
const lift = 1.6; // height of the top of the arc
const fingers = 40; // px: a press this near a sheep is still a press on it

/** A colour in any form CSS knows (oklch, color-mix, ...) as a three.js colour: three.js itself reads only a few forms
 * and turns the rest white, so the browser paints it on a one-pixel canvas and the pixel is read back. */
function colour(value: string, fallback: string): Color {
  const context = document.createElement('canvas').getContext('2d');
  if (!context) return new Color(value);
  context.fillStyle = fallback;
  context.fillStyle = value; // a value the browser cannot read leaves the fallback
  context.fillRect(0, 0, 1, 1);
  const [r, g, b] = context.getImageData(0, 0, 1, 1).data;
  return new Color(`rgb(${r}, ${g}, ${b})`);
}

/** The CSS custom properties of the night, read from the canvas, with literals as fallback. */
function palette(canvas: HTMLCanvasElement) {
  const style = typeof getComputedStyle === 'function' ? getComputedStyle(canvas) : null;
  const read = (name: string, fallback: string) => colour(style?.getPropertyValue(name).trim() || fallback, fallback);
  return {
    sky: read('--color-ink-950', '#090b18'),
    ground: read('--color-ink-800', '#161936'),
    light: read('--color-fg', '#ecedf6'),
    glow: read('--color-accent', '#f2b84b')
  };
}

export function createSheepStage({ canvas, still, onpress }: SheepOptions): SheepStage {
  const colours = palette(canvas);
  const renderer = new WebGLRenderer({ canvas, antialias: true, powerPreference: 'low-power' });
  const scene = new Scene();
  scene.background = colours.sky;
  const camera = new PerspectiveCamera(40, 1, 0.5, 120);
  const made: Array<{ dispose(): void }> = [];
  const own = <T extends { dispose(): void }>(thing: T): T => (made.push(thing), thing);

  // Light: a cool moon from the front left, and a soft sky.
  const moonlight = new DirectionalLight(colours.light, 2.4);
  moonlight.position.set(-4, 6, 7);
  scene.add(moonlight, new HemisphereLight(colours.light.clone().lerp(colours.sky, 0.4), colours.ground, 1.3), new AmbientLight(colours.light, 0.25));

  const grass = own(new MeshLambertMaterial({ color: colours.ground.clone().lerp(new Color('#2f6b4f'), 0.55), flatShading: true }));
  const hills = own(new MeshLambertMaterial({ color: colours.ground.clone().lerp(new Color('#24503f'), 0.4), flatShading: true }));
  const wood = own(new MeshLambertMaterial({ color: '#8a6440', flatShading: true }));
  const moonSurface = own(new MeshBasicMaterial({ color: colours.light.clone().lerp(colours.glow, 0.12) }));
  const starDots = own(new PointsMaterial({ color: colours.light, size: 2, sizeAttenuation: false, transparent: true, opacity: 0.8 }));

  // The meadow, two hills, and the moon low over them.
  const ground = own(new CircleGeometry(60, 24));
  const floor = new Mesh(ground, grass);
  floor.rotation.x = -Math.PI / 2;
  scene.add(floor);
  const mound = own(new IcosahedronGeometry(1, 1));
  for (const [x, z, w, h] of [[-13, -20, 14, 3.2], [11, -24, 18, 4.6], [1, -30, 22, 3]]) {
    const hill = new Mesh(mound, hills);
    hill.position.set(x, -0.6, z);
    hill.scale.set(w, h, w * 0.6);
    scene.add(hill);
  }
  const disc = own(new IcosahedronGeometry(1, 2));
  const moon = new Mesh(disc, moonSurface);
  moon.position.set(-7, 5.2, -26);
  moon.scale.setScalar(2.4);
  scene.add(moon);

  const stars = own(new BufferGeometry());
  const dots: number[] = [];
  for (let i = 0; i < 70; i++) { // a fixed pattern, so that every visit shows the same sky
    const a = (i * 2.399) % (2 * Math.PI), r = 12 + ((i * 37) % 25);
    dots.push(Math.cos(a) * r * 1.5, 7 + ((i * 53) % 19) * 0.9, -38);
  }
  stars.setAttribute('position', new Float32BufferAttribute(dots, 3));
  scene.add(new Points(stars, starDots));

  // A few tufts of grass, so that the meadow is not a plain.
  const tuft = own(new ConeGeometry(0.22, 0.6, 4));
  const blade = own(new MeshLambertMaterial({ color: colours.ground.clone().lerp(new Color('#3f8a5f'), 0.6), flatShading: true }));
  for (let i = 0; i < 16; i++) {
    const t = new Mesh(tuft, blade);
    t.position.set(((i * 7) % 13) - 6.5 + (i % 3) * 0.3, 0.2, -1.6 - ((i * 5) % 7) * 0.7 + (i % 2) * 3.4);
    t.scale.setScalar(0.7 + (i % 4) * 0.25);
    scene.add(t);
  }

  // The fence: two posts and three rails, a little turned so that it reads as a fence.
  const post = own(new BoxGeometry(0.22, 1.15, 0.22)), rail = own(new BoxGeometry(0.12, 0.13, 3.4));
  const fence = new Group();
  for (const z of [-1.5, 1.5]) { const p = new Mesh(post, wood); p.position.set(0, 0.57, z); fence.add(p); }
  for (const y of [0.35, 0.65, 0.95]) { const r = new Mesh(rail, wood); r.position.set(0, y, 0); fence.add(r); }
  fence.rotation.y = 0.5;
  scene.add(fence);

  // The flock.
  const kit = own(createKit());
  const herd: Sheep[] = [];
  const levels: number[] = [], turns: number[] = [], pressed: number[] = [], shown: Array<{ x: number; y: number }> = [];
  for (let i = 0; i < flock; i++) {
    const sheep = kit.build();
    herd.push(sheep);
    levels.push(0); turns.push(0); pressed.push(-1); shown.push({ x: 0, y: 0 });
    sheep.look(0);
    scene.add(sheep.group);
  }

  // Frame and size.
  let ratioAt = Math.max(0, ratios.findIndex((r) => r <= Math.max(1, Math.min(2, devicePixelRatio || 1))));
  let width = 0, height = 0, frame = 0, clock = 0, last = 0, paused = false, gone = false, late: number[] = [];
  const target = new Vector3(0, 1.1, 0);
  let span = reach;

  function resize() {
    const w = Math.max(1, canvas.clientWidth), h = Math.max(1, canvas.clientHeight);
    renderer.setPixelRatio(ratios[ratioAt]);
    renderer.setSize(w, h, false);
    width = w; height = h;
    const aspect = w / h;
    camera.aspect = aspect;
    // The view holds `seen` units each side of the fence; the run is longer, so a sheep slides out of view before it wraps.
    const seen = aspect >= 1.2 ? 5.4 : Math.max(2.7, 5.4 * Math.min(1, aspect + 0.05));
    camera.fov = aspect < 1 ? 46 : 40;
    camera.position.set(0.6, 1.9 + (aspect < 1 ? 1.2 : 0), Math.max(7.5, seen / (Math.tan((camera.fov * Math.PI) / 360) * aspect)));
    camera.lookAt(target.set(0, aspect < 1 ? 1.5 : 1.7, 0));
    camera.updateProjectionMatrix();
    span = seen + 1.6;
    draw(); // setSize empties the canvas, and a resize callback runs after the frame
  }
  function place(time: number, dt: number) {
    for (let i = 0; i < flock; i++) {
      const level = levels[i];
      turns[i] += dt / period(level);
      const at = sheepAt(turns[i] * period(level), i, level);
      const age = pressed[i] < 0 ? Infinity : time - pressed[i];
      const bump = age < hop ? Math.sin((age / hop) * Math.PI) : 0;
      const sheep = herd[i];
      const shake = (sheep.group.userData.shake as number | undefined) ?? 0;
      const squash = at.squash - 0.28 * bump * (1 - at.y);
      sheep.group.position.set(at.x * span + Math.sin(time * 70 + i) * shake, at.y * lift + 0.35 * bump, (i % 2 ? 0.3 : -0.3));
      sheep.group.scale.set(1 / Math.sqrt(squash), squash, 1 / Math.sqrt(squash));
      sheep.group.rotation.z = -0.25 * at.y * Math.sign(at.x || 1) + Math.cos(time * 63 + i) * shake;
      sheep.tick(time, time * 0.4 + i, at.y, level);
      shown[i].x = at.x; shown[i].y = at.y;
    }
  }

  function draw() {
    if (gone) return;
    scene.updateMatrixWorld();
    renderer.render(scene, camera);
  }

  function loop(now: number) {
    frame = 0;
    if (gone || paused) return;
    const dt = last ? Math.min(0.1, (now - last) / 1000) : 0;
    const spent = now - last;
    last = now;
    clock += dt;
    if (dt > 0) governor(spent);
    place(clock, dt);
    draw();
    frame = requestAnimationFrame(loop);
  }

  // The pixel ratio steps down when the median of 60 frames is slow, and never goes back up.
  function governor(ms: number) {
    late.push(ms);
    if (late.length < 60) return;
    const sorted = [...late].sort((a, b) => a - b);
    late = [];
    if (sorted[30] > slow && ratioAt < ratios.length - 1) {
      ratioAt++;
      renderer.setPixelRatio(ratios[ratioAt]);
      renderer.setSize(width, height, false);
    }
  }

  function start() {
    if (still || gone || paused || frame) return;
    last = 0;
    frame = requestAnimationFrame(loop);
  }

  // A press on the canvas: the ray first, then the sheep nearest on screen, so that a finger may miss a little.
  const ray = new Raycaster(), pointer = new Vector2(), probe = new Vector3();
  function pick(clientX: number, clientY: number): number {
    const box = canvas.getBoundingClientRect();
    const px = clientX - box.left, py = clientY - box.top;
    pointer.set((px / Math.max(1, box.width)) * 2 - 1, -(py / Math.max(1, box.height)) * 2 + 1);
    scene.updateMatrixWorld();
    ray.setFromCamera(pointer, camera);
    const hits = ray.intersectObjects(herd.map((s) => s.hit), false);
    if (hits.length) return herd.findIndex((s) => s.hit === hits[0].object);
    let best = -1, near = fingers;
    herd.forEach((s, i) => {
      probe.set(0, 0.95, 0).applyMatrix4(s.group.matrixWorld).project(camera);
      const d = Math.hypot(((probe.x + 1) / 2) * box.width - px, ((1 - probe.y) / 2) * box.height - py);
      if (d < near) { near = d; best = i; }
    });
    return best;
  }
  const down = (event: PointerEvent) => {
    const index = pick(event.clientX, event.clientY);
    if (index >= 0) onpress(index);
  };
  canvas.addEventListener('pointerdown', down);

  let settle: ReturnType<typeof setTimeout> | undefined;
  const lost = (event: Event) => { event.preventDefault(); if (frame) cancelAnimationFrame(frame); frame = 0; };
  const back = () => { if (!gone) { resize(); if (still) draw(); else start(); } };
  canvas.addEventListener('webglcontextlost', lost);
  canvas.addEventListener('webglcontextrestored', back);
  const observer = new ResizeObserver(resize);
  observer.observe(canvas);

  resize();
  place(0, 0);
  draw();
  start();

  function check(index: number) {
    if (!Number.isInteger(index) || index < 0 || index >= flock) throw new RangeError(`sheep ${index} is not in the flock of ${flock}`);
  }

  return {
    press(index) {
      check(index);
      if (still) { // one frame at the peak of the reaction, and one at rest after it
        pressed[index] = clock - hop / 2;
        place(clock, 0); draw();
        clearTimeout(settle);
        settle = setTimeout(() => { pressed[index] = -1; if (!gone) { place(clock, 0); draw(); } }, hop * 1000);
        return;
      }
      pressed[index] = clock;
    },
    mood(index, level) {
      check(index);
      levels[index] = Math.min(5, Math.max(0, Math.round(Number.isFinite(level) ? level : 0)));
      herd[index].look(levels[index]);
      if (still || paused) { place(clock, 0); draw(); }
    },
    pause(on) {
      if (gone || on === paused) return;
      paused = on;
      if (on) { if (frame) cancelAnimationFrame(frame); frame = 0; } else if (still) draw(); else start();
    },
    stats() {
      return {
        ratio: renderer.getPixelRatio(), calls: renderer.info.render.calls, triangles: renderer.info.render.triangles, still, lite: ratioAt > 0 && ratios[ratioAt] <= 1,
        memory: { geometries: renderer.info.memory.geometries, textures: renderer.info.memory.textures }
      };
    },
    dispose() {
      if (gone) return;
      gone = true;
      if (frame) cancelAnimationFrame(frame);
      frame = 0;
      clearTimeout(settle);
      observer.disconnect();
      canvas.removeEventListener('pointerdown', down);
      canvas.removeEventListener('webglcontextlost', lost);
      canvas.removeEventListener('webglcontextrestored', back);
      for (const thing of made) thing.dispose();
      scene.traverse((o) => { const m = (o as Mesh).material as Material | undefined; if (m && !Array.isArray(m)) m.dispose(); });
      renderer.dispose();
      if (!renderer.getContext().isContextLost()) renderer.forceContextLoss();
    }
  };
}
