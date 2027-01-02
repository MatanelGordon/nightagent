import { describe, expect, it } from 'vitest';
import { readTuning, sunlights } from './tuning';
import { TURN, TURN_FIVE } from './spin';

describe('tuning', () => {
  it('the address changes a value for one visit, and nonsense changes nothing', () => {
    const usual = readTuning('');
    expect(readTuning('?carve=no&sun=1,2&fill=&size=abc')).toEqual(usual);
    expect(readTuning('?sun=0,0,0').sun).toEqual(sunlights.normal);
    const mine = readTuning('?carve=2&sun=-1,0.5,0.2&size=9&moons=8&from=1&to=3', { light: 'side' });
    expect(mine.carve).toBe(2); expect(mine.sun).toEqual([-1, 0.5, 0.2]); expect(mine.size).toBe(1.4);
    expect(mine.turn.to).toBeLessThan(mine.turn.from);
    expect(readTuning('?carve=2&sun=1,0,0', { carve: 'soft' }, ['carve']).carve).toBe(0.6); // the panel was used after the address
  });

  it('the colours: each look has its own step, and the address sets all three for one visit', () => {
    expect(readTuning('', { colour: { 2: 'off' } }).colour).toEqual({ 2: 'off' });
    expect(readTuning('?colour=soft', { colour: { 2: 'off' } }).colour).toEqual({ 1: 'soft', 2: 'soft', 3: 'soft' });
    expect(readTuning('?colour=pink').colour).toEqual({});
    expect(readTuning('?colour=soft', { colour: { 2: 'off' } }, ['colour']).colour).toEqual({ 2: 'off' });
  });

  it('the speed of the transmission: the panel has steps, the address a factor for one visit', () => {
    expect(readTuning('').pace.first).toBe(0.8);
    expect(readTuning('', { speed: 'calm' }).pace.first).toBe(1.5);
    expect(readTuning('?speed=2', { speed: 'calm' }).pace.first).toBe(0.4);
    expect(readTuning('?speed=2', { speed: 'calm' }, ['speed']).pace.first).toBe(1.5);
    expect(readTuning('?speed=100').pace.first).toBe(0.2);
    for (const text of ['?speed=', '?speed=fast']) expect(readTuning(text).pace.first, text).toBe(0.8);
  });

  it('four or five moons turn nearer to the middle of the side, and moons= changes nothing', () => {
    expect(readTuning('').turn).toEqual(TURN_FIVE);
    expect(readTuning('').turn.to).toBeGreaterThan(TURN.to);
    expect(readTuning('?moons=8')).toEqual(readTuning(''));
    expect(readTuning('?moons=5').size).toBe(1);
  });
});
