// @vitest-environment jsdom
import { afterEach, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { CreateForm, SettingsPage } from './forms';
import type { Settings, State } from './api';

const settings: Settings = {
  Community:'/src/community', Enterprise:'/src/enterprise', Upgrade:'', Root:'/work',
  Python:'/env/bin/python', Shell:'/bin/bash', Claude:'/bin/wrapper', Editor:'/bin/editor', Browser:'',
  Base:'19.0', Remote:'', PushRemote:'', DBHost:'', DBPort:'', DBUser:'', Theme:'dark',
  HTTPStart:8069, GeventStart:8072, ClaudeArgs:[], OdooArgs:[],
};
const state: State = { Active:'', Settings:settings, Workspaces:[], Templates:[] };
afterEach(cleanup);

it('submits task details without a branch or repository selection and surfaces provisioning errors', async () => {
  const create = vi.fn().mockRejectedValue(new Error('Enterprise revision missing'));
  render(<CreateForm state={state} close={() => {}} onCreate={create}/>);
  fireEvent.change(screen.getByLabelText('Task name'), { target: { value:'POS refund' } });
  fireEvent.change(screen.getByLabelText('Task ID'), { target: { value:'6122997' } });
  expect(screen.queryByRole('group', { name:'Repositories' })).toBeNull();
  fireEvent.click(screen.getByRole('button',{ name:'Create workspace' }));
  await screen.findByText('Error: Enterprise revision missing');
  expect(create).toHaveBeenCalledWith(expect.objectContaining({
    Name:'POS refund', Task:'6122997', Branch:'', Base:'19.0', HTTP:0, Gevent:0, Repos:[],
  }));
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
