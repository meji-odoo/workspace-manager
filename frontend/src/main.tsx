import { useEffect, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { api, copy, lines, listen, type LogEvent, type State, type Status, type Term, type Workspace } from './api';
import { CreateForm, Dialog, Field, Menu, SettingsPage, themeOf, type MenuItem } from './forms';
import { Icon, Mark } from './icons';
import { Runbot } from './runbot';
import { TerminalPanel, terminalEvents } from './terminals';
import './style.css';

const sections = ['Terminal', 'Claude', 'Server logs', 'Git', 'Database', 'Tests', 'Runbot'] as const;
type Section = typeof sections[number];
type Health = 'running' | 'error' | 'attention' | 'stopped';
const healthText: Record<Health, string> = { running: 'Running', error: 'Server error', attention: 'Needs attention', stopped: 'Stopped' };
const health = (w: Workspace, badges?: Record<string, string>): Health =>
  w.Status !== 'ready' ? 'attention' : badges?.server === 'Running' ? 'running' : badges?.server === 'Server error' ? 'error' : 'stopped';

function WorkspaceView({ w, visible, changed, startTerminal, terms, closeTerminal, updateBadge, menu }: {
  w: Workspace; visible: boolean; changed: () => Promise<void>; startTerminal: (id: string, kind: string, target?: string, prompt?: string) => Promise<Term>;
  terms: Term[]; closeTerminal: (session: Term) => Promise<void>; updateBadge: (name: string, status: string) => void; menu: MenuItem[];
}) {
  const [section, select] = useState<Section>('Terminal');
  const [session, setSession] = useState('');
  const [repo, setRepo] = useState('community');
  const [gitValue,setGitValue] = useState('');
  const [tags,setTags] = useState(w.TestTags);
  const [prompt,setPrompt] = useState(w.Prompt);
  const [modules,setModules] = useState(w.Modules);
  const [backup,setBackup] = useState('');
  const [dbConfirm,setDBConfirm] = useState('');
  const [status,setStatus] = useState<Status>();
  const [serverError,setServerError] = useState(false);
  const [output,setOutput] = useState('');
  const [logs,setLogs] = useState({server:'',job:''});
  const [logKind,setLogKind] = useState<'server' | 'job'>('server');
  const [problem,error] = useState('');
  const [pending,busy] = useState('');
  const [config,setConfig] = useState<string>();
  const [http,setHTTP] = useState(w.HTTP);
  const [gevent,setGevent] = useState(w.Gevent);
  const [expanded,setExpanded] = useState(false);
  const [split,setSplit] = useState(false);
  useEffect(() => {
    const load = () => void api().ServerStatus(w.ID,'server').then(result => {
      setStatus(result);
      updateBadge('server',result.Running ? 'Running' : 'Stopped');
    }).catch(() => {});
    load();
    const timer = window.setInterval(() => {
      void api().ServerStatus(w.ID,'server').then(result => {
        setStatus(result);
        if (result.Running) updateBadge('server','Running');
      }).catch(() => {});
    },3000);
    const off = listen<LogEvent>('log', log => {
      if (log.ID === w.ID && (log.Kind === 'server' || log.Kind === 'job')) {
        setLogs(old => ({...old,[log.Kind]:(old[log.Kind as 'server' | 'job'] + log.Text + (log.Exited ? '\n' : '')).slice(-262144)}));
        if (log.Exited && log.Kind === 'server') {
          setStatus(undefined);
          setServerError(log.Text.includes('exit status'));
          updateBadge('server',log.Text.includes('exit status') ? 'Server error' : 'Stopped');
        }
      }
    });
    for (const kind of ['server','job'] as const) {
      void api().Log(w.ID,kind,false).then(log => setLogs(old => old[kind] ? old : {...old,[kind]:log})).catch(() => {});
    }
    return () => {off();window.clearInterval(timer);};
  }, [w.ID]); // A mounted workspace keeps its own event stream.
  const act = async (label: string, fn: () => Promise<unknown>) => {
    error('');setOutput('');busy(label);
    try {const result = await fn();if (typeof result === 'string') setOutput(result);}
    catch(e){error(String(e));}finally{busy('');}
  };
  const launch = async (kind: string, target = '', text = '') => {
    const next = await startTerminal(w.ID,kind,target,text);
    setSession(next.Key); select(kind === 'claude' ? 'Claude' : 'Terminal');
  };
  const action = (label: string, fn: () => Promise<unknown>, disabled = false, className = '') =>
    <button className={className} disabled={disabled || !!pending} onClick={() => void act(label,fn)}>{label}</button>;
  const server = async (mode: string) => {
    setServerError(false);
    if (mode !== 'start') await api().Stop(w.ID,'server');
    if (mode !== 'stop') await api().Start(w.ID,'server','');
    const now = await api().ServerStatus(w.ID,'server');
    setStatus(now); updateBadge('server',now.Running ? 'Running' : 'Stopped');
  };
  const run = (label: string, fn: () => Promise<unknown>) => () => void act(label, fn);
  const matching = terms.filter(t => (t.Kind === 'claude') === (section === 'Claude'));
  const chosen = matching.find(t => t.Key === session) ?? matching.at(-1);
  const splitWith = split ? matching.filter(t => t.Key !== chosen?.Key).at(-1) : undefined;
  const terminalArea = section === 'Terminal' || section === 'Claude';
  const ready = w.Status === 'ready';
  const state: Health = !ready ? 'attention' : status?.Running ? 'running' : serverError ? 'error' : 'stopped';
  const toolsMenu: MenuItem[] = [
    { label: 'Open in editor', icon: 'external', run: run('Open editor', () => api().OpenResource(w.ID,'editor')) },
    { label: 'Open folder', icon: 'folder', run: run('Open folder', () => api().OpenResource(w.ID,'folder')) },
    { label: 'Edit Odoo configuration', icon: 'gear', run: run('Edit Odoo config', async () => setConfig(await api().Config(w.ID,'',false))) },
    'separator',
    { label: 'Copy path', icon: 'copy', run: run('Copy path', () => copy(w.Path)) },
    { label: 'Copy branch name', icon: 'copy', run: run('Copy branch', () => copy(w.Branch)) },
    { label: 'Copy server command', icon: 'copy', run: run('Copy command', async () => copy((await api().Command(w.ID,'server','')).map(s => "'" + s.replaceAll("'","'\\''") + "'").join(' '))) },
    'separator',
    ...menu,
  ];
  return <article className="workspace" hidden={!visible}>
    <header className="workspaceHeading">
      <div className="topline">
        <div className="crumb">{w.Task ? <>Task <strong>{w.Task}</strong> · </> : null}Odoo <strong>{w.Base}</strong>
          <button className="iconButton small" aria-label="Copy branch name" title="Copy branch name" onClick={() => void copy(w.Branch)}><Icon name="copy" size={14}/></button></div>
        <div className="row">
          <button disabled={!ready || !!pending} onClick={() => void act('Opening Odoo',() => api().OpenResource(w.ID,'odoo'))}><Icon name="external"/>Open Odoo</button>
          {status?.Running
            ? <><button disabled={!!pending} onClick={() => void act('Restarting',() => server('restart'))}><Icon name="restart"/>Restart</button>
              <button className="primary" disabled={!!pending} onClick={() => void act('Stopping',() => server('stop'))}><Icon name="stop"/>Stop</button></>
            : <button className="primary" disabled={!ready || !!pending} onClick={() => void act('Starting',() => server('start'))}><Icon name="play"/>Start Odoo</button>}
          <Menu items={toolsMenu}/>
        </div>
      </div>
      <h1>{w.Name}</h1>
      <div className="meta">
        <span className={'status ' + state}><i/>{healthText[state]}{status?.Running ? ' · PID ' + status.PID : ''}</span>
        <span className="mono">{w.Branch}</span>
        <span>{w.Database}</span>
        <span>:{w.HTTP}</span>
        <span>{w.Repos.map(r => r.Name).join(' · ')}</span>
      </div>
      {!ready && <div className="card notice">
        <Icon name="alert" size={18}/>
        <div className="stack tight">
          <strong>{w.Status === 'creating' ? 'This workspace is still being created' : w.Status.startsWith('Missing worktree:') ? 'A worktree folder is missing' : 'This workspace could not be created'}</strong>
          <pre>{w.Status}</pre>
          {w.Status !== 'creating' && !w.Status.startsWith('Missing worktree:') && <div>{action('Retry provisioning',async () => {try {await api().Retry(w.ID);} finally {await changed();}})}</div>}
        </div>
      </div>}
    </header>
    <nav className="tabs" aria-label="Workspace tools">{sections.map(item => <button className={item === section ? 'on' : ''} key={item} onClick={() => {select(item);setOutput('');error('');}}>{item}</button>)}</nav>
    <div className={'workspaceBody' + (expanded && terminalArea ? ' expanded' : '')}>
      {pending && <p className="muted" role="status">{pending}…</p>}
      {problem && <pre role="alert" className="error">{problem}</pre>}
      {output && <pre className="output">{output}</pre>}
      {section === 'Terminal' && <div className="row wrap"><span className="muted">New terminal in</span>{['workspace',...w.Repos.map(r => r.Name),'postgres','shell'].map(kind => <span key={kind}>{action(kind === 'shell' ? 'Odoo shell' : kind === 'postgres' ? 'PostgreSQL' : kind,() => launch(kind))}</span>)}</div>}
      {section === 'Claude' && <div className="row wrap"><input className="grow" placeholder="What should Claude work on?" value={prompt} onChange={e => setPrompt(e.target.value)}/>
        {action('New conversation',() => launch('claude','',prompt),false,'primary')}
        {(w.Conversations ?? []).map(id => <button key={id} disabled={!!pending || terms.some(t => t.Conversation === id)} onClick={() => void act('Resume Claude',() => launch('claude',id))}>Resume {id.slice(0,8)}</button>)}
      </div>}
      {terminalArea && matching.length > 0 && <div className="row wrap terminalTabs">
        {matching.map((t,i) => <div className={'terminalTab' + (chosen?.Key === t.Key ? ' on' : '')} key={t.Key}><button onClick={() => setSession(t.Key)}>{t.Kind} {i + 1}</button><button aria-label="Close terminal" onClick={() => void closeTerminal(t).catch(e => error(String(e)))}><Icon name="close" size={12}/></button></div>)}
        <span className="grow"/>
        {matching.length > 1 && <button className="ghost" onClick={() => setSplit(!split)}>{split ? 'Single view' : 'Split view'}</button>}
        <button className="ghost" onClick={() => setExpanded(!expanded)}>{expanded ? 'Exit full screen' : 'Full screen'}</button>
      </div>}
      {terminalArea && matching.length === 0 && <div className="card emptyCard">{section === 'Claude' ? 'No conversation yet. Describe the task above and start one.' : 'No terminal open. Pick where to open one above.'}</div>}
      <div hidden={!terminalArea} className={splitWith ? 'split terminalGroup' : 'terminalGroup'}>
        {terms.map(t => <TerminalPanel key={t.Key} item={t} visible={visible && terminalArea && (chosen?.Key === t.Key || splitWith?.Key === t.Key)}/>)}
      </div>
      {section === 'Server logs' && <div className="stack"><div className="row">
        <select value={logKind} onChange={e => setLogKind(e.target.value === 'server' ? 'server' : 'job')}><option value="server">Odoo server</option><option value="job">Tests and module jobs</option></select>
        {action('Reload',async () => {const log = await api().Log(w.ID,logKind,false);setLogs(old => ({...old,[logKind]:log}));})}
        {action('Clear log',async () => {if (window.confirm('Clear this log?')) {await api().Log(w.ID,logKind,true);setLogs(old => ({...old,[logKind]:''}));}})}
      </div><pre className="output logOutput">{logs[logKind] || 'No output yet.'}</pre></div>}
      {section === 'Git' && <div className="stack">
        <section className="card panel"><h3>Inspect</h3>
          <div className="row wrap"><select aria-label="Repository" value={repo} onChange={e => setRepo(e.target.value)}>{w.Repos.map(r => <option key={r.Name}>{r.Name}</option>)}</select>
            {(['status','diff','staged','branches','fetch','pull','open'] as const).map(op => <span key={op}>{action(op,async () => {
              const result = await api().Git(w.ID,repo,op,'');
              if (op === 'status') updateBadge('git',/^((UU|AA|DD|AU|UA|DU|UD) )/m.test(result) ? 'Conflicts' : result.trim().split('\n').length > 1 ? 'Changes' : '');
              return result;
            })}</span>)}</div></section>
        <section className="card panel"><h3>Change</h3>
          <Field label="File path or commit message"><input value={gitValue} onChange={e => setGitValue(e.target.value)}/></Field>
          <div className="row wrap">{(['stage','unstage','commit','push','pr-create'] as const).map(op => <span key={op}>{action(op,async () => {
            if (['commit','push','pr-create'].includes(op) && !window.confirm('Run ' + op + ' for ' + repo + '?')) return;
            return api().Git(w.ID,repo,op,gitValue);
          })}</span>)}</div></section>
      </div>}
      {section === 'Database' && <div className="stack">
        <section className="card panel"><h3>{w.Database}</h3>
          <p className="muted">{w.DBManaged ? 'Created by Workspace Manager.' : 'External or unprovisioned database.'}</p>
          <div className="row">{action('Size and connections',() => api().Database(w.ID,'info','',''))}{action('Open psql',() => launch('postgres'))}</div></section>
        <section className="card panel"><h3>Backup</h3>
          <div className="row align-end"><Field label="New backup directory"><input value={backup} onChange={e => setBackup(e.target.value)} placeholder="/absolute/path/to/new-backup"/></Field>
            {action('Export database and filestore',() => api().Database(w.ID,'backup',backup,''),!backup)}</div></section>
        <section className="card panel"><h3>Ports</h3>
          <div className="row align-end"><Field label="HTTP port"><input type="number" value={http || ''} onChange={e => setHTTP(Number(e.target.value))}/></Field><Field label="Gevent port"><input type="number" value={gevent || ''} onChange={e => setGevent(Number(e.target.value))}/></Field>
            {action('Save ports',async () => {await api().Ports(w.ID,http,gevent);await changed();})}</div></section>
        {w.DBManaged && <section className="card panel dangerZone"><h3>Drop database</h3>
          <div className="row align-end"><Field label="Type the database name to drop it"><input value={dbConfirm} onChange={e => setDBConfirm(e.target.value)}/></Field>
            {action('Drop database',async () => {if (!window.confirm('Permanently drop ' + w.Database + '?')) return; const result = await api().Database(w.ID,'drop','',dbConfirm);await changed();return result;},dbConfirm !== w.Database,'danger')}</div></section>}
      </div>}
      {section === 'Tests' && <div className="stack">
        <section className="card panel"><h3>Run tests</h3>
          <Field label="Odoo test tags"><input placeholder="/point_of_sale:TestPointOfSale.test_refund" value={tags} onChange={e => setTags(e.target.value)}/></Field>
          <div className="row wrap">{action('Run tests',async () => {await api().Link(w.ID,w.PR,w.RunbotURL,tags);await changed();await api().Start(w.ID,'test',tags);setLogKind('job');select('Server logs');},false,'primary')}
            {action('Stop job',() => api().Stop(w.ID,'job'))}{action('Save test tags',async () => {await api().Link(w.ID,w.PR,w.RunbotURL,tags);await changed();})}</div></section>
        <section className="card panel"><h3>Modules</h3>
          <Field label="Modules to install or upgrade"><input value={modules} onChange={e => setModules(e.target.value)}/></Field>
          <div className="row">{(['install','upgrade'] as const).map(op => <span key={op}>{action(op,async () => {await api().Start(w.ID,op,modules);setLogKind('job');select('Server logs');})}</span>)}</div></section>
      </div>}
      <div hidden={section !== 'Runbot'}><Runbot w={w} updated={changed} badge={text => updateBadge('runbot',text)} send={text => launch('claude','',text)}/></div>
    </div>
    {config !== undefined && <Dialog title="Odoo configuration" close={() => setConfig(undefined)}><div className="stack">
      <textarea className="mono" rows={14} value={config} onChange={e => setConfig(e.target.value)} aria-label="Odoo configuration"/>
      {problem && <pre className="error">{problem}</pre>}
      <div className="row end">{action('Save configuration',async () => {await api().Config(w.ID,config,true);setConfig(undefined);},false,'primary')}</div>
    </div></Dialog>}
  </article>;
}

function App() {
  const [state,setState] = useState<State>();
  const [active,setActive] = useState('');
  const [modal,setModal] = useState<'create' | 'templates'>();
  const [settingsOpen,showSettings] = useState(false);
  const [seed,setSeed] = useState<Partial<Workspace>>();
  const [terms,setTerms] = useState<Record<string,Term[]>>({});
  const [badges,setBadges] = useState<Record<string,Record<string,string>>>({});
  const [problem,error] = useState('');
  const [progress,setProgress] = useState('');
  const [search,setSearch] = useState('');
  const [deleting,setDeleting] = useState<Workspace>();
  const [trees,setTrees] = useState(false);
  const [templateName,setTemplateName] = useState('');
  const [templateJSON,setTemplateJSON] = useState('');
  const [systemDark,setSystemDark] = useState(() => window.matchMedia?.('(prefers-color-scheme: dark)').matches ?? true);
  const refresh = async () => {setState(await api().Snapshot());};
  const attempt = async (fn: () => Promise<unknown>) => {
    error('');
    try {await fn();} catch(e) {error(String(e));}
  };
  useEffect(() => {
    const media = window.matchMedia?.('(prefers-color-scheme: dark)');
    const change = (e: MediaQueryListEvent) => setSystemDark(e.matches);
    media?.addEventListener('change', change);
    if (!window.go || !window.runtime) {error('Launch the Wails desktop application to connect to local tools.');return () => media?.removeEventListener('change', change);}
    const off = terminalEvents();
    const unprogress = listen<string>('progress',setProgress);
    void attempt(async () => {
      const snapshot = await api().Snapshot();
      setState(snapshot);
      setActive((snapshot.Workspaces.find(w => w.Open && !w.Archived && w.ID === snapshot.Active) ?? snapshot.Workspaces.find(w => w.Open && !w.Archived))?.ID ?? '');
    });
    const key = (e: KeyboardEvent) => {
      if (e.ctrlKey && e.shiftKey && e.code === 'KeyN') {e.preventDefault();setSeed(undefined);setModal('create');}
      if (e.ctrlKey && e.code === 'Comma') {e.preventDefault();showSettings(true);}
    };
    window.addEventListener('keydown',key);
    return () => {off();unprogress();window.removeEventListener('keydown',key);media?.removeEventListener('change', change);};
  }, []);
  const theme = themeOf(state?.Settings);
  const dark = theme === 'system' ? systemDark : theme === 'dark';
  useEffect(() => {document.documentElement.dataset.theme = dark ? 'dark' : 'light';}, [dark]);
  const toggleTheme = () => state && void attempt(async () => {await api().SaveSettings({...state.Settings,Theme:dark ? 'light' : 'dark'});await refresh();});
  const launch = async (id: string,kind: string,target = '',prompt = '') => {
    const item = await api().Terminal(id,kind,target,prompt);
    setTerms(old => ({...old,[id]:[...(old[id] ?? []),item]}));
    if (kind === 'claude') await refresh();
    return item;
  };
  const tab = async (id: string,action: string,name = '') => {
    await api().Tab(id,name,action,0);await refresh();
    if (action === 'open') setActive(id);
    if (id === active && (action === 'close' || action === 'archive')) setActive(state?.Workspaces.find(w => w.ID !== id && w.Open && !w.Archived)?.ID ?? '');
  };
  const tabs = (state?.Workspaces ?? []).filter(w => w.Open && !w.Archived).sort((a,b) => Number(b.Pinned)-Number(a.Pinned) || a.Position-b.Position);
  const current = tabs.find(w => w.ID === active);
  const move = async (direction: number) => {
    const index = tabs.findIndex(w => w.ID === active);
    const next = index + direction;
    if (index < 0 || next < 0 || next >= tabs.length) return;
    const ids = tabs.map(w => w.ID);[ids[index],ids[next]] = [ids[next],ids[index]];
    await api().Reorder(ids);await refresh();
  };
  const openCreate = (w?: Partial<Workspace>) => {setSeed(w);setModal('create');};
  const select = (w: Workspace) => {showSettings(false);void attempt(() => tab(w.ID,'open'));};
  const matches = (state?.Workspaces ?? []).filter(w => (w.Name + ' ' + w.Branch + ' ' + w.Task).toLowerCase().includes(search.toLowerCase()));
  const groups: [string, Workspace[]][] = [
    ['Needs attention', matches.filter(w => w.Status !== 'ready' && !w.Archived)],
    ['Open', tabs.filter(w => w.Status === 'ready' && matches.includes(w))],
    ['Other workspaces', matches.filter(w => w.Status === 'ready' && !w.Open && !w.Archived)],
    ['Archived', matches.filter(w => w.Archived)],
  ];
  const workspaceMenu = (w: Workspace): MenuItem[] => [
    { label: 'Rename…', run: () => void attempt(async () => {const name = window.prompt('Workspace name',w.Name);if (name) await tab(w.ID,'rename',name);}) },
    { label: w.Pinned ? 'Unpin' : 'Pin to top', icon: 'pin', run: () => void attempt(() => tab(w.ID,'pin')) },
    { label: 'Move up', run: () => void attempt(() => move(-1)) },
    { label: 'Move down', run: () => void attempt(() => move(1)) },
    { label: 'Duplicate configuration', run: () => openCreate({...w,Name:w.Name+' copy',Branch:'',PR:''}) },
    { label: 'Save as template…', run: () => {setTemplateName(w.Name);setModal('templates');} },
    'separator',
    { label: 'Close', run: () => void attempt(() => tab(w.ID,'close')) },
    { label: 'Archive', run: () => void attempt(() => tab(w.ID,'archive')) },
    { label: 'Remove workspace…', danger: true, run: () => {setDeleting(w);setTrees(false);} },
  ];
  return <div className="app">
    <aside className="sidebar">
      <div className="brand"><Mark/><div><strong>Workspaces</strong><small>Odoo Workspace Manager · v0.1.0</small></div></div>
      <div className="row searchRow">
        <label className="search"><Icon name="search"/><input aria-label="Search workspaces" placeholder="Find a workspace" value={search} onChange={e => setSearch(e.target.value)}/></label>
        <button className="primary square" disabled={!state} aria-label="New workspace" title="New workspace (Ctrl+Shift+N)" onClick={() => openCreate()}><Icon name="plus"/></button>
      </div>
      <nav className="workspaceList" aria-label="Workspaces">
        {groups.filter(([,list]) => list.length).map(([title,list]) => <section key={title}>
          <h3 className="row spread"><span>{title}</span><span>{list.length}</span></h3>
          {list.map(w => {
            const h = health(w,badges[w.ID]);
            return <div className={'item' + (w.ID === current?.ID && !settingsOpen ? ' on' : '')} key={w.ID}>
              <button className="itemMain" onClick={() => select(w)}>
                <span className="itemName">{w.Pinned && <Icon name="pin" size={12}/>}{w.Name}</span>
                <span className="itemMeta"><span className="truncate">{w.Task ? w.Task + ' · ' : ''}{w.Base}</span><span className={'status ' + h}><i/>{healthText[h]}</span></span>
              </button>
              {w.Open && !w.Archived && <button className="iconButton small itemClose" aria-label={'Close ' + w.Name} title="Close" onClick={() => void attempt(() => tab(w.ID,'close'))}><Icon name="close" size={12}/></button>}
            </div>;
          })}
        </section>)}
        {state && !state.Workspaces.length && <p className="muted pad">No workspaces yet.</p>}
        {state && state.Workspaces.length > 0 && !matches.length && <p className="muted pad">Nothing matches “{search}”.</p>}
      </nav>
      <footer className="sidebarFooter">
        <button className={'grow' + (settingsOpen ? ' on' : '')} disabled={!state} onClick={() => showSettings(!settingsOpen)}><Icon name="gear"/>Settings<kbd>Ctrl ,</kbd></button>
        <button className="square" disabled={!state} onClick={() => setModal('templates')} title="Templates" aria-label="Templates"><Icon name="copy"/></button>
        <button className="square" disabled={!state} onClick={toggleTheme} title={dark ? 'Switch to light theme' : 'Switch to dark theme'} aria-label="Toggle theme"><Icon name={dark ? 'moon' : 'sun'}/></button>
      </footer>
    </aside>
    <main>
      {problem && <div role="alert" className="banner error"><pre>{problem}</pre><button className="iconButton" aria-label="Dismiss" onClick={() => error('')}><Icon name="close"/></button></div>}
      {state && settingsOpen && <SettingsPage initial={state.Settings} close={() => showSettings(false)} saved={refresh}/>}
      <div className="workspaces" hidden={settingsOpen}>
        {!current && <div className="empty"><Mark/><h1>{state?.Workspaces.length ? 'Pick a workspace' : 'Create your first workspace'}</h1><p>{state?.Workspaces.length ? 'Choose one in the sidebar to pick up where you left off.' : 'Each Odoo task gets its own worktrees, database, ports and terminals.'}</p>
          <button className="primary" disabled={!state} onClick={() => openCreate()}><Icon name="plus"/>New workspace</button></div>}
        {state?.Workspaces.map(w => <WorkspaceView key={w.ID} w={w} visible={w.ID === current?.ID} changed={refresh} menu={workspaceMenu(w)}
          terms={terms[w.ID] ?? []} startTerminal={launch} updateBadge={(name,status) => setBadges(old => ({...old,[w.ID]:{...old[w.ID],[name]:status}}))}
          closeTerminal={async term => {await api().TerminalClose(term.Key);setTerms(old => ({...old,[w.ID]:old[w.ID]?.filter(t => t.Key !== term.Key) ?? []}));}}/>)}
      </div>
      {progress && <div className="toast" role="status">{progress}</div>}
    </main>
    {state && modal === 'create' && <CreateForm state={state} seed={seed} close={() => {setModal(undefined);setProgress('');}} onCreate={async w => {
      let created: Workspace;
      try {created = await api().Create({...w,Args:lines(w.Args?.join('\n') ?? '')});}
      finally {setProgress('');await refresh();}
      setModal(undefined);showSettings(false);setActive(created.ID);
      await attempt(() => api().Tab(created.ID,'','focus',0));
      if (created.AutoServer) await attempt(async () => {
        await api().Start(created.ID,'server','');
        setBadges(old => ({...old,[created.ID]:{...old[created.ID],server:'Running'}}));
      });
      if (created.AutoClaude) await attempt(() => launch(created.ID,'claude','',created.Prompt));
    }}/>}
    {state && modal === 'templates' && <Dialog title="Workspace templates" close={() => setModal(undefined)} wide><div className="stack">
      {state.Templates.length === 0 && <p className="muted">No templates yet. Save the current workspace as one below.</p>}
      {state.Templates.map(t => <div className="card templateRow" key={t.ID}><strong className="grow">{t.Name}</strong><button onClick={() => openCreate(t)}>Use</button><button onClick={() => setTemplateJSON(JSON.stringify(t,null,2))}>Edit or export</button><button className="danger" onClick={() => void attempt(async () => {if (window.confirm('Remove template '+t.Name+'?')) {await api().Template(t,true);await refresh();}})}>Remove</button></div>)}
      <div className="row align-end"><Field label="Template name"><input value={templateName} onChange={e => setTemplateName(e.target.value)}/></Field>
        <button disabled={!current || !templateName} onClick={() => void attempt(async () => {await api().Template({...current,ID:'',Name:templateName},false);await refresh();})}>Save current workspace</button></div>
      <Field label="Template JSON"><textarea className="mono" rows={8} value={templateJSON} onChange={e => setTemplateJSON(e.target.value)}/></Field>
      <div className="row wrap"><button onClick={() => void copy(templateJSON)}>Copy JSON</button><button onClick={() => void attempt(async () => {await api().Template(JSON.parse(templateJSON),false);await refresh();})}>Save edited or imported template</button>
        <button onClick={() => void attempt(async () => {await api().Template({...JSON.parse(templateJSON),ID:''},false);await refresh();})}>Save as new template</button></div>
    </div></Dialog>}
    {deleting && <Dialog title={'Remove ' + deleting.Name} close={() => setDeleting(undefined)}><div className="stack">
      <p>Remove this workspace from the manager. Its database, branches, logs, configuration and Claude history stay on disk.</p>
      <label className="check"><input type="checkbox" checked={trees} onChange={e => setTrees(e.target.checked)}/>Also remove clean linked worktrees</label>
      {trees && <pre className="output">{deleting.Repos.map(r => r.Path).join('\n')}</pre>}
      {problem && <pre className="error">{problem}</pre>}
      <div className="row end"><button onClick={() => setDeleting(undefined)}>Cancel</button><button className="danger solid" onClick={() => void attempt(async () => {await api().Delete(deleting.ID,trees);await refresh();setDeleting(undefined);if (deleting.ID === active) setActive(tabs.find(w => w.ID !== active)?.ID ?? '');})}>Remove workspace</button></div>
    </div></Dialog>}
  </div>;
}
createRoot(document.getElementById('root')!).render(<App/>);
