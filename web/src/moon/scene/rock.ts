// The one stone of this sky and the one sun over it. The big moon and the little ones use the same material, the same
// textures and the same lights, so a change here changes all of them together.
//
// three.js does the physical part (MeshPhysicalMaterial: rough dust, no metal, a directional sun, a hemisphere of
// earthshine, ACES, sRGB). The pieces added below are what it has no switch for: the normal map in the space of the sphere,
// the engraving, and the round shadows that moons throw on each other.
import { Color, DirectionalLight, Group, HemisphereLight, MeshPhysicalMaterial, Vector3, Vector4, type IUniform, type Texture } from 'three';
import type { Tuning } from '../contracts';
import { EXTENT, LIP, SLOPE } from './engrave';
import type { Look } from './moon';

export const BALLS = 8;

// What every stone of the scene shares: the sun, the colours of the look and where the little moons are.
export type Shared = {
  uSun: IUniform<Vector3>; uSea: IUniform<Color>; uLand: IUniform<Color>; uRim: IUniform<Color>;
  uRimPower: IUniform<number>; uRimGain: IUniform<number>; uShadows: IUniform<number>; uShine: IUniform<number>; uBalls: IUniform<Vector4[]>;
};
export type Light = { group: Group; shared: Shared; tune(next: Tuning): void; look(look: Look): void };
export type StoneTextures = { albedo: Texture; normal: Texture };
export type Rock = { material: MeshPhysicalMaterial; uniforms: Shared & { uTurn: IUniform<number>; uRelief: IUniform<number> } };

export function createLight(tuning: Tuning): Light {
  const sun = new DirectionalLight('#fff', 1), sky = new HemisphereLight('#fff', '#000', 1), group = new Group();
  group.add(sun, sky);
  const shared: Shared = {
    uSun: { value: new Vector3() }, uSea: { value: new Color() }, uLand: { value: new Color() }, uRim: { value: new Color() },
    uRimPower: { value: 3 }, uRimGain: { value: 0 }, uShadows: { value: 1 }, uShine: { value: 0 },
    uBalls: { value: Array.from({ length: BALLS }, () => new Vector4(0, 0, 0, 0)) } // the little moons: where, and how large
  };
  let now = tuning;
  return {
    group, shared,
    tune(next) { now = next; },
    look(look) {
      shared.uSun.value.set(...now.sun).normalize();
      sun.position.copy(shared.uSun.value).multiplyScalar(20);
      sun.color.set(look.sunlight); sun.intensity = look.power * now.power;
      sky.color.set(look.sky); sky.groundColor.set(look.ground); sky.intensity = look.fill * now.fill;
      shared.uSea.value.set(look.sea ?? '#fff'); shared.uLand.value.set(look.land ?? '#fff'); shared.uRim.value.set(look.rim);
      shared.uRimPower.value = look.rimPower; shared.uRimGain.value = look.rimGain;
      shared.uShadows.value = now.shadows; shared.uShine.value = look.power * 0.25 * now.fill;
    }
  };
}

const vertexPars = /* glsl */ `
  varying vec3 vObject, vPlace, vBall;
  uniform float uTurn;
  void main() {`;
const vertexPlace = /* glsl */ `
  #include <begin_vertex>
  vObject = position;
  vPlace = (modelMatrix * vec4(position, 1.0)).xyz;
  vBall = vPlace - modelMatrix[3].xyz;
  #ifdef USE_MAP
    vMapUv.x += uTurn;
  #endif`;

const fragmentPars = /* glsl */ `
  varying vec3 vObject, vPlace, vBall;
  uniform vec3 uSun, uSea, uLand, uRim; uniform float uRimPower, uRimGain, uShadows, uRelief;
  uniform mat3 normalMatrix;
  #ifdef USE_MAP
    uniform sampler2D uNormal;
  #endif
  #ifdef ENGRAVED
    uniform sampler2D uCut; uniform vec3 uSunHere, uEyeHere; uniform vec4 uTint; uniform float uCarve, uBoost, uShine;
    const float DEEP = 0.06; // of the groove, in radii of the moon
    vec2 onCut(vec2 at) { return vec2(0.5, 0.5) + vec2(at.x, -at.y) / ${(2 * EXTENT).toFixed(3)}; }
    float heightAt(vec2 at) { return texture2D(uCut, onCut(at)).b * ${((1 + LIP) * 255 / 254).toFixed(5)} - 1.0; }
  #else
    uniform vec4 uBalls[${BALLS}];
  #endif
  void main() {`;

