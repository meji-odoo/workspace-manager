import { useEffect, useRef, useState, type ReactNode } from 'react';
import { api, lines, type Settings, type State, type Workspace } from './api';
import { Icon, type IconName } from './icons';

export function Field({ label, hint, children }: { label: string; hint?: string; children: ReactNode }) {
  return <label className="field"><span className="fieldLabel">{label}</span>{children}{hint && <span className="hint">{hint}</span>}</label>;
}
export function Dialog({ title, close, children, wide = false }: { title: string; close: () => void; children: ReactNode; wide?: boolean }) {
  useEffect(() => {
    const key = (e: KeyboardEvent) => { if (e.key === 'Escape') close(); };
    window.addEventListener('keydown', key);
    return () => window.removeEventListener('keydown', key);
  }, [close]);
  return <div className="overlay" onMouseDown={e => { if (e.target === e.currentTarget) close(); }}>
    <section className={'dialog' + (wide ? ' wide' : '')} role="dialog" aria-modal="true" aria-label={title}>
      <header className="row spread"><h2>{title}</h2><button type="button" className="iconButton" onClick={close} aria-label="Close dialog"><Icon name="close"/></button></header>
      {children}
    </section>
  </div>;
}

export type MenuItem = { label: string; icon?: IconName; run: () => void; danger?: boolean; disabled?: boolean } | 'separator';
export function Menu({ items, label = 'More actions' }: { items: MenuItem[]; label?: string }) {
  const [open, setOpen] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const away = (e: MouseEvent) => { if (!root.current?.contains(e.target as Node)) setOpen(false); };
    const key = (e: KeyboardEvent) => { if (e.key === 'Escape') setOpen(false); };
    window.addEventListener('mousedown', away);
    window.addEventListener('keydown', key);
    return () => { window.removeEventListener('mousedown', away); window.removeEventListener('keydown', key); };
  }, [open]);
  return <div className="menuRoot" ref={root}>
    <button type="button" className="iconButton" aria-label={label} aria-expanded={open} onClick={() => setOpen(!open)}><Icon name="more"/></button>
    {open && <div className="menu" role="menu">{items.map((item, i) => item === 'separator'
      ? <hr key={i}/>
      : <button key={item.label} role="menuitem" type="button" disabled={item.disabled} className={item.danger ? 'danger' : ''}
        onClick={() => { setOpen(false); item.run(); }}>{item.icon && <Icon name={item.icon}/>}{item.label}</button>)}
    </div>}
  </div>;
}

export function Segmented<T extends string>({ label, value, options, change }: { label: string; value: T; options: [T, string][]; change: (v: T) => void }) {
  return <div className="segmented" role="radiogroup" aria-label={label}>
    {options.map(([v, text]) => <button type="button" role="radio" aria-checked={v === value} key={v} className={v === value ? 'on' : ''} onClick={() => change(v)}>{text}</button>)}
  </div>;
}
function Switch({ label, checked, change }: { label: string; checked: boolean; change: (v: boolean) => void }) {
  return <label className="switchRow"><span>{label}</span>
    <input type="checkbox" role="switch" checked={checked} onChange={e => change(e.target.checked)}/><span className="switch" aria-hidden="true"/>
  </label>;
}

