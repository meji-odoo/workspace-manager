import { useEffect, useRef, useState, type ReactNode } from 'react';
import { api, lines, type BranchInfo, type Repo, type Settings, type State, type Workspace } from './api';
import { AppearanceRows } from './appearance';
import { BackgroundFetchStatus } from './automation';
import { Icon, type IconName } from './icons';

export function Field({ label, hint, children }: { label: string; hint?: string; children: ReactNode }) {
  const control = <label className="field"><span className="fieldLabel">{label}</span>{children}</label>;
  return hint ? <div className="field">{control}<span className="hint">{hint}</span></div> : control;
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

/** A question in the app's own style, instead of the browser's prompt() and confirm(). */
// optional: the text may be left empty.
type Ask = { title: string; message?: ReactNode; value?: string; input?: boolean; optional?: boolean; placeholder?: string; confirm?: string; danger?: boolean };
let show: ((ask: Ask & { resolve: (value: string | null) => void }) => void) | null = null;
/** Resolves to the typed text (or "" for a plain confirmation), or null when cancelled. */
export function ask(question: Ask): Promise<string | null> {
  return new Promise(resolve => show ? show({...question, resolve}) : resolve(null));
}
export const confirmAction = async (question: Ask) => (await ask(question)) !== null;
export function AskHost() {
  const [current, setCurrent] = useState<Ask & { resolve: (value: string | null) => void }>();
  const [value, setValue] = useState('');
  useEffect(() => {
    show = question => { setValue(question.value ?? ''); setCurrent(question); };
    return () => { show = null; };
  }, []);
  if (!current) return null;
  const finish = (result: string | null) => { current.resolve(result); setCurrent(undefined); };
  return <Dialog title={current.title} close={() => finish(null)}>
    <form className="stack" onSubmit={e => { e.preventDefault(); if (!current.input || current.optional || value.trim()) finish(current.input ? value.trim() : ''); }}>
      {current.message && <div className="muted">{current.message}</div>}
      {current.input && <input autoFocus aria-label={current.title} placeholder={current.placeholder} value={value} onChange={e => setValue(e.target.value)} onFocus={e => e.target.select()}/>}
      <footer className="row end"><button type="button" onClick={() => finish(null)}>Cancel</button>
        <button autoFocus={!current.input} className={current.danger ? 'danger solid' : 'primary'} disabled={current.input && !current.optional && !value.trim()}>{current.confirm ?? 'OK'}</button></footer>
    </form>
  </Dialog>;
}

export type MenuItem = { label: string; icon?: IconName; run: () => void; danger?: boolean; disabled?: boolean } | 'separator';
/** framed gives the trigger the look of a normal button instead of a bare icon. */
export function Menu({ items, label = 'More actions', icon = 'more', framed = false }: { items: MenuItem[]; label?: string; icon?: IconName; framed?: boolean }) {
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
    <button type="button" className={framed ? 'squareButton' : 'iconButton'} aria-label={label} title={label} aria-expanded={open} onClick={() => setOpen(!open)}><Icon name={icon}/></button>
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

/** A branch name from the base version, the task name and your ending: master-pos-refund-meji. */
export function suggestBranch(base: string, name: string, suffix: string) {
  const slug = (s: string) => s.toLowerCase().normalize('NFKD').replace(/[\u0300-\u036f]/g, '').replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '');
  const task = slug(name).slice(0, 50).replace(/-+$/, '');
  return task ? [base.trim(), task, slug(suffix)].filter(Boolean).join('-') : '';
}

type Choice = 'local' | 'new' | 'base' | 'skip';
type Plan = { name: string; info?: BranchInfo; choice: Choice }[];
const repoLabel: Record<string, string> = { community: 'Community', enterprise: 'Enterprise', upgrade: 'Upgrade' };

/** The base branch of a repository: Upgrade keeps every version on master. */
export const baseOf = (repo: string, base: string) => repo === 'upgrade' ? 'master' : base;

/** One line per repository: an existing branch is used as is; a missing one is created or replaced by the base version. */
function BranchPlan({ branch, base, plan, change }: { branch: string; base: string; plan: Plan; change: (name: string, choice: Choice) => void }) {
  const missing = plan.filter(p => !p.info?.Exists);
  return <div className="stack">
    <p>{missing.length === plan.length
      ? <>The branch <code>{branch}</code> does not exist in any local repository yet. Choose where to create it; the other repositories switch to the <strong>{base}</strong> branch{plan.some(p => p.name === 'upgrade') && base !== 'master' ? ' (Upgrade to master, which holds every version)' : ''}.</>
      : <>The branch <code>{branch}</code> is missing in {missing.map(p => repoLabel[p.name]).join(' and ')}. Choose what those repositories should check out.</>}</p>
    <div className="card planList">{plan.map(p => <div className="planRow" key={p.name}>
      <strong>{repoLabel[p.name]}</strong>
      {p.info?.Exists
        ? <div className="stack tight"><span className="status running"><i/>Existing local branch</span>
          <span className="hint">Copied into the workspace with its upstream; the workspace has its own Git, so nothing is shared.</span></div>
        : <Segmented label={repoLabel[p.name] + ' checkout'} value={p.choice} change={v => change(p.name, v)}
          options={[['new', 'Create ' + branch], ['base', 'Base ' + baseOf(p.name, base)], ...(p.name === 'upgrade' ? [['skip', 'Leave out'] as [Choice, string]] : [])]}/>}
    </div>)}</div>
  </div>;
}

export function CreateForm({ state, seed, onCreate, close }: { state: State; seed?: Partial<Workspace>; onCreate: (w: Partial<Workspace>) => Promise<void>; close: () => void }) {
  const [w, set] = useState<Partial<Workspace>>({
    Name: '', Base: state.Settings.Base, Branch: '', Python: state.Settings.Python, Modules: state.Settings.Modules ?? '', DBMode: '', Demo: true, AutoServer: true, AutoClaude: true,
    ...seed, Path: '', Database: '', HTTP: 0, Gevent: 0,
  });
  const [pending, busy] = useState(false);
  const [problem, error] = useState('');
  const [advanced, showAdvanced] = useState(false);
  const [upgrade, setUpgrade] = useState(false);
  const [utilStatus, setUtilStatus] = useState('');
  const [plan, setPlan] = useState<Plan>();
  const configured = (['community', 'enterprise', 'upgrade'] as const).filter(name =>
    name === 'community' ? true : name === 'enterprise' ? !!state.Settings.Enterprise : !!state.Settings.Upgrade);
  const update = (patch: Partial<Workspace>) => set(old => ({...old, ...patch}));
  const suggestion = suggestBranch(w.Base ?? '', w.Name ?? '', state.Settings.BranchSuffix ?? '');
  const text = (label: string, key: keyof Workspace, placeholder = '', required = false, hint = '') =>
    <Field label={label} hint={hint}><input required={required} placeholder={placeholder} value={String(w[key] ?? '')} onChange={e => update({[key]: e.target.value})}/></Field>;
  const attempt = async (fn: () => Promise<void>) => {
    error(''); busy(true);
    try { await fn(); } catch (e) { error(String(e)); } finally { busy(false); }
  };
  const toggleUpgrade = (on: boolean) => {
    setUpgrade(on); setUtilStatus('');
    if (on) void api().UpgradeUtil().then(path => setUtilStatus('ok:' + path)).catch(e => setUtilStatus('error:' + String(e)));
  };
  const repos = (choices: Plan): Repo[] => choices.filter(p => p.choice !== 'skip').map(p => ({ Name: p.name, Mode: p.choice, Branch: '', Base: '', Remote: '', Path: '' }));
  const submit = async () => {
    const branch = w.Branch?.trim() ?? '';
    // A pull request or an imported folder decides its own checkouts on the server. A pull request
    // pasted without Load PR is loaded first: its branch is needed.
    if (w.PR && !w.Path && !branch) {
      const pr = await api().PullRequest(w.PR);
      const loaded = {...w, Name: w.Name || pr.title, Base: pr.baseRefName || w.Base, Branch: pr.headRefName};
      set(loaded);
      return onCreate({...loaded, Repos: []});
    }
    if (w.PR || w.Path) return onCreate({...w, Repos: []});
    if (!branch) return onCreate({...w, Branch: '', Repos: repos(configured.map(name => ({ name, choice: name === 'upgrade' && !upgrade ? 'skip' : 'base' })))});
    const infos = await api().Branches(branch);
    const next: Plan = configured.map(name => {
      const info = infos.find(i => i.Name === name);
      const choice: Choice = info?.Exists ? 'local' : name === 'upgrade' ? (upgrade ? 'base' : 'skip') : 'base';
      return { name, info, choice };
    });
    // Ask only when an included repository lacks the branch. With no branch anywhere, suggest creating it in Community.
    if (!next.some(p => p.info?.Exists)) next[0].choice = 'new';
    if (next.every(p => p.info?.Exists || (p.name === 'upgrade' && !upgrade))) return onCreate({...w, Branch: branch, Repos: repos(next)});
    setPlan(next);
  };
  if (plan) return <Dialog title="Where should the branch go?" close={close} wide>
    <form className="stack" onSubmit={e => { e.preventDefault(); void attempt(() => onCreate({...w, Branch: w.Branch?.trim(), Repos: repos(plan)})); }}>
      <BranchPlan branch={w.Branch?.trim() ?? ''} base={w.Base ?? ''} plan={plan} change={(name, choice) => setPlan(plan.map(p => p.name === name ? {...p, choice} : p))}/>
      {problem && <pre className="error">{problem}</pre>}
      <footer className="row spread"><button type="button" onClick={() => { setPlan(undefined); error(''); }}>Back</button>
        <button className="primary" disabled={pending}>{pending ? 'Creating…' : 'Create workspace'}</button></footer>
    </form>
  </Dialog>;
  return <Dialog title="New workspace" close={close} wide>
    <form onSubmit={e => { e.preventDefault(); void attempt(submit); }} className="stack">
      {state.Templates.length > 0 && <Field label="Start from a template"><select defaultValue="" onChange={e => {
        const template = state.Templates.find(t => t.ID === e.target.value);
        if (template) update({...template, Name: '', Branch: '', Task: ''});
      }}><option value="">No template</option>{state.Templates.map(t => <option key={t.ID} value={t.ID}>{t.Name}</option>)}</select></Field>}
      <section className="formSection">
        <h3>Task</h3>
        <div className="formgrid">
          {text('Task name', 'Name', w.PR ? 'The pull request title' : 'Fix POS order refund', !w.PR)}{text('Task ID', 'Task', '6122997')}
          {text('Base version', 'Base', '19.0', true)}
          {text('Branch (optional)', 'Branch', 'Leave empty to use the base version', false, 'An existing local branch is copied into the workspace, even if it is checked out in your main folder. Otherwise you choose where to create it.')}
        </div>
        {suggestion && w.Branch !== suggestion && <p className="hint">Suggested branch: <code>{suggestion}</code> <button type="button" className="linkButton" onClick={() => update({Branch: suggestion})}>Use it</button></p>}
        <div className="row align-end">{text('Pull request URL (optional)', 'PR', 'https://github.com/odoo/odoo/pull/…')}
          <button type="button" disabled={pending || !w.PR} onClick={() => void attempt(async () => {
            const pr = await api().PullRequest(w.PR!);
            update({Name: pr.title, Base: pr.baseRefName, Branch: pr.headRefName});
          })}>Load PR</button>
        </div>
      </section>
      <section className="formSection">
        <h3>Repositories</h3>
        <p className="hint">{configured.filter(n => n !== 'upgrade').map(n => repoLabel[n]).join(' and ')} are always included.</p>
        {configured.includes('upgrade') && <>
          <Switch label="Include Upgrade (needs upgrade-util)" checked={upgrade} change={toggleUpgrade}/>
          {utilStatus.startsWith('ok:') && <span className="status running"><i/>upgrade-util found at {utilStatus.slice(3)}</span>}
          {utilStatus.startsWith('error:') && <pre className="error">{utilStatus.slice(6)}</pre>}
        </>}
      </section>
      <section className="formSection">
        <h3>Database</h3>
        <div className="formgrid">
          <Field label="Database source"><select value={w.DBMode} onChange={e => update({DBMode:e.target.value})}>
            <option value="">Create new</option><option value="existing">Use existing</option><option value="template">Copy from template</option><option value="restore">Restore backup directory</option><option value="skip">Skip provisioning</option>
          </select></Field>
          {text('Database name', 'Database', 'Generated automatically')}
          {text('Modules to install', 'Modules', 'base', false, 'Comma-separated, installed when the database is created. The default comes from Settings.')}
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
          {text('Python executable', 'Python')}
          {text('Import linked worktree directory', 'Path', 'Leave blank to create new worktrees')}
          <Field label="Extra Odoo options" hint="One per line, for example --dev=xml"><textarea rows={3} value={w.Args?.join('\n') ?? ''} onChange={e => update({Args:e.target.value.split('\n')})}/></Field>
        </div>
      </section>}
      {problem && <pre className="error">{problem}</pre>}
      <footer className="row end"><button type="button" onClick={close}>Cancel</button><button className="primary" disabled={pending}>{pending ? 'Checking…' : 'Create workspace'}</button></footer>
    </form>
  </Dialog>;
}