// The stone: seas and highlands, then the walls of the engraving.
const fragmentMap = /* glsl */ `
  float sunHeight = dot(normalize(vBall), uSun), sunlight = 1.0, skylight = 1.0;
  #ifdef USE_MAP
    diffuseColor.rgb = mix(uSea, uLand, smoothstep(0.08, 0.62, texture2D(map, vMapUv LOD_BIAS).r));
  #endif
  vec3 slope = vec3(0.0);
  #ifdef ENGRAVED
    vec3 here = normalize(vObject);
    vec2 cutAt = here.xy;
    float face = smoothstep(0.25, 0.45, here.z), deep = DEEP * uCarve;
    // The floor lies deeper than the surface, so it moves against the edge when the moon turns.
    float upright = max(dot(uEyeHere, here), 0.35);
    vec2 aside = (uEyeHere.xy - here.xy * upright) / upright;
    for (int i = 0; i < 3; i++) cutAt = here.xy + aside * heightAt(cutAt) * deep * face;
    vec4 cut = texture2D(uCut, onCut(cutAt));
    float height = cut.b * ${((1 + LIP) * 255 / 254).toFixed(5)} - 1.0;
    slope = vec3(cut.r - ${(127 / 255).toFixed(5)}, ${(127 / 255).toFixed(5)} - cut.g, 0.0) * ${(2 * SLOPE * 256 / (2 * EXTENT)).toFixed(3)} * deep * face;
    // A real shadow in the groove: walk towards the sun and look whether a wall is in the way.
    float climb = dot(uSunHere, here);
    vec2 way = uSunHere.xy - here.xy * climb;
    float dark = 0.0, reach = min(deep * 1.3 / max(climb, 0.08), 0.3);
    for (int i = 1; i <= STEPS; i++) {
      float go = reach * (float(i) - 0.5) / float(STEPS);
      dark = max(dark, (heightAt(cutAt + way * go) - height) * deep - max(climb, 0.0) * go);
    }
    sunlight *= 1.0 - face * smoothstep(0.0, 0.011, dark) * 0.94;
    float open = mix(1.0, cut.a * 1.004, face * min(uCarve, 1.0));
    skylight *= open; sunlight *= mix(1.0, open, 0.85);
    diffuseColor.rgb *= 1.0 + face * 0.3 * clamp(height * 8.0, 0.0, 1.0); // fresh dust at the edge
  #endif
  #ifdef USE_MAP
    // Mountains beyond the terminator do not catch a sun that the ball hides.
    sunlight *= smoothstep(-0.05, 0.14, sunHeight);
  #endif
  #ifdef ENGRAVED
    // The shadow of the big moon, a cylinder with a soft edge.
    float along = dot(vPlace, uSun);
    if (along < 0.0) sunlight *= 1.0 - uShadows * 0.96 * (1.0 - smoothstep(0.9, 1.08, length(vPlace - along * uSun)));
  #else
    for (int i = 0; i < ${BALLS}; i++) {
      vec3 ball = uBalls[i].xyz - vPlace;
      float towards = dot(ball, uSun), soft = 0.018 + 0.028 * max(towards, 0.0);
      if (towards > 0.0) sunlight *= 1.0 - uShadows * 0.93 * (1.0 - smoothstep(uBalls[i].w - soft, uBalls[i].w + soft, length(ball - towards * uSun))) * step(0.001, uBalls[i].w);
    }
  #endif`;

// The colour of a little moon. It replaces the hue of the rock and keeps its light and dark, so craters and dust stay; bright
// dust is a little paler. a: 0 leaves the rock as it is.
const fragmentColour = /* glsl */ `
  #include <color_fragment>
  #ifdef ENGRAVED
    const vec3 SEEN = vec3(0.2126, 0.7152, 0.0722);
    float grey = dot(diffuseColor.rgb, SEEN);
    diffuseColor.rgb = mix(diffuseColor.rgb, grey * mix(uTint.rgb, vec3(dot(uTint.rgb, SEEN)), 0.12 * smoothstep(0.35, 0.8, grey)), uTint.a);
  #endif`;

