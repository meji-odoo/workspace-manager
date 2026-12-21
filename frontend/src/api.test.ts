import { describe, expect, it } from 'vitest';
import { discoverRunbot, lines } from './api';

describe('Runbot link discovery', () => {
  it('prefers a build link over a batch link', () => {
    const build = 'https://runbot.odoo.com/runbot/batch/1/build/2';
    expect(discoverRunbot({ checks: ['https://runbot.odoo.com/runbot/batch/1', build] })).toBe(build);
  });
  it('ignores other check providers and malformed IDs', () => {
    expect(discoverRunbot({ checks: ['https://example.com/runbot/build/2','https://runbot.odoo.com/runbot/build/invalid'] })).toBe('');
  });
});
it('keeps spaces in individual command arguments', () => {
  expect(lines(' --dev=all\n\n--screenshots=/tmp/test images\r\n')).toEqual(['--dev=all','--screenshots=/tmp/test images']);
});