type Row = { key: keyof Settings; label: string; hint?: string; placeholder?: string; multiline?: boolean; secret?: boolean; options?: [string, string][] };
const settingCards: { title: string; intro: string; rows: Row[] }[] = [
  { title: 'Odoo repositories', intro: 'Your existing clones. Each workspace gets its own linked worktrees from them, so these folders are never changed.', rows: [
    { key: 'Community', label: 'Community', placeholder: '/home/you/odoo/community', hint: 'Required.' },
    { key: 'Enterprise', label: 'Enterprise', placeholder: 'Leave empty to skip Enterprise' },
    { key: 'Upgrade', label: 'Upgrade', placeholder: 'Leave empty to skip Upgrade' },
    { key: 'UpgradeUtil', label: 'Upgrade util', placeholder: 'Next to the Upgrade folder', hint: 'Needed to run upgrade scripts when a workspace includes Upgrade.' },
    { key: 'Root', label: 'Workspaces folder', placeholder: '/home/you/odoo/odoo-git-worktrees', hint: 'New workspaces are created here.' },
  ]},
  { title: 'Running Odoo', intro: 'Defaults for new workspaces. Each workspace can still change them.', rows: [
    { key: 'Base', label: 'Default version', placeholder: '19.0' },
    { key: 'Modules', label: 'Modules to install', placeholder: 'base', hint: 'Comma-separated, for example point_of_sale,pos_restaurant. Prefilled in every new workspace, which can still change it.' },
    { key: 'Python', label: 'Python', placeholder: '/home/you/odoo/venv/bin/python', hint: 'Required. The interpreter of your Odoo virtual environment.' },
    { key: 'HTTPStart', label: 'First HTTP port', hint: 'Each new workspace takes the next free port from here.' },
    { key: 'GeventStart', label: 'First gevent port' },
    { key: 'OdooArgs', label: 'Extra Odoo options', multiline: true, hint: 'One per line, added to every server. The server already runs with --dev=all unless you set another --dev here.' },
  ]},
  { title: 'PostgreSQL', intro: 'Leave everything empty to use the local socket with your own user. Passwords are never stored: use peer authentication or ~/.pgpass.', rows: [
    { key: 'DBHost', label: 'Host or socket', placeholder: 'Local socket' },
    { key: 'DBPort', label: 'Port', placeholder: '5432' },
    { key: 'DBUser', label: 'User', placeholder: 'Your login' },
  ]},
  { title: 'Git', intro: 'Remotes: leave them empty unless they have unusual names.', rows: [
    { key: 'Remote', label: 'Base remote', placeholder: 'Detected: odoo, ent or origin', hint: 'Where base branches such as 19.0 are fetched from.' },
    { key: 'PushRemote', label: 'Your fork', placeholder: 'For example odoo-dev', hint: 'Where your task branches are pushed.' },
    { key: 'BranchSuffix', label: 'Branch name ending', placeholder: 'For example meji', hint: 'Ends the branch name suggested for a new workspace, as in master-pos-refund-meji.' },
    { key: 'BackgroundFetch', label: 'Fetch base branches', options: [['', 'Every 30 minutes'], ['15', 'Every 15 minutes'], ['60', 'Every hour'], ['120', 'Every 2 hours'], ['off', 'Never']],
      hint: 'In the background, the base branches of your workspaces (and the default version) are fetched into your main clones, and each workspace sees the new base. Only remote branches such as odoo/master move: never your branches or files.' },
  ]},
  { title: 'GitHub', intro: 'Reads the review comments of your pull requests, for the PR comments section.', rows: [
    { key: 'GitHubToken', label: 'Token', secret: true, placeholder: 'github_pat_…', hint: 'A fine-grained token with read access to pull requests (public repositories need no other permission). Kept in the app\'s database on this computer and sent only to api.github.com.' },
  ]},
  { title: 'Claude', intro: 'How conversations are started in a workspace.', rows: [
    { key: 'Claude', label: 'Launcher', placeholder: '/path/to/bwrap-claude.sh', hint: 'The program or sandbox wrapper that starts Claude.' },
    { key: 'ClaudeArgs', label: 'Extra arguments', multiline: true, hint: 'One per line.' },
  ]},
  { title: 'Programs', intro: 'Used by the Open editor, Open Odoo and terminal actions.', rows: [
    { key: 'Shell', label: 'Shell', placeholder: '/usr/bin/fish', hint: 'Every terminal starts with the workspace virtual environment active.' },
    { key: 'Editor', label: 'Editor', placeholder: '/usr/bin/code' },
    { key: 'Browser', label: 'Browser', placeholder: 'System default' },
  ]},
];
export const textSizeOf = (s?: Settings) => s?.TextSize || 16;
export const themeOf = (s?: Settings) => s?.Theme === 'light' || s?.Theme === 'system' ? s.Theme : 'dark';

