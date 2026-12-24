// @vitest-environment jsdom
import { afterEach, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import { CreateForm, SettingsPage } from './forms';
import type { Settings, State } from './api';

const settings: Settings = {
  Community:'/src/community', Enterprise:'/src/enterprise', Upgrade:'', UpgradeUtil:'', Root:'/work',
  Python:'/env/bin/python', Shell:'/bin/bash', Claude:'/bin/wrapper', Editor:'/bin/editor', Browser:'',
  Base:'19.0', Remote:'', PushRemote:'', DBHost:'', DBPort:'', DBUser:'', Theme:'dark', Modules:'',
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
    render(<SettingsPage initial={settings} close={close} saved={saved}/>);
    expect(screen.getByRole('button',{ name:'Save settings' })).toHaveProperty('disabled', true);
    fireEvent.click(screen.getByRole('radio',{ name:'Light' }));
    fireEvent.change(screen.getByLabelText('Extra Odoo options'), { target: { value:'--dev=all\n\n--workers=2' } });
    fireEvent.click(screen.getByRole('button',{ name:'Save settings' }));
    await screen.findByText('Settings saved.');
    expect(close).not.toHaveBeenCalled();
    expect(save).toHaveBeenCalledWith(expect.objectContaining({Theme:'light',OdooArgs:['--dev=all','--workers=2']}));
    expect(saved).toHaveBeenCalledOnce();
  } finally {
    vi.unstubAllGlobals();
  }
});

it('prefills the modules to install from Settings', async () => {
  const create = vi.fn().mockResolvedValue(undefined);
  render(<CreateForm state={{...state, Settings:{...settings, Modules:'point_of_sale'}}} close={() => {}} onCreate={create}/>);
  expect(screen.getByLabelText('Modules to install')).toHaveProperty('value', 'point_of_sale');
  fireEvent.change(screen.getByLabelText('Task name'), { target: { value:'POS refund' } });
  fireEvent.click(screen.getByRole('button',{ name:'Create workspace' }));
  await waitFor(() => expect(create).toHaveBeenCalledWith(expect.objectContaining({Modules:'point_of_sale'})));
});
