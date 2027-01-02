// @vitest-environment jsdom
import { afterEach, expect, it, vi } from 'vitest';
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { AskHost, CreateForm, SettingsPage, ask, suggestBranch } from './forms';
import { accentTokens } from './appearance';
import type { Settings, State } from './api';

const settings: Settings = {
  Community:'/src/community', Enterprise:'/src/enterprise', Upgrade:'', UpgradeUtil:'', Root:'/work',
  Python:'/env/bin/python', Shell:'/bin/bash', Claude:'/bin/wrapper', Editor:'/bin/editor', Browser:'',
  Base:'19.0', Remote:'', PushRemote:'', DBHost:'', DBPort:'', DBUser:'', Theme:'dark', Modules:'', BranchSuffix:'', Accent:'', Background:'none', BackgroundStrength:12, GitHubToken:'', BackgroundFetch:'',
  HTTPStart:8069, GeventStart:8072, TextSize:16, ClaudeArgs:[], OdooArgs:[],
};
const state: State = { Active:'', Settings:settings, Workspaces:[], Templates:[] };
afterEach(cleanup);

it('checks out Community and Enterprise at the base without a branch and surfaces provisioning errors', async () => {
  const create = vi.fn().mockRejectedValue(new Error('Enterprise revision missing'));
  render(<CreateForm state={state} close={() => {}} onCreate={create}/>);
  fireEvent.change(screen.getByLabelText('Task name'), { target: { value:'POS refund' } });
  fireEvent.change(screen.getByLabelText('Task ID'), { target: { value:'6122997' } });
  fireEvent.click(screen.getByRole('button',{ name:'Create workspace' }));
  await screen.findByText('Error: Enterprise revision missing');
  expect(create).toHaveBeenCalledWith(expect.objectContaining({
    Name:'POS refund', Task:'6122997', Branch:'', Base:'19.0', HTTP:0, Gevent:0, Demo:true, AutoServer:true, AutoClaude:true,
    Repos:[expect.objectContaining({Name:'community', Mode:'base'}), expect.objectContaining({Name:'enterprise', Mode:'base'})],
  }));
});

it('uses an existing branch and asks where to create it in the other repositories', async () => {
  const create = vi.fn().mockResolvedValue(undefined);
  const branches = vi.fn().mockResolvedValue([
    {Name:'community', Exists:true, CheckedOut:'/src/community'}, {Name:'enterprise', Exists:false, CheckedOut:''}, {Name:'upgrade', Exists:false, CheckedOut:''},
  ]);
  vi.stubGlobal('go',{manager:{Manager:{Branches:branches, UpgradeUtil:vi.fn().mockResolvedValue('/src/upgrade-util')}}});
  try {
    render(<CreateForm state={{...state, Settings:{...settings, Upgrade:'/src/upgrade'}}} close={() => {}} onCreate={create}/>);
    fireEvent.change(screen.getByLabelText('Task name'), { target: { value:'Food delivery' } });
    fireEvent.change(screen.getByLabelText('Branch (optional)'), { target: { value:'master-food-meji' } });
    fireEvent.click(screen.getByRole('switch',{ name:/Include Upgrade/ }));
    await screen.findByText(/upgrade-util found/);
    fireEvent.click(screen.getByRole('button',{ name:'Create workspace' }));
    await screen.findByText(/Copied into the workspace/);
    expect(create).not.toHaveBeenCalled();
    // Upgrade has only master, whatever the version.
    expect(within(screen.getByRole('radiogroup',{ name:'Upgrade checkout' })).getByRole('radio',{ name:'Base master' })).toBeTruthy();
    expect(within(screen.getByRole('radiogroup',{ name:'Enterprise checkout' })).getByRole('radio',{ name:'Base 19.0' })).toBeTruthy();
    fireEvent.click(within(screen.getByRole('radiogroup',{ name:'Enterprise checkout' })).getByRole('radio',{ name:'Create master-food-meji' }));
    fireEvent.click(screen.getByRole('button',{ name:'Create workspace' }));
    await waitFor(() => expect(create).toHaveBeenCalled());
    expect(branches).toHaveBeenCalledWith('master-food-meji');
    expect(create.mock.calls[0][0].Repos.map((r: {Name: string; Mode: string}) => r.Name + ':' + r.Mode)).toEqual(['community:local','enterprise:new','upgrade:base']);
  } finally {
    vi.unstubAllGlobals();
  }
});

it('saves theme and arguments and confirms the save', async () => {
  const save = vi.fn().mockResolvedValue(undefined);
  vi.stubGlobal('go',{manager:{Manager:{SaveSettings:save}}});
  const close = vi.fn();
  const saved = vi.fn().mockResolvedValue(undefined);
  try {
    const preview = vi.fn();
    render(<SettingsPage initial={settings} close={close} saved={saved} preview={preview} picture="" pictureSaved={() => {}}/>);
    expect(screen.getByRole('button',{ name:'Save settings' })).toHaveProperty('disabled', true);
    fireEvent.click(screen.getByRole('radio',{ name:'Light' }));
    fireEvent.click(screen.getByRole('radio',{ name:'Teal' }));
    fireEvent.click(screen.getByRole('radio',{ name:'Git graph' }));
    // Appearance shows at once, before saving.
    expect(preview).toHaveBeenLastCalledWith(expect.objectContaining({Theme:'light', Accent:'#0e7c86', Background:'graph'}));
    fireEvent.change(screen.getByLabelText('Extra Odoo options'), { target: { value:'--dev=all\n\n--workers=2' } });
    fireEvent.click(screen.getByRole('button',{ name:'Save settings' }));
    await screen.findByText('Settings saved.');
    expect(close).not.toHaveBeenCalled();
    expect(save).toHaveBeenCalledWith(expect.objectContaining({Theme:'light',Accent:'#0e7c86',Background:'graph',OdooArgs:['--dev=all','--workers=2']}));
    expect(saved).toHaveBeenCalledOnce();
  } finally {
    vi.unstubAllGlobals();
  }
});

