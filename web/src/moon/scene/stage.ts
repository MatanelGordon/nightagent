// The 3D home: one renderer, one loop. It draws the moons and writes the place of each little one to its HTML button,
// which carries the name, the focus and the click.
import { ACESFilmicToneMapping, PerspectiveCamera, Raycaster, Scene, SRGBColorSpace, Vector2, Vector3, Vector4, WebGLRenderer } from 'three';
import type { LookID, MoonPageID, MoonWord, Stage, StageOptions, Tuning } from '../contracts';
import { moments, paces } from '../ui/timing';
import { createGovernor } from './governor';
import { createLittle } from './little';
import { createMoons, facetTones, looks, type Moon } from './moon';
import { createOrbit, EYE, layoutFor, limbOf, stillAngle, wordAt, type Layout, type Point } from './orbit';
import { levelOf } from './palette';
import { createLight } from './rock';
import { createHalo, createRing, createStars, SLOTS } from './sky';
import { hoverStep, spinOf } from './spin';

const CALM_AFTER = 20_000;      // ms without input, after which every second frame is enough
const GAP = 5;                  // px between a little moon and its name
const REACH = 1.2, FINGER = 24; // a little moon is pressed up to 1.2 of its radius, and never less than 24 px, from its middle

const smooth = (from: number, to: number, at: number): number => { const t = Math.max(0, Math.min(1, (at - from) / (to - from))); return t * t * (3 - 2 * t); };
const ease = (from: number, to: number, rate: number, dt: number): number => from + (to - from) * (1 - Math.exp(-rate * dt));

// The size of a word at scale 1, in px. w, h: its name with the gap above it; hint: half of the line below it;
// box: the whole button, and how far below its top the middle of the moon is.
type Size = { moon: number; w: number; h: number; hint: number; box: { w: number; top: number } };
// Where a little moon is on the screen. reach3d: how near a ray must pass, in radii of the big moon; near: the same for near(), in px.
type Place = { x: number; y: number; r: number; name: { w: number; h: number }; world: Vector3; seen: boolean; reach3d: number; near: number };

function measure({ element }: MoonWord, moon: number): Size {
  const part = (name: string) => element.querySelector<HTMLElement>(name);
  const name = part('.word-name'), hint = part('.word-hint'), stone = part('.word-moon');
  return {
    moon, w: name?.offsetWidth ?? 0, h: (name?.offsetHeight ?? 0) + GAP, hint: (hint?.offsetWidth ?? 0) / 2,
    box: { w: element.offsetWidth, top: (stone?.offsetTop ?? 0) + moon / 2 }
  };
}