export function CreateForm({ state, seed, onCreate, close }: { state: State; seed?: Partial<Workspace>; onCreate: (w: Partial<Workspace>) => Promise<void>; close: () => void }) {
  const [w, set] = useState<Partial<Workspace>>({
    Name: '', Base: state.Settings.Base, Branch: '', Python: state.Settings.Python, DBMode: '', Demo: true, AutoServer: true, AutoClaude: false,
    ...seed, Path: '', Database: '', HTTP: 0, Gevent: 0,
  });
  const [pending, busy] = useState(false);
  const [problem, error] = useState('');
  const [advanced, showAdvanced] = useState(false);
  const update = (patch: Partial<Workspace>) => set(old => ({...old, ...patch}));
  const text = (label: string, key: keyof Workspace, placeholder = '', required = false, hint = '') =>
    <Field label={label} hint={hint}><input required={required} placeholder={placeholder} value={String(w[key] ?? '')} onChange={e => update({[key]: e.target.value})}/></Field>;
  const attempt = async (fn: () => Promise<void>) => {
    error(''); busy(true);
    try { await fn(); } catch (e) { error(String(e)); } finally { busy(false); }
  };
  return <Dialog title="New workspace" close={close} wide>
    <form onSubmit={e => { e.preventDefault(); void attempt(() => onCreate({...w, Repos: []})); }} className="stack">
      {state.Templates.length > 0 && <Field label="Start from a template"><select defaultValue="" onChange={e => {
        const template = state.Templates.find(t => t.ID === e.target.value);
        if (template) update({...template, Name: '', Branch: '', Task: ''});
      }}><option value="">No template</option>{state.Templates.map(t => <option key={t.ID} value={t.ID}>{t.Name}</option>)}</select></Field>}
      <section className="formSection">
        <h3>Task</h3>
        <div className="formgrid">
          {text('Task name', 'Name', 'Fix POS order refund', true)}{text('Task ID', 'Task', '6122997')}
          {text('Base version', 'Base', '19.0', true)}
          {text('Branch (optional)', 'Branch', 'Generated from task details', false, 'Reused if it already exists locally or on a remote.')}
        </div>
        <div className="row align-end">{text('Pull request URL (optional)', 'PR', 'https://github.com/odoo/odoo/pull/…')}
          <button type="button" disabled={pending || !w.PR} onClick={() => void attempt(async () => {
            const pr = await api().PullRequest(w.PR!);
            update({Name: pr.title, Base: pr.baseRefName, Branch: pr.headRefName});
          })}>Load PR</button>
        </div>
      </section>
      <section className="formSection">
        <h3>Database</h3>
        <div className="formgrid">
          <Field label="Database source"><select value={w.DBMode} onChange={e => update({DBMode:e.target.value})}>
            <option value="">Create new</option><option value="existing">Use existing</option><option value="template">Copy from template</option><option value="restore">Restore backup directory</option><option value="skip">Skip provisioning</option>
          </select></Field>
          {text('Database name', 'Database', 'Generated automatically')}
          {(w.DBMode === 'template' || w.DBMode === 'restore') && text(w.DBMode === 'template' ? 'Source database' : 'Backup path', 'DBSource', '', true)}
        </div>
      </section>
      <section className="formSection">
        <h3>When it is ready</h3>
        <div className="switches">
          <Switch label="Load demo data" checked={!!w.Demo} change={v => update({Demo: v})}/>
          <Switch label="Start Odoo" checked={!!w.AutoServer} change={v => update({AutoServer: v})}/>
          <Switch label="Open a Claude conversation" checked={!!w.AutoClaude} change={v => update({AutoClaude: v})}/>
        </div>
        {w.AutoClaude && text('First message to Claude', 'Prompt', 'Describe the task')}
      </section>
      <button type="button" className="disclosure" aria-expanded={advanced} onClick={() => showAdvanced(!advanced)}>{advanced ? '▾' : '▸'} Advanced options</button>
      {advanced && <section className="formSection">
        <div className="formgrid">
          {(['HTTP','Gevent'] as const).map(key => <Field key={key} label={key + ' port'}><input type="number" min={1024} max={65535} placeholder="Automatic" value={w[key] || ''} onChange={e => update({[key]:Number(e.target.value)})}/></Field>)}
          {text('Modules to install', 'Modules', 'point_of_sale,pos_restaurant')}
          {text('Python executable', 'Python')}
          {text('Import linked worktree directory', 'Path', 'Leave blank to create new worktrees')}
          <Field label="Extra Odoo options" hint="One per line, for example --dev=xml"><textarea rows={3} value={w.Args?.join('\n') ?? ''} onChange={e => update({Args:e.target.value.split('\n')})}/></Field>
        </div>
      </section>}
      {problem && <pre className="error">{problem}</pre>}
      <footer className="row end"><button type="button" onClick={close}>Cancel</button><button className="primary" disabled={pending}>{pending ? 'Creating…' : 'Create workspace'}</button></footer>
    </form>
  </Dialog>;
}

type Row = { key: keyof Settings; label: string; hint?: string; placeholder?: string; multiline?: boolean };
const settingCards: { title: string; intro: string; rows: Row[] }[] = [
  { title: 'Odoo repositories', intro: 'Your existing clones. Each workspace gets its own linked worktrees from them, so these folders are never changed.', rows: [
    { key: 'Community', label: 'Community', placeholder: '/home/you/odoo/community', hint: 'Required.' },
    { key: 'Enterprise', label: 'Enterprise', placeholder: 'Leave empty to skip Enterprise' },
    { key: 'Upgrade', label: 'Upgrade', placeholder: 'Leave empty to skip Upgrade' },
    { key: 'Root', label: 'Workspaces folder', placeholder: '/home/you/odoo-git-worktrees', hint: 'New workspaces are created here.' },
  ]},
  { title: 'Running Odoo', intro: 'Defaults for new workspaces. Each workspace can still change them.', rows: [
    { key: 'Base', label: 'Default version', placeholder: '19.0' },
    { key: 'Python', label: 'Python', placeholder: '/home/you/odoo/venv/bin/python', hint: 'Required. The interpreter of your Odoo virtual environment.' },
    { key: 'HTTPStart', label: 'First HTTP port', hint: 'Each new workspace takes the next free port from here.' },
    { key: 'GeventStart', label: 'First gevent port' },
    { key: 'OdooArgs', label: 'Extra Odoo options', multiline: true, hint: 'One per line, added to every server, for example --dev=xml.' },
  ]},
  { title: 'PostgreSQL', intro: 'Leave everything empty to use the local socket with your own user. Passwords are never stored: use peer authentication or ~/.pgpass.', rows: [
    { key: 'DBHost', label: 'Host or socket', placeholder: 'Local socket' },
    { key: 'DBPort', label: 'Port', placeholder: '5432' },
    { key: 'DBUser', label: 'User', placeholder: 'Your login' },
  ]},
  { title: 'Git remotes', intro: 'Leave empty unless your remotes have unusual names.', rows: [
    { key: 'Remote', label: 'Base remote', placeholder: 'Detected: odoo, ent or origin', hint: 'Where base branches such as 19.0 are fetched from.' },
    { key: 'PushRemote', label: 'Your fork', placeholder: 'For example odoo-dev', hint: 'Where your task branches are pushed.' },
  ]},
  { title: 'Claude', intro: 'How conversations are started in a workspace.', rows: [
    { key: 'Claude', label: 'Launcher', placeholder: '/path/to/bwrap-claude.sh', hint: 'The program or sandbox wrapper that starts Claude.' },
    { key: 'ClaudeArgs', label: 'Extra arguments', multiline: true, hint: 'One per line.' },
  ]},
  { title: 'Programs', intro: 'Used by the Open editor, Open Odoo and terminal actions.', rows: [
    { key: 'Shell', label: 'Shell', placeholder: '/bin/bash' },
    { key: 'Editor', label: 'Editor', placeholder: '/usr/bin/code' },
    { key: 'Browser', label: 'Browser', placeholder: 'System default' },
  ]},
];
export const themeOf = (s?: Settings) => s?.Theme === 'light' || s?.Theme === 'system' ? s.Theme : 'dark';

