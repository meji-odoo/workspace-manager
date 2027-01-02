// @vitest-environment jsdom
import { afterEach, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { ChangedModules, ForwardPorts, UpdateFromBase, forwardPortSeed, testTagsOf } from './automation';
import type { ForwardPort, Workspace } from './api';

afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

const w = { ID: 'w1', Repos: [{ Name: 'community', Path: '/ws/community' }] } as Workspace;

it('shows the changed modules and uses them as test tags, modules or -u', async () => {
  vi.stubGlobal('go', { manager: { Manager: { ChangedModules: vi.fn().mockResolvedValue(['point_of_sale', 'pos_restaurant']) } } });
  const test = vi.fn(), upgrade = vi.fn(), restart = vi.fn().mockResolvedValue(undefined);
  render(<ChangedModules w={w} active running test={test} upgrade={upgrade} restart={restart}/>);
  await screen.findByText('pos_restaurant');
  fireEvent.click(screen.getByRole('button', { name: 'Use as test tags' }));
  expect(test).toHaveBeenCalledWith('/point_of_sale,/pos_restaurant');
  fireEvent.click(screen.getByRole('button', { name: 'Use as modules' }));
  expect(upgrade).toHaveBeenCalledWith('point_of_sale,pos_restaurant');
  fireEvent.click(screen.getByRole('button', { name: 'Restart Odoo updating them' }));
  expect(restart).toHaveBeenCalledWith('point_of_sale,pos_restaurant');
  expect(testTagsOf([])).toBe('');
});

it('restarts Odoo updating the modules the update changed', async () => {
  const update = vi.fn().mockResolvedValue({ Report: 'community: task rebased on odoo/master', Modules: ['stock'], Conflict: '', Files: null });
  vi.stubGlobal('go', { manager: { Manager: { UpdateFromBase: update } } });
  const restart = vi.fn().mockResolvedValue(undefined), changed = vi.fn();
  render(<UpdateFromBase w={w} running restart={restart} send={vi.fn()} changed={changed}/>);
  fireEvent.click(screen.getByRole('button', { name: 'Update from base' }));
  await screen.findByText('Odoo restarted updating 1 modules.');
  expect(restart).toHaveBeenCalledWith('stock');
  expect(changed).toHaveBeenCalled();
});

it('stops at a conflict, hands it to Claude or aborts the rebase', async () => {
  const abort = vi.fn().mockResolvedValue(undefined);
  vi.stubGlobal('go', { manager: { Manager: { AbortRebase: abort,
    UpdateFromBase: vi.fn().mockResolvedValue({ Report: 'community: conflict', Modules: ['stock'], Conflict: 'community', Files: ['addons/stock/a.py'] }) } } });
  const restart = vi.fn(), send = vi.fn().mockResolvedValue(undefined);
  render(<UpdateFromBase w={w} running restart={restart} send={send} changed={vi.fn()}/>);
  fireEvent.click(screen.getByRole('button', { name: 'Update from base' }));
  await screen.findByText('Conflict in community');
  expect(restart).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button', { name: 'Resolve with Claude' }));
  const prompt = send.mock.calls[0][0] as string;
  expect(prompt).toContain('/ws/community');
  expect(prompt).toContain('- addons/stock/a.py');
  expect(prompt).toContain('git rebase --continue');
  expect(prompt).toContain('Do not push');
  fireEvent.click(await screen.findByRole('button', { name: 'Abort rebase' }));
  await vi.waitFor(() => expect(abort).toHaveBeenCalledWith('w1', 'community'));
});

it('lists forward-port conflicts and prepares their workspace', () => {
  const port: ForwardPort = { Repo: 'odoo/odoo', URL: 'https://github.com/odoo/odoo/pull/9', Title: '[FW][FIX] pos: x', Branch: 'saas-19.1-x-fw', Base: 'saas-19.1', Number: 9, Files: ['addons/pos/a.py'] };
  const open = vi.fn();
  render(<ForwardPorts ports={[port]} open={open}/>);
  fireEvent.click(screen.getByRole('button', { name: /pos: x/ }));
  expect(open).toHaveBeenCalledWith(port);
  const seed = forwardPortSeed(port);
  expect(seed).toMatchObject({ Name: '[FIX] pos: x', Base: 'saas-19.1', Branch: 'saas-19.1-x-fw', PR: port.URL, AutoClaude: true });
  expect(seed.Prompt).toContain('- addons/pos/a.py');
  expect(seed.Prompt).toContain('Do not push');
});
