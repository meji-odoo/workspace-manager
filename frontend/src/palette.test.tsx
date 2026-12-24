// @vitest-environment jsdom
import { afterEach, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { DiskUsageDialog, Palette, filterCommands, formatSize, type Command } from './palette';
import type { Workspace } from './api';

afterEach(() => { cleanup(); vi.unstubAllGlobals(); });
Element.prototype.scrollIntoView = () => {};

const commands = (run = vi.fn()): Command[] => [
  { group: 'POS refund', label: 'Open Odoo', run },
  { group: 'POS refund', label: 'Open Odoo in debug mode with assets', run },
  { group: 'Go to', label: 'Food delivery', run },
  { group: 'App', label: 'Disk usage', run },
];

it('matches every typed word in the group or the label', () => {
  expect(filterCommands(commands(), 'odoo assets').map(c => c.label)).toEqual(['Open Odoo in debug mode with assets']);
  expect(filterCommands(commands(), 'go food').map(c => c.label)).toEqual(['Food delivery']);
  expect(filterCommands(commands(), '')).toHaveLength(4);
});

it('runs the command chosen with the arrows and Enter, then closes', () => {
  const run = vi.fn();
  const close = vi.fn();
  render(<Palette commands={commands(run)} close={close}/>);
  const input = screen.getByRole('combobox');
  fireEvent.change(input, { target: { value: 'odoo' } });
  fireEvent.keyDown(input, { key: 'ArrowDown' });
  expect(screen.getByRole('option', { selected: true }).textContent).toContain('with assets');
  fireEvent.keyDown(input, { key: 'Enter' });
  expect(close).toHaveBeenCalled();
  expect(run).toHaveBeenCalledTimes(1);
  fireEvent.keyDown(input, { key: 'Escape' });
  expect(close).toHaveBeenCalledTimes(2);
});

it('lists workspaces by size with a total', async () => {
  const workspaces = [{ ID: 'a', Name: 'Small', Database: 'wm_a' }, { ID: 'b', Name: 'Big', Database: 'wm_b' }] as Workspace[];
  vi.stubGlobal('go', { manager: { Manager: { DiskUsage: vi.fn().mockResolvedValue([
    { ID: 'a', Folder: 5 * 1024 ** 2, Database: -1 }, { ID: 'b', Folder: 2 * 1024 ** 3, Database: 300 * 1024 ** 2 },
  ]) } } });
  render(<DiskUsageDialog workspaces={workspaces} open={() => {}} close={() => {}}/>);
  const rows = await screen.findAllByRole('row');
  expect(rows.map(r => r.textContent)).toEqual([
    'WorkspaceFolderDatabaseTotal', 'All 2 workspaces2.0 GB300 MB2.3 GB', 'Big2.0 GB300 MB2.3 GB', 'Small5 MB—5 MB',
  ]);
  expect(formatSize(1536)).toBe('2 KB');
});