const normalize = (s: Settings): Settings => ({...s, ClaudeArgs: lines(s.ClaudeArgs?.join('\n') ?? ''), OdooArgs: lines(s.OdooArgs?.join('\n') ?? '')});
export function SettingsPage({ initial: raw, close, saved }: { initial: Settings; close: () => void; saved: () => Promise<void> }) {
  const [initial, setInitial] = useState(() => normalize(raw));
  const [value, set] = useState(initial);
  const [problem, error] = useState('');
  const [pending, busy] = useState(false);
  const [done, setDone] = useState(false);
  const dirty = JSON.stringify(normalize(value)) !== JSON.stringify(initial);
  const save = async () => {
    busy(true); error(''); setDone(false);
    try {
      const clean = normalize(value);
      await api().SaveSettings(clean);
      set(clean); setInitial(clean); setDone(true); await saved();
    } catch (e) { error(String(e)); } finally { busy(false); }
  };
  const input = (row: Row) => {
    const id = 'setting-' + row.key;
    const current = value[row.key];
    const control = row.multiline
      ? <textarea id={id} rows={2} value={(current as string[] | undefined)?.join('\n') ?? ''} onChange={e => set({...value, [row.key]: e.target.value.split('\n')})}/>
      : typeof current === 'number'
        ? <input id={id} type="number" value={current || ''} onChange={e => set({...value, [row.key]: Number(e.target.value)})}/>
        : <input id={id} spellCheck={false} placeholder={row.placeholder} value={String(current ?? '')} onChange={e => set({...value, [row.key]: e.target.value})}/>;
    return <div className="settingRow" key={row.key}>
      <label className="settingLabel" htmlFor={id}>{row.label}</label>
      <div className="settingControl">{control}{row.hint && <span className="hint">{row.hint}</span>}</div>
    </div>;
  };
  return <section className="settingsPage" aria-labelledby="settings-title">
    <header className="settingsHeader">
      <button type="button" className="ghost" onClick={close}><Icon name="back"/>Back to workspaces</button>
      <h1 id="settings-title">Settings</h1>
      <p>Paths must be absolute. Empty optional fields use the default shown in grey.</p>
    </header>
    <form className="settingsForm" onSubmit={e => { e.preventDefault(); void save(); }}>
      <section className="card settingsCard">
        <header><h2>Appearance</h2></header>
        <div className="settingRow"><span className="settingLabel">Theme</span>
          <div className="settingControl"><Segmented label="Theme" value={themeOf(value)} options={[['light','Light'],['dark','Dark'],['system','System']]} change={Theme => set({...value, Theme})}/></div>
        </div>
      </section>
      {settingCards.map(card => <section className="card settingsCard" key={card.title}>
        <header><h2>{card.title}</h2><p>{card.intro}</p></header>
        {card.rows.map(input)}
      </section>)}
      <footer className="saveBar">
        <span className={problem ? 'saveError' : 'muted'} role="status">{problem || (dirty ? 'You have unsaved changes.' : done ? 'Settings saved.' : 'No changes.')}</span>
        <div className="row"><button type="button" disabled={!dirty || pending} onClick={() => { set(initial); error(''); }}>Discard</button>
          <button className="primary" disabled={!dirty || pending}>{pending ? 'Saving…' : 'Save settings'}</button></div>
      </footer>
    </form>
  </section>;
}