it('follows the theme switched from the sidebar while Settings is open', () => {
  const preview = vi.fn();
  const { rerender } = render(<SettingsPage initial={settings} close={() => {}} saved={vi.fn()} preview={preview} picture="" pictureSaved={() => {}}/>);
  rerender(<SettingsPage initial={{...settings, Theme:'light'}} close={() => {}} saved={vi.fn()} preview={preview} picture="" pictureSaved={() => {}}/>);
  expect(preview).toHaveBeenLastCalledWith(expect.objectContaining({Theme:'light'}));
  expect(screen.getByRole('radio',{ name:'Light' })).toHaveProperty('ariaChecked', 'true');
  // Nothing to save: the theme was already saved by the sidebar.
  expect(screen.getByRole('button',{ name:'Save settings' })).toHaveProperty('disabled', true);
});

it('prefills the modules to install from Settings', async () => {
  const create = vi.fn().mockResolvedValue(undefined);
  render(<CreateForm state={{...state, Settings:{...settings, Modules:'point_of_sale'}}} close={() => {}} onCreate={create}/>);
  expect(screen.getByLabelText('Modules to install')).toHaveProperty('value', 'point_of_sale');
  fireEvent.change(screen.getByLabelText('Task name'), { target: { value:'POS refund' } });
  fireEvent.click(screen.getByRole('button',{ name:'Create workspace' }));
  await waitFor(() => expect(create).toHaveBeenCalledWith(expect.objectContaining({Modules:'point_of_sale'})));
});

it('suggests a branch from the base, the task name and your ending', async () => {
  expect(suggestBranch('master', 'POS: Refund de café!', 'meji')).toBe('master-pos-refund-de-cafe-meji');
  expect(suggestBranch('19.0', 'Split bill', '')).toBe('19.0-split-bill');
  expect(suggestBranch('19.0', '  ', 'meji')).toBe('');
  render(<CreateForm state={{...state, Settings:{...settings, BranchSuffix:'meji'}}} close={() => {}} onCreate={vi.fn()}/>);
  fireEvent.change(screen.getByLabelText('Task name'), { target: { value:'Split bill' } });
  fireEvent.click(screen.getByRole('button',{ name:'Use it' }));
  expect(screen.getByLabelText('Branch (optional)')).toHaveProperty('value', '19.0-split-bill-meji');
  expect(screen.queryByRole('button',{ name:'Use it' })).toBeNull();
});

it('keeps text readable on any accent colour', () => {
  expect(accentTokens('#ffe066', false)['--on-primary']).toBe('#16171D');
  expect(accentTokens('#1d4f91', false)['--on-primary']).toBe('#FFFFFF');
  // A very light accent is darkened for text on white cards, and a very dark one lightened on dark cards.
  expect(accentTokens('#ffe066', false)['--primary-ink']).not.toBe('rgb(255 224 102)');
  expect(accentTokens('#101010', true)['--primary-ink']).not.toBe('rgb(16 16 16)');
  expect(accentTokens('', false)).toEqual({});
});

it('loads a pull request pasted without Load PR, so its branch is checked out', async () => {
  const create = vi.fn().mockResolvedValue(undefined);
  const pull = vi.fn().mockResolvedValue({title:'[FIX] pos: refund', baseRefName:'master', headRefName:'master-pos-refund-meji'});
  vi.stubGlobal('go',{manager:{Manager:{PullRequest:pull}}});
  render(<CreateForm state={state} close={() => {}} onCreate={create}/>);
  fireEvent.change(screen.getByLabelText('Pull request URL (optional)'), { target: { value:'https://github.com/odoo/odoo/pull/5/files' } });
  expect((screen.getByLabelText('Task name') as HTMLInputElement).required).toBe(false);
  fireEvent.click(screen.getByRole('button',{ name:'Create workspace' }));
  await vi.waitFor(() => expect(create).toHaveBeenCalled());
  expect(pull).toHaveBeenCalledWith('https://github.com/odoo/odoo/pull/5/files');
  expect(create).toHaveBeenCalledWith(expect.objectContaining({Name:'[FIX] pos: refund', Base:'master', Branch:'master-pos-refund-meji', Repos:[]}));
  vi.unstubAllGlobals();
});

it('lets an optional answer be left empty', async () => {
  render(<AskHost/>);
  let answer: Promise<string | null> | undefined;
  act(() => { answer = ask({title: 'Record a video', input: true, optional: true, confirm: 'Record video'}); });
  const button = await screen.findByRole('button', {name: 'Record video'});
  expect(button).toHaveProperty('disabled', false);
  fireEvent.click(button);
  expect(await answer).toBe('');
});
