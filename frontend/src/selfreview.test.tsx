// @vitest-environment jsdom
import { afterEach, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { SelfReview } from './selfreview';
import type { Workspace } from './api';

afterEach(() => { cleanup(); vi.unstubAllGlobals(); localStorage.clear(); });

it('runs the review in a new conversation and sends a finding to the open one to fix', async () => {
  const start = vi.fn().mockResolvedValue('review these changes');
  const finding = { ID: 'f1', Repo: 'community', File: 'a.py', Line: 3, Severity: 'high', Title: 'Missing check', Detail: 'No access check.', Suggestion: 'Add one.' };
  vi.stubGlobal('go', { manager: { Manager: {
    Skills: vi.fn().mockResolvedValue([{ Name: 'my-review', Path: '/s/my-review/SKILL.md' }, { Name: 'odoo-git', Path: '/s/odoo-git/SKILL.md' }]),
    StartSelfReview: start,
    SelfReview: vi.fn().mockResolvedValue({ Ready: true, Updated: '2026-12-29T10:00:00Z', Findings: [finding] }),
  } } });
  const send = vi.fn().mockResolvedValue(undefined);
  const fresh = vi.fn(async (prompt: () => Promise<string>) => { await prompt(); return true; });
  render(<SelfReview w={{ ID: 'w1' } as Workspace} active start={fresh} send={send} showClaude={() => {}}/>);
  // Skills ending with "review" are chosen until you choose others.
  await waitFor(() => expect(screen.getByRole('checkbox', { name: 'my-review' })).toHaveProperty('checked', true));
  expect(screen.getByRole('checkbox', { name: 'odoo-git' })).toHaveProperty('checked', false);
  await screen.findByText('Missing check');
  fireEvent.click(screen.getByRole('button', { name: 'Ask Claude to fix' }));
  expect(send).toHaveBeenCalledWith(expect.stringContaining('community/a.py:3 (high) Missing check'));
  fireEvent.click(screen.getByRole('button', { name: 'Skip' }));
  expect(screen.queryByText('Missing check')).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: 'Show 1 skipped' }));
  expect(screen.getByRole('button', { name: 'Restore' })).toBeTruthy();
  fireEvent.click(screen.getByRole('button', { name: 'Run self review' }));
  await waitFor(() => expect(start).toHaveBeenCalledWith('w1', ['my-review']));
  expect(fresh).toHaveBeenCalledTimes(1);
  await expect(fresh.mock.results[0].value).resolves.toBe(true);
  expect(send).toHaveBeenCalledTimes(1);
});