// still: nothing moves and a frame is drawn only when something changed.
// signal: aborted when the home no longer wants this stage, which may still be waiting for its moon. It lets go at once,
// and never touches the buttons again: by the time the moon arrives they belong to the next stage.
export async function createStage({ canvas, room, words, look, tuning: firstTuning, still, force, signal, onfront, onhot, onslow }: StageOptions): Promise<Stage> {
  const renderer = new WebGLRenderer({ canvas, antialias: true, alpha: true, powerPreference: 'low-power', failIfMajorPerformanceCaveat: !force });
  renderer.toneMapping = ACESFilmicToneMapping; renderer.outputColorSpace = SRGBColorSpace;
  const scene = new Scene(), camera = new PerspectiveCamera(30, 1, 0.1, 80);
  camera.position.z = EYE;
  const boxes = Array.from({ length: SLOTS }, () => new Vector4(0, 0, 0, 0));
  const stars = createStars(room.clientWidth < 700 ? 1100 : 2600), halo = createHalo(), rings = [createRing(boxes), createRing(boxes)];
  scene.add(stars, halo, ...rings);
  let tuning: Tuning = firstTuning;
  const light = createLight(tuning), anisotropy = Math.min(4, renderer.capabilities.getMaxAnisotropy());
  scene.add(light.group);
  const moons = createMoons(scene, anisotropy, light.shared);
  const little = createLittle({ scene, words, shared: light.shared, anisotropy, tones: facetTones });
  little.tune(tuning);
  const orbit = createOrbit(words);
  const governor = createGovernor({ onlevel: resize, onslow });

  let moon: Moon['mesh'] | null = null, shown: LookID = look, width = 0, height = 0;
  let layout: Layout = layoutFor(room.clientWidth, room.clientHeight, still, words.length);
  let sizes = new Map<MoonPageID, Size>();
  let frame = 0, last = 0, odd = false, touched = performance.now(), paused = false, gone = false;
  // The first second: the moon comes a little nearer while the words fall into their orbits.
  const view = { zoom: still ? 1 : 0.86, zoomTo: 1, lean: 0, leanTo: 0, pitch: 0, pitchTo: 0, clear: still ? 0 : 1, clearTo: 0, front: null as MoonPageID | null, time: 0 };
  // called: how far the pointer, a finger or the focus has turned a moon to you; grown: the same for its size and light.
  const places = new Map<MoonPageID, Place>(), grown = new Map<MoonPageID, number>(), called = new Map<MoonPageID, number>();
  const ray = new Raycaster(), spot = new Vector2(), middleOf = new Vector3();
  let hot: MoonPageID | null = null, focused: MoonPageID | null = null, finger: MoonPageID | null = null, chosen: MoonPageID | null = null;
  let pointer: { x: number; y: number } | null = null, pointed = 0, thrown = 0, fall = 0, fallTo = 0;
  // quick: how much faster than in version 4 the sky makes way and returns. falls, rises: s in which a pressed moon falls into the middle and comes back out of it.
  let quick = 1, falls = 0.3, rises = 0.5;

  function resize(): void {
    width = room.clientWidth; height = room.clientHeight;
    layout = layoutFor(width, height, still, words.length);
    renderer.setPixelRatio(Math.min(devicePixelRatio, governor.ratio));
    renderer.setSize(width, height, false);
    stars.material.uniforms.uPixel.value = renderer.getPixelRatio();
    little.lite(governor.lite);
    room.style.setProperty('--moon', `${layout.moon * tuning.size}px`);
    remeasure();
    draw(); // A canvas that changed its size is empty.
  }
  function remeasure(): void {
    sizes = new Map(words.map((word) => [word.id, measure(word, layout.moon * tuning.size)]));
  }

  function colours(): void {
    const now = looks[shown];
    light.look(now);
    little.paint(levelOf(tuning.colour[shown], shown));
    halo.material.uniforms.uColour.value.set(now.halo); halo.material.uniforms.uSun.value = light.shared.uSun.value;
    halo.material.uniforms.uGain.value = now.haloGain; halo.material.uniforms.uWidth.value = now.haloWidth;
    rings.forEach((ring, index) => { ring.material.uniforms.uColour.value.set(now.ring); ring.material.uniforms.uGain.value = index ? 0.75 : 1; });
  }

  async function setLook(id: LookID): Promise<void> {
    const next = await moons.show(id);
    if (gone || !next) return;
    shown = id;
    if (moon) next.mesh.rotation.copy(moon.rotation); else next.mesh.rotation.set(0.1, -Math.PI / 2 - 0.25, 0.06);
    moon = next.mesh;
    little.wear(next.kind, next.textures, looks[id].relief ?? 1);
    colours();
    if (still) draw();
  }

  function move(dt: number): void {
    view.time += dt;
    orbit.step(dt);
    view.zoom = ease(view.zoom, view.zoomTo, 5 * quick, dt);
    view.clear = ease(view.clear, view.clearTo, 9 * quick, dt);
    view.lean = ease(view.lean, view.leanTo, 3, dt);
    view.pitch = ease(view.pitch, view.pitchTo, 4, dt);
    point();
    const wanted = chosen ?? (orbit.state.grabbed ? null : finger) ?? hot ?? focused; // one at a time
    for (const { id } of words) {
      grown.set(id, ease(grown.get(id) ?? 0, id === wanted ? 1 : 0, 9, dt));
      // A pressed moon is gone in an instant, so it shows its icon faster.
      called.set(id, hoverStep(called.get(id) ?? 0, id === wanted, dt * (id === chosen ? 1.9 * Math.max(1, quick) : id === finger ? 1.9 : 1)));
    }
    fall = fallTo ? Math.min(1, fall + dt / falls) : Math.max(0, fall - dt / rises);
    if (!fall && !fallTo) chosen = null;
    // The moon is heavy: it takes only a part of a push.
    if (moon) moon.rotation.y += (0.075 * orbit.state.way + orbit.state.speed * 0.16) * dt;
    stars.rotation.y += (0.002 + orbit.state.speed * 0.012) * dt;
  }

  // The moon under a place of the window, or the name below it. The nearest one wins.
  function pick(x: number, y: number): MoonPageID | null {
    if (!moon) return null;
    spot.set(x / width * 2 - 1, 1 - y / height * 2);
    ray.setFromCamera(spot, camera);
    let best: MoonPageID | null = null, depth = Infinity;
    for (const [id, at] of places) {
      if (!at.seen) continue;
      const away = middleOf.copy(at.world).sub(ray.ray.origin).dot(ray.ray.direction), miss = ray.ray.distanceToPoint(at.world);
      const named = Math.abs(x - at.x) < at.name.w / 2 + 6 && y > at.y && y < at.y + at.r + at.name.h + 4;
      if ((miss < at.reach3d || named) && away < depth) { best = id; depth = away; }
    }
    return best;
  }
  function point(): void {
    // Moons that fly past under a resting mouse do not brake a throw. A hand that moves to one still catches it.
    const now = performance.now(), calm = Math.abs(orbit.state.speed) < 1 || (now - pointed < 150 && now - thrown > 350);
    const next = pointer && calm && !orbit.state.grabbed ? pick(pointer.x, pointer.y) : null;
    if (next === hot) return;
    hot = next;
    orbit.hold(hot !== null);
    onhot(hot);
    if (still) glow();
  }

  function place(): void {
    const radius = layout.radius * view.zoom, middle = { x: width / 2, y: height * (0.5 + layout.centre) };
    camera.aspect = width / height;
    camera.fov = 2 * Math.atan(height / 2 / radius / EYE) * 180 / Math.PI;
    camera.setViewOffset(width, height, 0, -height * layout.centre, width, height);
    const limb = limbOf(radius), ratio = renderer.getPixelRatio();
    const now = layout.rings.map((ring) => ({ ...ring, tilt: still ? ring.tilt : ring.tilt + view.pitch, roll: ring.roll + (still ? 0 : view.lean) }));
    const front = still ? null : orbit.front() as MoonPageID | null;

    rings.forEach((ring, index) => {
      const own = words.filter((word) => word.ring === index), uniforms = ring.material.uniforms;
      ring.visible = own.length > 0 && !(still && index);
      uniforms.uShape.value = [now[index].rx, now[index].rz, now[index].tilt, now[index].roll];
      uniforms.uGrow.value = 1 + orbit.state.swell * 0.13;
      uniforms.uCount.value = still ? 0 : own.length;
      uniforms.uSpeed.value = index ? orbit.state.outerSpeed : orbit.state.speed;
      own.forEach((word, at) => { uniforms.uWords.value[at] = orbit.angle(word.id); });
    });
    const onRing = [0, 0];

    words.forEach((word, index) => {
      const size = sizes.get(word.id);
      if (!size) return;
      const angle = still ? stillAngle(index, words.length) : orbit.angle(word.id), grow = grown.get(word.id) ?? 0;
      // The pressed moon does not make way: it falls to where the line of the transmission begins and is pressed flat into it.
      const own = word.id === chosen, fell = own ? fall ** 2.4 : 0, flat = own ? smooth(0.72, 1, fall) : 0, clear = own ? 0 : view.clear;
      const at = wordAt({ grow, ring: now[word.ring], angle, swell: orbit.state.swell, radius, moon: size.moon, size, width, tall: layout.tall, still, clear }), { scale, close } = at;
      const x = at.x * (1 - fell), y = at.y + (height / 2 - middle.y - at.y) * fell, z = at.z + (2 - at.z) * fell;
      const unit = EYE / (EYE - z) * radius, r = size.moon * scale / 2 * (1 - clear);
      const world: Point = { x: x / unit, y: -y / unit, z };
      // In the still view every icon looks at you.
      little.place(index, world, r / unit, still ? 0 : spinOf(angle, called.get(word.id) ?? 0, tuning.turn), grow, flat);
      const name = { w: size.w * scale, h: size.h * scale }, nameY = y + size.moon * scale / 2 + name.h / 2;
      places.set(word.id, { x: middle.x + x, y: middle.y + y, r, name, world: new Vector3(world.x, world.y, world.z), seen: clear < 0.5 && !fell, reach3d: Math.max(r * REACH, FINGER) / unit, near: r + 62 });
      boxes[index].set((middle.x + x) * ratio, (height - middle.y - nameY) * ratio, name.w / 2 * ratio * (1 - Math.max(clear, fell)), name.h * 0.55 * ratio);
      rings[word.ring].material.uniforms.uDiscs.value[onRing[word.ring]++].set((middle.x + x) * ratio, (height - middle.y - y) * ratio, r * (1 - flat) * ratio);

      const style = word.element.style;
      style.transformOrigin = `50% ${size.box.top}px`;
      style.transform = `translate3d(${(middle.x + x - size.box.w / 2).toFixed(2)}px, ${(middle.y + y - size.box.top).toFixed(2)}px, 0) scale(${scale.toFixed(4)})`;
      style.opacity = ((still ? 1 : Math.max(grow, 0.85 + 0.15 * close)) * (1 - clear) * (1 - smooth(0.1, 0.6, own ? fall : 0))).toFixed(3);
      // The line below the name is often wider than the moon: at the side of a narrow window it moves inwards.
      const middleX = middle.x + x, reach = size.hint * scale + 6;
      style.setProperty('--hint', `${((Math.max(reach, Math.min(width - reach, middleX)) - middleX) / scale).toFixed(1)}px`);
      // The night behind the letters is there only where the bright moon is.
      const gapX = Math.max(0, Math.abs(x) - name.w / 2), gapY = Math.max(0, Math.abs(nameY) - name.h / 2);
      word.element.classList.toggle('leaving', own && fallTo === 1);
      style.setProperty('--veil', Math.max(0, Math.min(1, 1.15 - Math.max(0, Math.hypot(gapX, gapY) / limb - 1) * 5)).toFixed(2));
      style.zIndex = String(Math.round((z + 4) * 30) + 1);
    });
    if (front !== view.front) { view.front = front; onfront(front); }
  }

  // The still view has no loop: a few frames in which the light on the chosen moon fades over, and nothing turns.
  let glowing = 0;
  function glow(): void {
    cancelAnimationFrame(glowing);
    let before = performance.now();
    const next = (at: number) => {
      const wanted = finger ?? hot ?? focused, dt = Math.max(0, Math.min(0.05, (at - before) / 1000));
      let left = 0;
      before = at;
      for (const { id } of words) {
        const to = id === wanted ? 1 : 0, was = grown.get(id) ?? 0, is = was + Math.max(-dt / 0.14, Math.min(dt / 0.14, to - was));
        grown.set(id, is); left += Math.abs(to - is);
      }
      if (gone || paused) return;
      draw();
      if (left > 0) glowing = requestAnimationFrame(next);
    };
    glowing = requestAnimationFrame(next);
  }

  function draw(): void {
    if (gone || !moon) return;
    place();
    stars.material.uniforms.uTime.value = view.time;
    renderer.render(scene, camera);
  }

  function tick(now: number): void {
    frame = requestAnimationFrame(tick);
    const passed = (now - last) / 1000;
    const calm = now - touched > CALM_AFTER && !orbit.state.held && !orbit.state.grabbed;
    odd = !odd;
    if (calm && odd) return;
    last = now;
    move(passed);
    draw();
    if (!calm) governor.measure(passed * 1000);
  }

  function run(): void {
    const wanted = !paused && !still && !document.hidden && !gone;
    if (wanted && !frame) { last = performance.now(); governor.rest(); frame = requestAnimationFrame(tick); }
    if (!wanted && frame) { cancelAnimationFrame(frame); frame = 0; }
  }

  const lost = (event: Event) => { event.preventDefault(); onslow('The graphics card stopped the 3D view.', true); };
  const observer = new ResizeObserver(resize);
  // A font that arrives late, or a hint that changes, makes a word wider while the window keeps its size.
  const letters = new ResizeObserver(() => { if (gone) return; remeasure(); if (still && !paused) draw(); });

  async function dispose(): Promise<{ geometries: number; textures: number } | null> {
    if (gone) return null;
    gone = true;
    run();
    cancelAnimationFrame(glowing);
    observer.disconnect(); letters.disconnect();
    canvas.removeEventListener('webglcontextlost', lost);
    document.removeEventListener('visibilitychange', run);
    // three.js keeps one table for its physical materials outside of every renderer; it holds on to this one until it is freed.
    const used = moon && renderer.properties.get(moon.material) as { uniforms?: { dfgLUT?: { value: { dispose(): void } | null } } };
    used?.uniforms?.dfgLUT?.value?.dispose();
    moons.dispose(); little.dispose();
    for (const thing of [stars, halo, ...rings]) { thing.geometry.dispose(); thing.material.dispose(); }
    const left = { geometries: renderer.info.memory.geometries, textures: renderer.info.memory.textures };
    renderer.dispose();
    if (!renderer.getContext().isContextLost()) renderer.forceContextLoss();
    // Only what the scene has written: the rest of the style of a button belongs to the home.
    for (const { element } of words) {
      for (const name of ['transform-origin', 'transform', 'opacity', 'z-index', '--hint', '--veil']) element.style.removeProperty(name);
      element.classList.remove('leaving');
    }
    room.style.removeProperty('--moon');
    return left;
  }

  canvas.addEventListener('webglcontextlost', lost);
  document.addEventListener('visibilitychange', run);
  signal.addEventListener('abort', () => void dispose(), { once: true });
  resize();
  try { await setLook(look); } catch (error) { await dispose(); throw error; }
  if (!gone) {
    observer.observe(room);
    for (const { element } of words) element.querySelectorAll('.word-name, .word-hint').forEach((part) => letters.observe(part));
  }
  if (!still) orbit.push(2.4);
  draw();
  run();

  return {
    setLook, dispose,
    touch() { touched = performance.now(); },
    push(amount) { if (still) return; if (Math.abs(amount) > 0.15) thrown = performance.now(); orbit.push(amount); },
    // pixels of the front of the inner ring, and pixels per second
    drag(pixels, speed) { if (still) return; thrown = performance.now(); const unit = layout.radius * layout.rings[0].rx * 0.85; orbit.drag(pixels / unit, speed / unit); },
    lean(x, y) { view.leanTo = x; view.pitchTo = y; },
    grab(on) { if (!still) orbit.grab(on); },
    // The mouse is here (null: it left). Which moon is under it is asked again in every frame, because moons move too.
    point(x, y = 0) { pointer = x === null ? null : { x, y }; pointed = performance.now(); if (still) point(); },
    at: pick,
    // A finger is on a moon: it turns at once, before the tap has ended.
    press(id) { finger = id; if (still) glow(); },
    // The keyboard is on a moon: it comes to the front and shows its icon on the way.
    focus(id) { focused = id; orbit.bringToFront(id); touched = performance.now(); if (still) glow(); },
    tune(next) { tuning = next; little.tune(next); light.tune(next); colours(); resize(); },
    front: () => orbit.front() as MoonPageID | null,
    near: (x, y) => [...places.values()].some((at) => Math.hypot(x - at.x, y - at.y) < at.near),
    // While a page opens, the eye flies towards the moon, its word falls into the middle and the others make way.
    // seconds: the length of the whole opening, or of the closing.
    depart(id, seconds) {
      touched = performance.now();
      if (still) return;
      if (seconds) { quick = paces.calm.first / seconds; falls = moments.fall[1] * seconds; }
      view.zoomTo = 1.5; view.clearTo = 1; chosen = id; fallTo = 1;
    },
    // The page closes: the others return. Its own word comes back out of the middle when the line is gone.
    arrive(seconds) {
      touched = performance.now();
      if (seconds) { quick = paces.calm.close / seconds; rises = 0.5 / quick; }
      view.zoomTo = 1; view.clearTo = 0;
    },
    release() { fallTo = 0; finger = null; if (still) glow(); },
    // A page covers the sky: the mouse is elsewhere when it closes, and says so when it moves.
    pause(on) { paused = on; if (on) { pointer = null; point(); } run(); if (!on && still) { draw(); glow(); } },
    running: () => frame !== 0,
    stats: () => ({
      ratio: renderer.getPixelRatio(), calls: renderer.info.render.calls, triangles: renderer.info.render.triangles, still, lite: governor.lite,
      memory: { geometries: renderer.info.memory.geometries, textures: renderer.info.memory.textures }
    }),
    // Where each little moon is and what it shows.
    moons: () => words.flatMap(({ id }) => {
      const at = places.get(id);
      if (!at) return [];
      const angle = orbit.angle(id), hover = called.get(id) ?? 0;
      return [{ id, x: at.x, y: at.y, r: at.r, angle, hover, spin: still ? 0 : spinOf(angle, hover, tuning.turn) }];
    })
  };
}
