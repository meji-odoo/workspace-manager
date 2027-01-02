// @vitest-environment jsdom
import { afterEach, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { SelfReview, reviewFile } from './selfreview';
import { AskHost } from './forms';
import type { Workspace } from './api';

afterEach(() => { cleanup(); vi.unstubAllGlobals(); localStorage.clear(); });

it('runs the review in its own conversation, records a finding and sends it to the workspace conversation to fix', async () => {
  const start = vi.fn().mockResolvedValue('review these changes');
  const showFinding = vi.fn().mockResolvedValue('show it');
  const finding = { ID: 'f1', Repo: 'community', File: 'a.py', Line: 3, Severity: 'high', Title: 'Missing check', Detail: 'No access check.', Suggestion: 'Add one.' };
  vi.stubGlobal('go', { manager: { Manager: {
    Skills: vi.fn().mockResolvedValue([{ Name: 'my-review', Path: '/s/my-review/SKILL.md' }, { Name: 'odoo-git', Path: '/s/odoo-git/SKILL.md' }]),
    StartSelfReview: start,
    SelfReview: vi.fn().mockResolvedValue({ Ready: true, Updated: '2026-12-29T10:00:00Z', Findings: [finding] }),
    ShowFinding: showFinding,
  } } });
  const send = vi.fn().mockResolvedValue(undefined);
  const review = vi.fn().mockResolvedValue(undefined);
  const askReview = vi.fn().mockResolvedValue(undefined);
  render(<><AskHost/><SelfReview w={{ ID: 'w1', Database: 'db1' } as Workspace} active start={review} ask={askReview} send={send}
    terminal={() => null} hasTerminal={false} serverRunning/></>);
  // Skills ending with "review" are chosen until you choose others.
  await waitFor(() => expect(screen.getByRole('checkbox', { name: 'my-review' })).toHaveProperty('checked', true));
  expect(screen.getByRole('checkbox', { name: 'odoo-git' })).toHaveProperty('checked', false);
  await screen.findByText('Missing check');
  fireEvent.click(screen.getByRole('button', { name: 'Ask Claude to fix' }));
  expect(send).toHaveBeenCalledWith(expect.stringContaining('community/a.py:3 (high) Missing check'));
  // A video is asked for in the review conversation, with the note typed in the dialog.
  fireEvent.click(screen.getByRole('button', { name: 'Record video' }));
  const dialog = await screen.findByRole('dialog');
  fireEvent.change(within(dialog).getByRole('textbox'), { target: { value: 'use a table' } });
  fireEvent.click(within(dialog).getByRole('button', { name: 'Record video' }));
  await waitFor(() => expect(askReview).toHaveBeenCalledWith('show it'));
  expect(showFinding).toHaveBeenCalledWith('w1', 'f1', 'video', 'use a table');
  expect(screen.getByRole('button', { name: 'Claude is on it…' })).toHaveProperty('disabled', true);
  fireEvent.click(screen.getByRole('button', { name: 'Skip' }));
  expect(screen.queryByText('Missing check')).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Show 1 skipped' }));
  expect(screen.getByRole('button', { name: 'Restore' })).toBeTruthy();
  fireEvent.click(screen.getByRole('button', { name: 'Run self review' }));
  await waitFor(() => expect(start).toHaveBeenCalledWith('w1', ['my-review']));
  expect(review).toHaveBeenCalledWith('review these changes');
  expect(send).toHaveBeenCalledTimes(1);
});

it('shows the video and pictures Claude made of a finding', async () => {
  const finding = { ID: 'f1', Repo: 'community', File: 'a.py', Line: 3, Severity: 'high', Title: 'Missing check', Detail: '', Suggestion: '',
    Proof: { Result: 'Reproduced', Note: 'The total is wrong.', Updated: '2026-12-29T10:00:00Z', Files: ['total.webm', 'total.png'] } };
  vi.stubGlobal('go', { manager: { Manager: {
    Skills: vi.fn().mockResolvedValue([]),
    SelfReview: vi.fn().mockResolvedValue({ Ready: true, Updated: '2026-12-29T10:00:00Z', Findings: [finding] }),
    MediaAddress: vi.fn().mockResolvedValue('http://127.0.0.1:5/secret'),
  } } });
  const none = vi.fn();
  const { container } = render(<SelfReview w={{ ID: 'w 1' } as Workspace} active start={none} ask={none} send={none} terminal={() => null} hasTerminal={false} serverRunning={false}/>);
  await screen.findByText('Reproduced');
  expect(screen.getByText('The total is wrong.')).toBeTruthy();
  // Videos come from the local media server, pictures from the window's own address.
  await waitFor(() => expect(container.querySelector('video')?.getAttribute('src')).toBe('http://127.0.0.1:5/secret' + reviewFile('w 1', 'total.webm')));
  expect(reviewFile('w 1', 'total.webm')).toBe('/review-file/w%201/total.webm');
  expect(screen.getByRole('img', { name: 'total.png' }).getAttribute('src')).toBe('/review-file/w%201/total.png');
  // They open in a popup; the arrow keys and the buttons go through them.
  fireEvent.click(screen.getByRole('button', { name: 'View total.webm' }));
  let viewer = screen.getByRole('dialog', { name: 'total.webm' });
  expect(viewer.querySelector('video')?.autoplay).toBe(true);
  expect(within(viewer).getByText('1 / 2')).toBeTruthy();
  fireEvent.keyDown(window, { key: 'ArrowRight' });
  viewer = screen.getByRole('dialog', { name: 'total.png' });
  expect(within(viewer).getByRole('img', { name: 'total.png' })).toBeTruthy();
  fireEvent.click(within(viewer).getByRole('button', { name: 'Next' }));
  expect(screen.getByRole('dialog', { name: 'total.webm' })).toBeTruthy();
  fireEvent.click(screen.getByRole('button', { name: 'Previous' }));
  expect(screen.getByRole('dialog', { name: 'total.png' })).toBeTruthy();
  fireEvent.keyDown(window, { key: 'Escape' });
  expect(screen.queryByRole('dialog')).toBeNull();
  // Without a running Odoo, Claude cannot show a finding.
  expect(screen.getByRole('button', { name: 'Record video' })).toHaveProperty('disabled', true);
});

it('records videos of all the findings not skipped in one message', async () => {
  const make = (id: string, title: string) => ({ ID: id, Repo: 'community', File: 'a.py', Line: 3, Severity: 'high', Title: title, Detail: '', Suggestion: '', Proof: null });
  const showFindings = vi.fn().mockResolvedValue('show them');
  vi.stubGlobal('go', { manager: { Manager: {
    Skills: vi.fn().mockResolvedValue([]),
    SelfReview: vi.fn().mockResolvedValue({ Ready: true, Updated: '2026-12-29T10:00:00Z', Findings: [make('f1', 'First'), make('f2', 'Second'), make('f3', 'Third')] }),
    ShowFindings: showFindings,
  } } });
  const askReview = vi.fn().mockResolvedValue(undefined);
  const none = vi.fn();
  const { rerender } = render(<><AskHost/><SelfReview w={{ ID: 'w1', Database: 'db1' } as Workspace} active start={none} ask={askReview} send={none}
    terminal={() => null} hasTerminal={false} serverRunning={false}/></>);
  await screen.findByText('Second');
  // Without a running Odoo, nothing can be recorded.
  expect(screen.getByRole('button', { name: 'Record all videos (3)' })).toHaveProperty('disabled', true);
  rerender(<><AskHost/><SelfReview w={{ ID: 'w1', Database: 'db1' } as Workspace} active start={none} ask={askReview} send={none}
    terminal={() => null} hasTerminal={false} serverRunning/></>);
  fireEvent.click(screen.getAllByRole('button', { name: 'Skip' })[1]);
  fireEvent.click(screen.getByRole('button', { name: 'Record all videos (2)' }));
  const dialog = await screen.findByRole('dialog');
  fireEvent.click(within(dialog).getByRole('button', { name: 'Record all videos' }));
  await waitFor(() => expect(askReview).toHaveBeenCalledWith('show them'));
  expect(showFindings).toHaveBeenCalledWith('w1', ['f1', 'f3'], 'video', '');
  expect(screen.getByRole('button', { name: 'Claude is recording…' })).toHaveProperty('disabled', true);
  expect(screen.getAllByRole('button', { name: 'Claude is on it…' })).toHaveLength(2);
});