const fragmentNormal = /* glsl */ `
  #ifdef USE_MAP
    // East and north of a point of the sphere are known, so the normal map needs no tangents.
    vec3 stone = normalize(vObject), east = normalize(cross(vec3(0.0, 1.0, 0.0), stone)), north = cross(stone, east);
    vec3 bump = texture2D(uNormal, vMapUv LOD_BIAS).xyz * 2.0 - 1.0;
    float relief = uRelief;
    #ifdef ENGRAVED
      relief *= 1.0 - 0.5 * face * (1.0 - smoothstep(0.6, 0.85, length(here.xy))); // smoother ground, so that craters do not compete with the icon
    #endif
    normal = normalize(normalMatrix * normalize(normalize((east * bump.x + north * bump.y) * relief + stone * bump.z) - slope));
  #else
    normal = normalize(normal - normalize(normalMatrix[0]) * slope.x - normalize(normalMatrix[1]) * slope.y);
  #endif`;

const fragmentLights = /* glsl */ `
  #include <lights_fragment_end>
  reflectedLight.directDiffuse *= sunlight; reflectedLight.directSpecular *= sunlight;
  reflectedLight.indirectDiffuse *= skylight; reflectedLight.indirectSpecular *= skylight;
  #ifdef ENGRAVED
    // Moonshine: the lit side of the big moon shines on the little ones near it, as the Earth does on ours.
    float far = length(vPlace);
    float shine = max(0.2 + 0.8 * dot(inverseTransformDirection(normal, viewMatrix), -vPlace / far), 0.0) * (0.55 + 0.45 * dot(vPlace / far, uSun)) / (far * far);
    reflectedLight.indirectDiffuse += BRDF_Lambert(material.diffuseColor) * uLand * shine * uShine * skylight;
    reflectedLight.directDiffuse *= 1.0 + 0.32 * uBoost; reflectedLight.indirectDiffuse *= 1.0 + 1.6 * uBoost;
  #endif
  float limb = pow(1.0 - max(dot(normalize(vBall), normalize(cameraPosition - vPlace)), 0.0), uRimPower);
  vec3 rim = uRim * uRimGain;
  #ifdef ENGRAVED
    // The rim of a tinted moon takes its colour, and a little more of it when it is chosen.
    rim = mix(rim, uTint.rgb * (uRimGain * 0.6 + uBoost * 0.35), uTint.a * 0.7);
  #endif
  totalEmissiveRadiance += rim * limb * smoothstep(-0.75, 0.6, sunHeight);`;

type RockOptions = { shared: Shared; textures?: StoneTextures; facets?: boolean; engraved?: boolean; own?: Record<string, IUniform> };

// facets: look 3, one colour for each face. engraved: a little moon; it has its own map, and its own view of sun and eye.
export function createRock({ shared, textures, facets = false, engraved = false, own = {} }: RockOptions): Rock {
  const material = new MeshPhysicalMaterial({
    roughness: 0.95, metalness: 0, diffuseRoughness: 1, specularIntensity: 0.3, flatShading: facets, vertexColors: facets, map: facets ? null : textures?.albedo ?? null
  });
  material.defines = { ...material.defines, LOD_BIAS: engraved ? ', -0.6' : '', STEPS: 9, ...(engraved && { ENGRAVED: 1 }) };
  const uniforms = { ...shared, uTurn: { value: 0 }, uRelief: { value: 1 }, ...(textures && { uNormal: { value: textures.normal } }), ...own };
  material.onBeforeCompile = (shader) => {
    Object.assign(shader.uniforms, uniforms);
    shader.vertexShader = shader.vertexShader.replace('void main() {', vertexPars).replace('#include <begin_vertex>', vertexPlace);
    shader.fragmentShader = shader.fragmentShader.replace('void main() {', fragmentPars).replace('#include <map_fragment>', fragmentMap).replace('#include <color_fragment>', fragmentColour)
      .replace('#include <normal_fragment_maps>', fragmentNormal).replace('#include <lights_fragment_end>', fragmentLights);
  };
  material.customProgramCacheKey = () => `rock ${facets} ${engraved}`;
  return { material, uniforms };
}
