// @vitest-environment jsdom
import { afterEach, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { PullRequestComments } from './prcomments';
import type { PRComments, Workspace } from './api';

afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

const pr: PRComments = { Repo: 'odoo/odoo', URL: 'https://github.com/odoo/odoo/pull/7', Title: 'Fix totals', State: 'OPEN', Branch: 'b', Number: 7,
  Threads: [
    { Path: 'addons/point_of_sale/a.py', Line: 4, DiffHunk: '@@ -1 +1 @@\n+total = 0', Resolved: false, Outdated: false, Comments: [{ Author: 'rev', Body: 'Use sum() here', URL: '', Created: '', State: '' }] },
    { Path: 'b.py', Line: 2, DiffHunk: '', Resolved: true, Outdated: false, Comments: [{ Author: 'rev', Body: 'Old remark', URL: '', Created: '', State: '' }] },
  ],
  Comments: [{ Author: 'rev', Body: 'Please add a test', URL: '', Created: '', State: 'CHANGES_REQUESTED' }] };

it('lists the open review threads and hands them to Claude', async () => {
  vi.stubGlobal('go', { manager: { Manager: { PullRequestComments: vi.fn().mockResolvedValue([pr]) } } });
  const send = vi.fn().mockResolvedValue(undefined);
  render(<PullRequestComments w={{ ID: 'w1' } as Workspace} active hasToken send={send} openSettings={() => {}}/>);
  await screen.findByText('Use sum() here');
  expect(screen.queryByText('Old remark')).toBeNull();
  fireEvent.click(screen.getAllByRole('button', { name: 'Ask Claude to implement' })[0]);
  const text = send.mock.calls[0][0] as string;
  expect(text).toContain('https://github.com/odoo/odoo/pull/7');
  expect(text).toContain('odoo/addons/point_of_sale/a.py:4');
  expect(text).toContain('rev:\nUse sum() here');
  expect(text).toContain('+total = 0');
  expect(text).toContain('Do not commit');
  fireEvent.click(screen.getByRole('button', { name: 'Ask Claude to address all 1 open' }));
  expect(send.mock.calls[1][0]).toContain('Address these 1 open review comments');
  fireEvent.click(screen.getByRole('checkbox', { name: 'Show resolved threads' }));
  expect(screen.getByText('Old remark')).toBeTruthy();
});

it('asks for a token first', () => {
  const openSettings = vi.fn();
  render(<PullRequestComments w={{ ID: 'w1' } as Workspace} active hasToken={false} send={vi.fn()} openSettings={openSettings}/>);
  fireEvent.click(screen.getByRole('button', { name: 'Open Settings' }));
  expect(openSettings).toHaveBeenCalled();
});
