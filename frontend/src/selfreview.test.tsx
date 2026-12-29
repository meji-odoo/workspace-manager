// @vitest-environment jsdom
import { afterEach, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { SelfReview } from './selfreview';
import type { Workspace } from './api';

afterEach(() => { cleanup(); vi.unstubAllGlobals(); localStorage.clear(); });

it('runs the review with the review skills and sends a finding to Claude to fix', async () => {
  const start = vi.fn().mockResolvedValue('review these changes');
  const finding = { ID: 'f1', Repo: 'community', File: 'a.py', Line: 3, Severity: 'high', Title: 'Missing check', Detail: 'No access check.', Suggestion: 'Add one.' };
  vi.stubGlobal('go', { manager: { Manager: {
    Skills: vi.fn().mockResolvedValue([{ Name: 'my-review', Path: '/s/my-review/SKILL.md' }, { Name: 'odoo-git', Path: '/s/odoo-git/SKILL.md' }]),
    StartSelfReview: start,
    SelfReview: vi.fn().mockResolvedValue({ Ready: true, Updated: '2026-12-29T10:00:00Z', Findings: [finding] }),
  } } });
  const send = vi.fn().mockResolvedValue(undefined);
  render(<SelfReview w={{ ID: 'w1' } as Workspace} active send={send} showClaude={() => {}}/>);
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
  expect(send).toHaveBeenLastCalledWith('review these changes');
});