const normalize = (s: Settings): Settings => ({...s, ClaudeArgs: lines(s.ClaudeArgs?.join('\n') ?? ''), OdooArgs: lines(s.OdooArgs?.join('\n') ?? '')});
export function SettingsPage({ initial: raw, close, saved, preview, picture, pictureSaved }: {
  initial: Settings; close: () => void; saved: () => Promise<void>;
  preview: (s: Settings | undefined) => void; picture: string; pictureSaved: () => void;
}) {
  const [initial, setInitial] = useState(() => normalize(raw));
  const [value, set] = useState(initial);
  const [problem, error] = useState('');
  const [pending, busy] = useState(false);
  const [done, setDone] = useState(false);
  const dirty = JSON.stringify(normalize(value)) !== JSON.stringify(initial);
  // Theme, colour and background show at once; leaving without saving puts the saved ones back.
  useEffect(() => { preview(value); }, [value, preview]);
  useEffect(() => () => preview(undefined), [preview]);
  // The theme button of the sidebar saves the theme while this page is open: follow it.
  useEffect(() => {
    set(v => ({...v, Theme: raw.Theme}));
    setInitial(i => ({...i, Theme: raw.Theme}));
  }, [raw.Theme]);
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
    const control = row.options
      ? <select id={id} value={String(current ?? '')} onChange={e => set({...value, [row.key]: e.target.value})}>{row.options.map(([v, label]) => <option key={v} value={v}>{label}</option>)}</select>
      : row.multiline
      ? <textarea id={id} rows={2} value={(current as string[] | undefined)?.join('\n') ?? ''} onChange={e => set({...value, [row.key]: e.target.value.split('\n')})}/>
      : typeof current === 'number'
        ? <input id={id} type="number" value={current || ''} onChange={e => set({...value, [row.key]: Number(e.target.value)})}/>
        : <input id={id} type={row.secret ? 'password' : undefined} autoComplete={row.secret ? 'off' : undefined} spellCheck={false} placeholder={row.placeholder} value={String(current ?? '')} onChange={e => set({...value, [row.key]: e.target.value})}/>;
    return <div className="settingRow" key={row.key}>
      <label className="settingLabel" htmlFor={id}>{row.label}</label>
      <div className="settingControl">{control}{row.hint && <span className="hint">{row.hint}</span>}{row.key === 'BackgroundFetch' && <BackgroundFetchStatus/>}</div>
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
        <div className="settingRow"><span className="settingLabel">Text size</span>
          <div className="settingControl"><Segmented label="Text size" value={String(textSizeOf(value))} options={[['14','Normal'],['16','Large'],['18','Larger']]} change={size => set({...value, TextSize: Number(size)})}/>
            <span className="hint">Scales the whole window. Terminals have their own size: Ctrl+= and Ctrl+− in a terminal.</span></div>
        </div>
        <AppearanceRows value={value} set={set} picture={picture} pictureSaved={pictureSaved}/>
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
