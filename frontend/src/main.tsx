import { useEffect, useRef, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { api, copy, lines, listen, type DiffSummary, type LogEvent, type State, type Status, type Term, type Workspace } from './api';
import { AskHost, CreateForm, Dialog, Field, Menu, SettingsPage, ask, confirmAction, textSizeOf, themeOf, type MenuItem } from './forms';
import { Icon, Mark } from './icons';
import { Backdrop, hasBackdrop, useAccent, usePicture } from './appearance';
import { DiskUsageDialog, Palette, type Command } from './palette';
import { SelfReview } from './selfreview';
import { PullRequestComments } from './prcomments';
import { SidebarResizer, useSidebar } from './sidebar';
import { ChangedModules, ForwardPorts, UpdateFromBase, forwardPortSeed, useForwardPorts } from './automation';
import { SkillsPage } from './skills';
import { Runbot } from './runbot';
import { TerminalPanel, altDigit, terminalEvents } from './terminals';
import { UpdateDialog, useUpdate, useVersion } from './update';
import './style.css';

const sections = ['Terminal', 'Claude', 'Git', 'Database', 'Tests', 'Self review', 'PR comments', 'Runbot'] as const;
type Section = typeof sections[number];
/** The section and log shown in each workspace, kept in this browser profile so a restart reopens them. */
function remembered<T extends string>(key: string, allowed: readonly T[], fallback: T): T {
  try { const value = localStorage.getItem(key) as T | null; return value && allowed.includes(value) ? value : fallback; } catch { return fallback; }
}
function without<T>(record: Record<string, T>, key: string) { const copy = {...record}; delete copy[key]; return copy; }
function remember(key: string, value: string) { try { localStorage.setItem(key, value); } catch { /* storage unavailable */ } }
type Health = 'running' | 'error' | 'attention' | 'stopped';
const compact = (n: number) => n >= 1000 ? (n / 1000).toFixed(n >= 10000 ? 0 : 1) + 'k' : String(n);
const diffTitle = (d: DiffSummary) => (d.Repos ?? []).map(r => `${r.Name}: +${r.Added} −${r.Removed} in ${r.Files} files, ${r.Commits} commits${r.Untracked ? `, ${r.Untracked} untracked` : ''}`).join('\n');
/** Lines added and removed since the base version, over every repository of the workspace. */
function Diff({ d, full = false }: { d?: DiffSummary; full?: boolean }) {
  if (!d || (!d.Files && !d.Untracked)) return full && d ? <span className="muted">no changes</span> : null;
  const fmt = full ? (n: number) => n.toLocaleString() : compact;
  return <span className="diff" title={diffTitle(d)}>
    <span className="add">+{fmt(d.Added)}</span> <span className="del">−{fmt(d.Removed)}</span>
    {full && <span className="muted"> in {d.Files.toLocaleString()} files · {d.Commits} commit{d.Commits === 1 ? '' : 's'}{d.Untracked ? ` · ${d.Untracked} untracked` : ''}</span>}
  </span>;
}
const healthText: Record<Health, string> = { running: 'Running', error: 'Server error', attention: 'Needs attention', stopped: 'Stopped' };
const health = (w: Workspace, badges?: Record<string, string>): Health =>
  w.Status !== 'ready' ? 'attention' : badges?.server === 'Running' ? 'running' : badges?.server === 'Server error' ? 'error' : 'stopped';

const debugModes: [string, string][] = [['1', 'debug mode'], ['assets', 'debug mode with assets'], ['tests', 'debug mode with tests']];

function WorkspaceView({ w, visible, changed, startTerminal, terms, closeTerminal, updateBadge, menu, diff, diffChanged, register, hasToken, openSettings }: {
  w: Workspace; visible: boolean; changed: () => Promise<void>; startTerminal: (id: string, kind: string, target?: string, prompt?: string) => Promise<Term>;
  terms: Term[]; closeTerminal: (session: Term) => Promise<void>; updateBadge: (name: string, status: string) => void; menu: MenuItem[];
  diff?: DiffSummary; diffChanged: () => void; register: (commands: Command[]) => void; hasToken: boolean; openSettings: () => void;
}) {
  const [section, setSection] = useState<Section>(() => remembered('section:' + w.ID, sections, 'Terminal'));
  const select = (next: Section) => {setSection(next);remember('section:' + w.ID, next);};
  const [session, setShown] = useState('');
  // Counts the times a terminal is chosen, so choosing the one already shown gives it the keyboard again.
  const [focusTick, setFocusTick] = useState(0);
  const setSession = (key: string) => {setShown(key);setFocusTick(n => n + 1);};
  // The command palette, once closed, gives the keyboard back to the terminal shown.
  useEffect(() => {
    if (!visible) return;
    const refocus = () => setFocusTick(n => n + 1);
    window.addEventListener('owm:refocus', refocus);
    return () => window.removeEventListener('owm:refocus', refocus);
  }, [visible]);
  const [repo, setRepo] = useState('community');
  const [gitValue,setGitValue] = useState('');
  const [tags,setTags] = useState(w.TestTags);
  const [modules,setModules] = useState(w.Modules);
  const [backup,setBackup] = useState('');
  const [status,setStatus] = useState<Status>();
  const [serverError,setServerError] = useState(false);
  const [output,setOutput] = useState('');
  const clearJob = useRef<() => void>(undefined);
  // Terminals that printed while hidden ('output') or whose program ended ('exited'), and names given to tabs.
  const [activity,setActivity] = useState<Record<string, 'output' | 'exited'>>({});
  const [names,setNames] = useState<Record<string, string>>({});
  const stopping = useRef(false); // the server is being stopped or restarted from the app
  const name = useRef(w.Name);
  name.current = w.Name;
  const [problem,error] = useState('');
  const [pending,busy] = useState('');
  const [config,setConfig] = useState<string>();
  const [http,setHTTP] = useState(w.HTTP);
  const [gevent,setGevent] = useState(w.Gevent);
  const [expanded,setExpanded] = useState(false);
  const [split,setSplit] = useState(false);
  useEffect(() => {
    let wasRunning = false;
    // The server runs in a shell that outlives it, so its state is read from the shell's foreground command.
    const load = () => void api().ServerStatus(w.ID,'server').then(result => {
      // Odoo ending on its own (not stopped from the app, nor with Ctrl+C in the window) while the window is
      // not in front: tell with a desktop notification.
      if (wasRunning && !result.Running && !stopping.current && !document.hasFocus())
        void api().Notify(name.current + ': Odoo stopped', 'The Odoo server of this workspace is no longer running.').catch(() => {});
      if (!result.Running) stopping.current = false;
      wasRunning = result.Running;
      setStatus(result);
      updateBadge('server',result.Running ? 'Running' : 'Stopped');
    }).catch(() => {});
    load();
    const timer = window.setInterval(load,3000);
    const off = listen<LogEvent>('log', log => {
      if (log.ID === w.ID && (log.Kind === 'server' || log.Kind === 'job')) {
        const failed = log.Text.includes('exit status');
        if (log.Exited && log.Kind === 'server') {
          setStatus(undefined);
          setServerError(failed);
          updateBadge('server',failed ? 'Server error' : 'Stopped');
        }
        // A desktop notification when a test or module job ends while the window is not in front.
        if (log.Exited && log.Kind === 'job' && !document.hasFocus())
          void api().Notify(name.current + (failed ? ': job failed' : ': job finished'), log.Text).catch(() => {});
      }
    });
    return () => {off();window.clearInterval(timer);};
  }, [w.ID]); // A mounted workspace keeps its own event stream.
  const act = async (label: string, fn: () => Promise<unknown>) => {
    error('');setOutput('');busy(label);
    try {const result = await fn();if (typeof result === 'string') setOutput(result);}
    catch(e){error(String(e));}finally{busy('');}
  };
  const claude = terms.find(t => t.Kind === 'claude');
  const launch = async (kind: string, target = '', text = '') => {
    // A workspace has one Claude conversation at a time: text sent to Claude goes into the open one.
    if (kind === 'claude' && claude) {
      if (text) await api().TerminalInput(claude.Key, '\x1b[200~' + text + '\x1b[201~\r');
      select('Claude');
      return;
    }
    const next = await startTerminal(w.ID,kind,target,text);
    setSession(next.Key); select(kind === 'claude' ? 'Claude' : 'Terminal');
  };
  // The self review has a Claude conversation of its own, shown in its section, so the workspace's keeps going.
  const reviewTerm = terms.find(t => t.Kind === 'review');
  const startReview = async (text: string) => {
    if (reviewTerm) await closeTerminal(reviewTerm);
    await startTerminal(w.ID,'review','',text);
  };
  const askReview = async (text: string) => {
    if (reviewTerm) {
      try {await api().TerminalInput(reviewTerm.Key, '\x1b[200~' + text + '\x1b[201~\r'); return;}
      catch {await closeTerminal(reviewTerm);} // it has ended: a new one starts
    }
    await startTerminal(w.ID,'review','',text);
  };
  const deleteConversation = async (id: string) => {
    if (!await confirmAction({title: 'Delete conversation ' + id.slice(0,8) + '?', message: 'Its transcript is deleted permanently: it cannot be resumed anymore.', confirm: 'Delete conversation', danger: true})) return;
    await api().DeleteConversation(w.ID,id);
    await changed();
  };
  const action = (label: string, fn: () => Promise<unknown>, disabled = false, className = '') =>
    <button className={className} disabled={disabled || !!pending} onClick={() => void act(label,fn)}>{label}</button>;
  // modules: updated (-u) as Odoo starts. show: switch to the server's terminal.
  const server = async (mode: string, modules = '', show = true) => {
    setServerError(false);
    if (mode !== 'start') stopping.current = true;
    if (mode !== 'stop' && show) {select('Terminal');setSession(w.ID + ':server');}
    if (mode !== 'start') await api().Stop(w.ID,'server');
    if (mode !== 'stop') await api().Start(w.ID,'server',modules);
    const now = await api().ServerStatus(w.ID,'server');
    if (mode !== 'stop') stopping.current = false; // started again: a later stop is Odoo's own
    setStatus(now); updateBadge('server',now.Running ? 'Running' : 'Stopped');
  };
  const run = (label: string, fn: () => Promise<unknown>) => () => void act(label, fn);
  const restartUpdating = (modules: string) => server(status?.Running ? 'restart' : 'start', modules, false);
  const dropDatabase = async () => {
    stopping.current = true; // the server stops for the drop: no "Odoo stopped" notification
    const result = await api().Database(w.ID,'drop','','');
    await changed();
    return result;
  };
  const openOdoo = (debug = '') => void act(debug ? 'Opening Odoo in debug mode' : 'Opening Odoo', () => api().OpenOdoo(w.ID, debug));
  const serverTerm: Term = {Key: w.ID + ':server', Kind: 'server', Conversation: ''};
  // The Odoo server is always the first tab of Terminal, so Start Odoo can show it and breakpoints can be answered there.
  const matching = section === 'Claude' ? terms.filter(t => t.Kind === 'claude') : [serverTerm, ...terms.filter(t => t.Kind !== 'claude' && t.Kind !== 'review')];
  const chosen = matching.find(t => t.Key === session) ?? matching.at(-1);
  const splitWith = split ? matching.filter(t => t.Key !== chosen?.Key).at(-1) : undefined;
  const terminalArea = section === 'Terminal' || section === 'Claude';
  const ready = w.Status === 'ready';
  const state: Health = !ready ? 'attention' : status?.Running ? 'running' : serverError ? 'error' : 'stopped';
  const terminalTabs = [serverTerm, ...terms.filter(t => t.Kind !== 'claude' && t.Kind !== 'review')];
  const close = (t: Term) => void closeTerminal(t).then(() => {
    setActivity(old => without(old, t.Key));
    setNames(old => without(old, t.Key));
  }).catch(e => error(String(e)));
  const rename = async (t: Term, label: string) => {
    const next = await ask({title: 'Rename terminal', input: true, value: names[t.Key] ?? label, placeholder: 'Terminal name', confirm: 'Rename'});
    if (next !== null) setNames(old => ({...old, [t.Key]: next.trim() || label}));
  };
  // Choosing a tab clears its mark of new output (an ended program keeps its mark).
  useEffect(() => {
    if (visible && terminalArea && chosen && activity[chosen.Key] === 'output') setActivity(old => without(old, chosen.Key));
  });
  // Workspace shortcuts, from any section: Alt+0 to Alt+9 terminal tabs, Alt+C/L/G sections, Ctrl+Shift+T/W
  // open or close a terminal, Ctrl+Shift+R restart (or start) Odoo, Ctrl+Shift+S start or stop it.
  useEffect(() => {
    if (!visible) return;
    const key = (event: KeyboardEvent) => {
      const tab = terminalTabs[altDigit(event)];
      const go = (fn: () => void) => {event.preventDefault();fn();};
      if (tab) return go(() => {select('Terminal');setSession(tab.Key);});
      if (event.altKey && !event.ctrlKey && !event.shiftKey && !event.metaKey) {
        const target = ({KeyC: 'Claude', KeyG: 'Git'} as Record<string, Section>)[event.code];
        if (target) go(() => select(target));
        return;
      }
      if (!event.ctrlKey || !event.shiftKey || event.altKey || event.metaKey || pending) return;
      if (event.code === 'KeyT') go(() => void act('Opening terminal',() => launch('workspace')));
      else if (event.code === 'KeyW' && section === 'Terminal' && chosen && chosen.Key !== serverTerm.Key) go(() => close(chosen));
      else if (event.code === 'KeyR' && ready) go(() => void act(status?.Running ? 'Restarting' : 'Starting',() => server(status?.Running ? 'restart' : 'start')));
      else if (event.code === 'KeyS' && ready) go(() => void act(status?.Running ? 'Stopping' : 'Starting',() => server(status?.Running ? 'stop' : 'start')));
    };
    window.addEventListener('keydown', key);
    return () => window.removeEventListener('keydown', key);
  });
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
  const hasTask = /^#?[1-9][0-9]*$/.test(w.Task.trim());
  const commands: Command[] = [
    ...(ready ? [
      { label: 'Open Odoo', run: () => openOdoo() },
      ...debugModes.map(([mode, text]) => ({ label: 'Open Odoo in ' + text, run: () => openOdoo(mode) })),
      status?.Running
        ? { label: 'Restart Odoo', keys: 'Ctrl+Shift+R', run: run('Restarting', () => server('restart')) }
        : { label: 'Start Odoo', keys: 'Ctrl+Shift+S', run: run('Starting', () => server('start')) },
      ...(status?.Running ? [{ label: 'Stop Odoo', keys: 'Ctrl+Shift+S', run: run('Stopping', () => server('stop')) }] : []),
    ] : []),
    ...(hasTask ? [{ label: 'Open task ' + w.Task + ' on odoo.com', run: run('Opening the task', () => api().OpenResource(w.ID, 'task')) }] : []),
    { label: 'New terminal', keys: 'Ctrl+Shift+T', run: run('Opening terminal', () => launch('workspace')) },
    ...sections.map(item => ({ label: 'Show ' + item, keys: ({Claude: 'Alt+C', Git: 'Alt+G'} as Record<string, string>)[item], run: () => select(item) })),
    { label: 'Fetch base branches', run: () => {select('Git');void act('Fetch base branches', async () => {const result = await api().FetchBase(w.ID);diffChanged();return result;});} },
    ...(ready ? [
      { label: 'Update from base', run: () => select('Git') },
      { label: (status?.Running ? 'Restart' : 'Start') + ' Odoo updating the changed modules', run: run('Updating modules', async () => {
        const modules = (await api().ChangedModules(w.ID)) ?? [];
        if (!modules.length) return 'No module changed in this workspace.';
        await server(status?.Running ? 'restart' : 'start', modules.join(','));
      }) },
      { label: 'Drop database ' + w.Database, run: run('Dropping database', dropDatabase) },
    ] : []),
    ...(w.TestTags ? [{ label: 'Run tests ' + w.TestTags, run: () => void act('Run tests', async () => {await api().Start(w.ID,'test',w.TestTags);select('Tests');}) }] : []),
    ...toolsMenu.flatMap(item => item === 'separator' || item.disabled ? [] : [{ label: item.label.replace(/…$/, ''), run: item.run }]),
  ].map(c => ({ ...c, group: w.Name }));
  useEffect(() => { if (visible) register(commands); });
  return <article className="workspace" hidden={!visible}>
    <header className="workspaceHeading">
      <div className="topline">
        <div className="crumb">{w.Task ? <>Task <strong>{w.Task}</strong> · </> : null}Odoo <strong>{w.Base}</strong>{diff && <> · <Diff d={diff} full/></>}
          <button className="iconButton small" aria-label="Copy branch name" title="Copy branch name" onClick={() => void copy(w.Branch)}><Icon name="copy" size={14}/></button></div>
        <div className="row">
          {hasTask && <button title={'Open task ' + w.Task + ' on odoo.com'} onClick={() => void act('Opening the task',() => api().OpenResource(w.ID,'task'))}><Icon name="external"/>Task</button>}
          <div className="openOdoo">
            <button disabled={!ready || !!pending} onClick={() => openOdoo()}><Icon name="external"/>Open Odoo</button>
            <Menu label="Open Odoo in debug mode" icon="chevron" items={debugModes.map(([mode, text]) => ({ label: 'Open in ' + text, disabled: !ready || !!pending, run: () => openOdoo(mode) }))}/>
          </div>
          {status?.Running
            ? <><button disabled={!!pending} onClick={() => void act('Restarting',() => server('restart'))}><Icon name="restart"/>Restart</button>
              <button className="primary" disabled={!!pending} onClick={() => void act('Stopping',() => server('stop'))}><Icon name="stop"/>Stop</button></>
            : <button className="primary" disabled={!ready || !!pending} onClick={() => void act('Starting',() => server('start'))}><Icon name="play"/>Start Odoo</button>}
          <Menu items={toolsMenu} framed/>
        </div>
      </div>
      <h1>{w.Name}</h1>
      <div className="meta">
        <span className={'status ' + state}><i/>{healthText[state]}{status?.Running ? ' · PID ' + status.PID : ''}</span>
        <span className="mono">{w.Branch}</span>
        <span>{w.Database}</span>
        <span title={status?.Running ? 'Port chosen when the server started' : 'Saved port, used when the first port of Settings is busy'}>localhost:{status?.Running && status.HTTP ? status.HTTP : w.HTTP}</span>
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
      {section === 'Claude' && !claude && <div className="card emptyCard claudeStart">
        <p>No Claude conversation is open in this workspace.</p>
        <div className="row wrap">{action('New conversation',() => launch('claude'),false,'primary')}
          {(w.Conversations ?? []).slice().reverse().map(id => <span className="splitButton" key={id}>
            <button disabled={!!pending} onClick={() => void act('Resume Claude',() => launch('claude',id))}>Resume {id.slice(0,8)}</button>
            <button className="squareButton deleteSide" aria-label={'Delete conversation ' + id.slice(0,8)} title="Delete conversation" disabled={!!pending} onClick={() => void act('Delete conversation',() => deleteConversation(id))}><Icon name="close" size={14}/></button>
          </span>)}</div>
      </div>}
      {section === 'Claude' && claude && <div className="row claudeBar">
        <span className="status running"><i/>Claude · {claude.Conversation.slice(0,8)}</span>
        <span className="grow"/>
        <button className="ghost" onClick={() => setExpanded(!expanded)}>{expanded ? 'Exit full screen' : 'Full screen'}</button>
        <button className="ghost" onClick={() => close(claude)}><Icon name="close" size={14}/>End conversation</button>
      </div>}
      {section === 'Terminal' && <div className="row wrap terminalTabs">
        {matching.map((t,i) => <div className={'terminalTab' + (chosen?.Key === t.Key ? ' on' : '') + (activity[t.Key] ? ' tab-' + activity[t.Key] : '')} key={t.Key}
          onAuxClick={e => { if (e.button === 1 && t !== serverTerm) { e.preventDefault(); close(t); } }}>{t === serverTerm
          ? <button title="Alt+0" onClick={() => setSession(t.Key)}><span className={'status ' + state}><i/></span>Odoo server</button>
          : <><button title={(i <= 9 ? 'Alt+' + i + ' · ' : '') + 'double-click to rename, middle-click to close' + (activity[t.Key] === 'exited' ? ' · ended' : activity[t.Key] ? ' · new output' : '')}
              onClick={() => setSession(t.Key)} onDoubleClick={() => void rename(t, t.Kind)}>{activity[t.Key] && <i className="activity" aria-label={activity[t.Key] === 'exited' ? 'ended' : 'new output'}/>}{names[t.Key] ?? t.Kind} {i}</button>
            <button aria-label="Close terminal" title="Close (Ctrl+Shift+W)" onClick={() => close(t)}><Icon name="close" size={12}/></button></>}</div>)}
        <span className="grow"/>
        {matching.length > 1 && <button className="ghost" onClick={() => setSplit(!split)}>{split ? 'Single view' : 'Split view'}</button>}
        <button className="ghost" onClick={() => setExpanded(!expanded)}>{expanded ? 'Exit full screen' : 'Full screen'}</button>
      </div>}
      <div hidden={!terminalArea} className={splitWith ? 'split terminalGroup' : 'terminalGroup'}>
        <TerminalPanel item={serverTerm} history={() => api().Log(w.ID,'server',false)} visible={visible && section === 'Terminal' && (chosen?.Key === serverTerm.Key || splitWith?.Key === serverTerm.Key)}
          focused={section === 'Terminal' && chosen?.Key === serverTerm.Key} focusTick={focusTick}/>
        {terms.filter(t => t.Kind !== 'review').map(t => <TerminalPanel key={t.Key} item={t} search={t.Kind !== 'claude'} visible={visible && terminalArea && (chosen?.Key === t.Key || splitWith?.Key === t.Key)}
          focused={terminalArea && chosen?.Key === t.Key} focusTick={focusTick}
          activity={kind => setActivity(old => old[t.Key] === kind || old[t.Key] === 'exited' ? old : {...old, [t.Key]: kind})}/>)}
      </div>
      {section === 'Git' && <div className="stack">
        <section className="card panel"><h3>Inspect</h3>
          <div className="row wrap"><select aria-label="Repository" value={repo} onChange={e => setRepo(e.target.value)}>{w.Repos.map(r => <option key={r.Name}>{r.Name}</option>)}</select>
            {(['status','diff','staged','branches','fetch','pull','open'] as const).map(op => <span key={op}>{action(op,async () => {
              const result = await api().Git(w.ID,repo,op,'');
              diffChanged();
              if (op === 'status') updateBadge('git',/^((UU|AA|DD|AU|UA|DU|UD) )/m.test(result) ? 'Conflicts' : result.trim().split('\n').length > 1 ? 'Changes' : '');
              return result;
            })}</span>)}</div></section>
        <section className="card panel"><h3>Base branches</h3>
          <p className="hint">Fetches the base branch of every repository ({w.Repos.map(r => r.Name + ' ' + (r.Base || w.Base)).join(', ')}) from its remote, and fast-forwards the local branch of that name when it has no commits or changes of its own.</p>
          <div className="row">{action('Fetch base branches',async () => {const result = await api().FetchBase(w.ID);diffChanged();return result;})}</div></section>
        <UpdateFromBase w={w} running={!!status?.Running} restart={restartUpdating} send={prompt => launch('claude','',prompt)} changed={diffChanged}/>
        <section className="card panel"><h3>Change</h3>
          <Field label="File path or commit message"><input value={gitValue} onChange={e => setGitValue(e.target.value)}/></Field>
          <div className="row wrap">{(['stage','unstage','commit','push','pr-create'] as const).map(op => <span key={op}>{action(op,async () => {
            if (['commit','push','pr-create'].includes(op) && !await confirmAction({title: ({commit: 'Commit', push: 'Push', 'pr-create': 'Create a pull request'} as Record<string, string>)[op] + ' in ' + repo + '?', message: op === 'commit' ? <>Message: <code>{gitValue || '(empty)'}</code></> : op === 'push' ? 'The current branch is pushed to its remote.' : 'A pull request is opened for the current branch.', confirm: ({commit: 'Commit', push: 'Push', 'pr-create': 'Create pull request'} as Record<string, string>)[op]})) return;
            const result = await api().Git(w.ID,repo,op,gitValue);
            diffChanged();
            return result;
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
          <p className="hint">Odoo starts on the first ports of Settings (8069 and 8072 by default) when they are free, so the running workspace keeps the same address. These ports are used when they are busy.</p>
          <div className="row align-end"><Field label="HTTP port"><input type="number" value={http || ''} onChange={e => setHTTP(Number(e.target.value))}/></Field><Field label="Gevent port"><input type="number" value={gevent || ''} onChange={e => setGevent(Number(e.target.value))}/></Field>
            {action('Save ports',async () => {await api().Ports(w.ID,http,gevent);await changed();})}</div></section>
        <section className="card panel dangerZone"><h3>Drop database</h3>
          <p className="hint">Drops {w.Database} at once: Odoo and running jobs are stopped and other connections are closed. The filestore stays in the workspace folder; the next start of Odoo creates a new database.</p>
          <div className="row">{action('Drop database',dropDatabase,false,'danger')}</div></section>
      </div>}
      {section === 'Tests' && <div className="stack">
        <ChangedModules w={w} active={visible && section === 'Tests'} running={!!status?.Running} test={setTags} upgrade={setModules} restart={restartUpdating}/>
        <section className="card panel"><h3>Run tests</h3>
          <Field label="Odoo test tags"><input placeholder="/point_of_sale:TestPointOfSale.test_refund" value={tags} onChange={e => setTags(e.target.value)}/></Field>
          <div className="row wrap">{action('Run tests',async () => {await api().Link(w.ID,w.PR,w.RunbotURL,tags);await changed();await api().Start(w.ID,'test',tags);select('Tests');},false,'primary')}
            {action('Stop job',() => api().Stop(w.ID,'job'))}{action('Save test tags',async () => {await api().Link(w.ID,w.PR,w.RunbotURL,tags);await changed();})}</div></section>
        <section className="card panel"><h3>Modules</h3>
          <Field label="Modules to install or upgrade"><input value={modules} onChange={e => setModules(e.target.value)}/></Field>
          <div className="row">{(['install','upgrade'] as const).map(op => <span key={op}>{action(op,async () => {await api().Start(w.ID,op,modules);select('Tests');})}</span>)}</div></section>
        <div className="row"><h3 className="grow">Output of tests and module jobs</h3>
          {action('Clear log',async () => {if (await confirmAction({title: 'Clear this log?', message: 'The log file of tests and module jobs is emptied. A running job is not affected.', confirm: 'Clear log', danger: true})) {await api().Log(w.ID,'job',true);clearJob.current?.();}})}</div>
      </div>}
      {/* The job log stays mounted, so its output is kept while other sections are shown. The Odoo server's output is its tab in Terminal. */}
      <div className="terminalGroup jobOutput" hidden={section !== 'Tests'}>
        <TerminalPanel item={{Key: w.ID + ':job', Kind: 'job', Conversation: ''}} visible={visible && section === 'Tests'}
          history={() => api().Log(w.ID,'job',false)} clearRef={clear => {clearJob.current = clear;}}/>
      </div>
      <div hidden={section !== 'Self review'}><SelfReview w={w} active={visible && section === 'Self review'} start={startReview} ask={askReview}
        send={text => launch('claude','',text)} hasTerminal={!!reviewTerm} serverRunning={!!status?.Running}
        terminal={shown => reviewTerm && <div className="terminalGroup reviewTerminal"><TerminalPanel key={reviewTerm.Key} item={reviewTerm} visible={shown} focused={shown} focusTick={focusTick}/></div>}/></div>
      <div hidden={section !== 'PR comments'}><PullRequestComments w={w} active={visible && section === 'PR comments'} hasToken={hasToken} openSettings={openSettings} send={text => launch('claude','',text)}/></div>
      <div hidden={section !== 'Runbot'}><Runbot w={w} active={visible && section === 'Runbot'} updated={changed} badge={text => updateBadge('runbot',text)} send={text => launch('claude','',text)}/></div>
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
  const [modal,setModal] = useState<'create' | 'templates' | 'update' | 'disk'>();
  // The command palette, with the commands gathered when it opens, and those of the workspace shown.
  const [palette,setPalette] = useState<Command[]>();
  const workspaceCommands = useRef<{ id: string; list: Command[] }>(undefined);
  const { update, check: checkUpdate } = useUpdate();
  const searchBox = useRef<HTMLInputElement>(null);
  const sidebar = useSidebar();
  // Shows the sidebar if hidden, then puts the cursor in its search box.
  const findWorkspace = () => {
    sidebar.setHidden(false);
    window.setTimeout(() => {searchBox.current?.focus();searchBox.current?.select();});
  };
  // Sidebar drag and drop: the workspace dragged, and where it would land.
  const [dragged,setDragged] = useState<string>();
  const [dropAt,setDropAt] = useState<{ id: string; after: boolean }>();
  const version = useVersion();
  const [settingsOpen,showSettings] = useState(false);
  const [skillsOpen,showSkills] = useState(false);
  // Settings being edited, shown live until saved or discarded; the background picture and its version.
  const [preview,setPreview] = useState<State['Settings']>();
  const [pictureVersion,setPictureVersion] = useState(0);
  const picture = usePicture(pictureVersion);
  const [seed,setSeed] = useState<Partial<Workspace>>();
  const [terms,setTerms] = useState<Record<string,Term[]>>({});
  const [badges,setBadges] = useState<Record<string,Record<string,string>>>({});
  const [problem,error] = useState('');
  const [progress,setProgress] = useState('');
  const [search,setSearch] = useState('');
  const [deleting,setDeleting] = useState<Workspace>();
  const [removing,setRemoving] = useState(false);
  const [unsaved,setUnsaved] = useState('');
  const [templateName,setTemplateName] = useState('');
  const [templateJSON,setTemplateJSON] = useState('');
  const [systemDark,setSystemDark] = useState(() => window.matchMedia?.('(prefers-color-scheme: dark)').matches ?? true);
  const refresh = async () => {setState(await api().Snapshot());};
  const [diffs,setDiffs] = useState<Record<string, DiffSummary>>({});
  const loadDiff = (id: string) => void api().DiffStats(id).then(d => {
    setDiffs(old => ({...old,[id]:d}));
    if (d.BranchChanged) void refresh().catch(() => {}); // a branch created or switched to in a terminal
  }).catch(() => {});
  const readyIDs = (state?.Workspaces ?? []).filter(w => w.Status === 'ready' && !w.Archived).map(w => w.ID).join(',');
  useEffect(() => {
    if (!readyIDs) return;
    const all = () => readyIDs.split(',').forEach(loadDiff);
    all();
    const timer = window.setInterval(all, 30000);
    // The background fetch moved the base branches: "behind base" counts change.
    const off = window.runtime ? listen('fetched', all) : () => {};
    return () => {window.clearInterval(timer);off();};
  }, [readyIDs]);
  const forwardPorts = useForwardPorts(!!state?.Settings.GitHubToken);
  const openPorts = forwardPorts.filter(p => !state?.Workspaces.some(w => w.PR === p.URL));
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
    // Claude switched conversation inside its terminal (/resume, /clear): show and list the new one.
    const unconversation = listen<Term>('conversation', info => {
      setTerms(old => Object.fromEntries(Object.entries(old).map(([id, list]) => [id, list.map(t => t.Key === info.Key ? {...t, Conversation: info.Conversation} : t)])));
      void api().Snapshot().then(setState).catch(() => {});
    });
    void attempt(async () => {
      const snapshot = await api().Snapshot();
      setState(snapshot);
      setActive((snapshot.Workspaces.find(w => w.Open && !w.Archived && w.ID === snapshot.Active) ?? snapshot.Workspaces.find(w => w.Open && !w.Archived))?.ID ?? '');
    });
    const key = (e: KeyboardEvent) => {
      if (e.ctrlKey && e.shiftKey && e.code === 'KeyN') {e.preventDefault();setSeed(undefined);setModal('create');}
      if (e.ctrlKey && e.code === 'Comma') {e.preventDefault();showSkills(false);showSettings(true);}
      if (e.ctrlKey && e.shiftKey && !e.altKey && e.code === 'KeyB') {e.preventDefault();sidebar.toggle();}
    };
    window.addEventListener('keydown',key);
    return () => {off();unprogress();unconversation();window.removeEventListener('keydown',key);media?.removeEventListener('change', change);};
  }, []);
  const look = preview ?? state?.Settings;
  const theme = themeOf(look);
  const dark = theme === 'system' ? systemDark : theme === 'dark';
  useEffect(() => {document.documentElement.dataset.theme = dark ? 'dark' : 'light';}, [dark]);
  useAccent(look?.Accent ?? '', dark);
  const textSize = textSizeOf(look);
  useEffect(() => {document.documentElement.style.fontSize = textSize + 'px';}, [textSize]);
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
  // Ctrl+Tab and Ctrl+Shift+Tab: next and previous open workspace. Ctrl+K (outside terminals, where it is
  // bash's kill-line) and Ctrl+Shift+K: find a workspace.
  useEffect(() => {
    const key = (e: KeyboardEvent) => {
      if (!e.ctrlKey || e.altKey || e.metaKey) return;
      if (e.code === 'Tab' && tabs.length) {
        e.preventDefault();
        const index = tabs.findIndex(w => w.ID === active);
        const next = tabs[(index + (e.shiftKey ? -1 : 1) + tabs.length) % tabs.length];
        showSettings(false);
        void attempt(() => tab(next.ID,'open'));
      } else if (e.code === 'KeyP' && (e.shiftKey || !(e.target as Element | null)?.closest?.('.xterm'))) {
        e.preventDefault();
        openPalette();
      } else if (e.code === 'KeyK' && (e.shiftKey || !(e.target as Element | null)?.closest?.('.xterm'))) {
        e.preventDefault();
        findWorkspace();
      }
    };
    window.addEventListener('keydown',key);
    return () => window.removeEventListener('keydown',key);
  });
  const move = async (direction: number) => {
    const index = tabs.findIndex(w => w.ID === active);
    const next = index + direction;
    if (index < 0 || next < 0 || next >= tabs.length) return;
    const ids = tabs.map(w => w.ID);[ids[index],ids[next]] = [ids[next],ids[index]];
    await api().Reorder(ids);await refresh();
  };
  const openCreate = (w?: Partial<Workspace>) => {setSeed(w);setModal('create');};
  const select = (w: Workspace) => {showSettings(false);showSkills(false);void attempt(() => tab(w.ID,'open'));};
  const openSkills = () => {showSettings(false);showSkills(true);};
  const checkForUpdate = () => void attempt(async () => {
    const result = await checkUpdate();
    if (result.Available) setModal('update');
    else {setProgress('You have the latest version (' + result.Current + ')');window.setTimeout(() => setProgress(''), 3000);}
  });
  const openPalette = () => {
    if (!state) return;
    const shown = current && !settingsOpen && !skillsOpen && workspaceCommands.current?.id === current.ID ? workspaceCommands.current.list : [];
    setPalette([
      ...shown,
      ...byPosition(state.Workspaces.filter(w => !w.Archived && w.ID !== current?.ID)).map(w => ({ group: 'Go to', label: w.Name + (w.Task ? ' · ' + w.Task : ''), run: () => select(w) })),
      { group: 'App', label: 'New workspace', keys: 'Ctrl+Shift+N', run: () => openCreate() },
      { group: 'App', label: 'Find a workspace', keys: 'Ctrl+K', run: findWorkspace },
      { group: 'App', label: sidebar.hidden ? 'Show the sidebar' : 'Hide the sidebar', keys: 'Ctrl+Shift+B', run: sidebar.toggle },
      { group: 'App', label: 'Disk usage', run: () => setModal('disk') },
      { group: 'App', label: 'Templates', run: () => setModal('templates') },
      { group: 'App', label: 'Skills', run: openSkills },
      { group: 'App', label: 'Settings', keys: 'Ctrl+,', run: () => {showSkills(false);showSettings(true);} },
      { group: 'App', label: dark ? 'Switch to light theme' : 'Switch to dark theme', run: toggleTheme },
      { group: 'App', label: 'Check for updates', run: checkForUpdate },
      ...(state.Workspaces.some(w => w.Archived) ? byPosition(state.Workspaces.filter(w => w.Archived)).map(w => ({ group: 'Archived', label: w.Name, run: () => select(w) })) : []),
    ]);
  };
  const matches = (state?.Workspaces ?? []).filter(w => (w.Name + ' ' + w.Branch + ' ' + w.Task).toLowerCase().includes(search.toLowerCase()));
  const byPosition = (list: Workspace[]) => list.slice().sort((a,b) => Number(b.Pinned)-Number(a.Pinned) || a.Position-b.Position);
  const groups: [string, Workspace[]][] = [
    ['Needs attention', byPosition(matches.filter(w => w.Status !== 'ready' && !w.Archived))],
    ['Open', tabs.filter(w => w.Status === 'ready' && matches.includes(w))],
    ['Other workspaces', byPosition(matches.filter(w => w.Status === 'ready' && !w.Open && !w.Archived))],
    ['Archived', byPosition(matches.filter(w => w.Archived))],
  ];
  // A workspace dropped in its own group takes the place shown, and the group's order is saved.
  const drop = (list: Workspace[], target: string, after: boolean) => {
    const moving = dragged;
    setDragged(undefined);setDropAt(undefined);
    if (!moving || moving === target || !list.some(w => w.ID === moving)) return;
    const ids = list.map(w => w.ID).filter(id => id !== moving);
    ids.splice(ids.indexOf(target) + (after ? 1 : 0), 0, moving);
    void attempt(async () => {await api().Reorder(ids);await refresh();});
  };
  const workspaceMenu = (w: Workspace): MenuItem[] => [
    { label: 'Rename…', run: () => void attempt(async () => {const name = await ask({title: 'Rename workspace', input: true, value: w.Name, placeholder: 'Workspace name', confirm: 'Rename'});if (name && name !== w.Name) await tab(w.ID,'rename',name);}) },
    { label: w.Pinned ? 'Unpin' : 'Pin to top', icon: 'pin', run: () => void attempt(() => tab(w.ID,'pin')) },
    { label: 'Move up', run: () => void attempt(() => move(-1)) },
    { label: 'Move down', run: () => void attempt(() => move(1)) },
    { label: 'Duplicate configuration', run: () => openCreate({...w,Name:w.Name+' copy',Branch:'',PR:''}) },
    { label: 'Save as template…', run: () => {setTemplateName(w.Name);setModal('templates');} },
    'separator',
    { label: 'Close', run: () => void attempt(() => tab(w.ID,'close')) },
    { label: 'Archive', run: () => void attempt(() => tab(w.ID,'archive')) },
    { label: 'Remove workspace…', danger: true, run: () => {setDeleting(w);setUnsaved('');} },
  ];
  return <div className={'app' + (hasBackdrop(look, picture) ? ' hasBackdrop' : '') + (sidebar.hidden ? ' sidebarHidden' : '')} style={sidebar.style}>
    {look && <Backdrop settings={look} picture={picture}/>}
    {sidebar.hidden && <button className="iconButton showSidebar" aria-label="Show the sidebar" title="Show the sidebar (Ctrl+Shift+B)" onClick={() => sidebar.setHidden(false)}><Icon name="sidebar"/></button>}
    <aside className="sidebar" hidden={sidebar.hidden}>
      <div className="brand"><Mark/><div className="grow"><strong>Workspaces</strong><small>Odoo Workspace Manager{version && <> · <button className="linkButton" title="Check for updates" onClick={checkForUpdate}>{version}</button></>}</small></div>
        <button className="iconButton small hideSidebar" aria-label="Hide the sidebar" title="Hide the sidebar (Ctrl+Shift+B)" onClick={() => sidebar.setHidden(true)}><Icon name="sidebar" size={16}/></button></div>
      <div className="row searchRow">
        <label className="search"><Icon name="search"/><input ref={searchBox} aria-label="Search workspaces" placeholder="Find a workspace (Ctrl+K)" value={search} onChange={e => setSearch(e.target.value)}
          onKeyDown={e => {
            // Enter opens the first workspace found; Escape clears the search.
            const first = groups.flatMap(([,list]) => list)[0];
            if (e.key === 'Enter' && first) {select(first);setSearch('');e.currentTarget.blur();}
            if (e.key === 'Escape') {setSearch('');e.currentTarget.blur();}
          }}/></label>
        <button className="primary square" disabled={!state} aria-label="New workspace" title="New workspace (Ctrl+Shift+N)" onClick={() => openCreate()}><Icon name="plus"/></button>
      </div>
      <nav className="workspaceList" aria-label="Workspaces">
        <ForwardPorts ports={openPorts} open={p => openCreate(forwardPortSeed(p))}/>
        {groups.filter(([,list]) => list.length).map(([title,list]) => <section key={title}>
          <h3 className="row spread"><span>{title}</span><span>{list.length}</span></h3>
          {list.map(w => {
            const h = health(w,badges[w.ID]);
            const sameGroup = !!dragged && list.some(x => x.ID === dragged);
            return <div className={'item' + (w.ID === current?.ID && !settingsOpen && !skillsOpen ? ' on' : '') + (dragged === w.ID ? ' dragging' : '')
              + (dropAt?.id === w.ID && sameGroup && dragged !== w.ID ? (dropAt.after ? ' dropAfter' : ' dropBefore') : '')} key={w.ID}
              draggable title="Drag to reorder"
              onDragStart={e => {setDragged(w.ID);e.dataTransfer.effectAllowed = 'move';e.dataTransfer.setData('text/plain', w.Name);}}
              onDragEnd={() => {setDragged(undefined);setDropAt(undefined);}}
              onDragOver={e => {
                if (!sameGroup) return;
                e.preventDefault();
                const box = e.currentTarget.getBoundingClientRect();
                const after = e.clientY > box.top + box.height / 2;
                if (dropAt?.id !== w.ID || dropAt.after !== after) setDropAt({id: w.ID, after});
              }}
              onDrop={e => {e.preventDefault();drop(list, w.ID, dropAt?.id === w.ID ? dropAt.after : false);}}>
              <button className="itemMain" onClick={() => select(w)}>
                <span className="itemName">{w.Pinned && <Icon name="pin" size={12}/>}{w.Name}</span>
                <span className="itemMeta"><span className="truncate">{w.Task ? w.Task + ' · ' : ''}{w.Base}{diffs[w.ID]?.Files ? ' · ' : ''}<Diff d={diffs[w.ID]}/></span><span className={'status ' + h}><i/>{healthText[h]}</span></span>
              </button>
              {w.Open && !w.Archived && <button className="iconButton small itemClose" aria-label={'Close ' + w.Name} title="Close" onClick={() => void attempt(() => tab(w.ID,'close'))}><Icon name="close" size={12}/></button>}
            </div>;
          })}
        </section>)}
        {state && !state.Workspaces.length && <p className="muted pad">No workspaces yet.</p>}
        {state && state.Workspaces.length > 0 && !matches.length && <p className="muted pad">Nothing matches “{search}”.</p>}
      </nav>
      <footer className="sidebarFooter">
        <button className={'grow' + (settingsOpen ? ' on' : '')} disabled={!state} onClick={() => {showSkills(false);showSettings(!settingsOpen);}}><Icon name="gear"/>Settings<kbd>Ctrl ,</kbd></button>
        <button className="square" disabled={!state} onClick={openPalette} title="Commands (Ctrl+P)" aria-label="Commands"><Icon name="command"/></button>
        <button className="square" disabled={!state} onClick={() => setModal('templates')} title="Templates" aria-label="Templates"><Icon name="copy"/></button>
        <button className={'square' + (skillsOpen ? ' on' : '')} disabled={!state} onClick={() => skillsOpen ? showSkills(false) : openSkills()} title="Skills" aria-label="Skills"><Icon name="skills"/></button>
        <button className="square" disabled={!state} onClick={() => setModal('disk')} title="Disk usage" aria-label="Disk usage"><Icon name="disk"/></button>
        {update?.Available && <button className="square updateButton" onClick={() => setModal('update')} title={'Update to version ' + update.Latest} aria-label={'Update to version ' + update.Latest}><Icon name="download"/></button>}
        <button className="square" disabled={!state} onClick={toggleTheme} title={dark ? 'Switch to light theme' : 'Switch to dark theme'} aria-label="Toggle theme"><Icon name={dark ? 'moon' : 'sun'}/></button>
      </footer>
      <SidebarResizer width={sidebar.width} resize={sidebar.resize}/>
    </aside>
    <main>
      {problem && <div role="alert" className="banner error"><pre>{problem}</pre><button className="iconButton" aria-label="Dismiss" onClick={() => error('')}><Icon name="close"/></button></div>}
      {state && settingsOpen && <SettingsPage initial={state.Settings} close={() => showSettings(false)} saved={refresh}
        preview={setPreview} picture={picture} pictureSaved={() => setPictureVersion(n => n + 1)}/>}
      {state && skillsOpen && !settingsOpen && <SkillsPage close={() => showSkills(false)}/>}
      <div className="workspaces" hidden={settingsOpen || skillsOpen}>
        {!current && <div className="empty"><Mark/><h1>{state?.Workspaces.length ? 'Pick a workspace' : 'Create your first workspace'}</h1><p>{state?.Workspaces.length ? 'Choose one in the sidebar to pick up where you left off.' : 'Each Odoo task gets its own worktrees, database, ports and terminals.'}</p>
          <button className="primary" disabled={!state} onClick={() => openCreate()}><Icon name="plus"/>New workspace</button></div>}
        {state?.Workspaces.map(w => <WorkspaceView key={w.ID} w={w} visible={w.ID === current?.ID} changed={refresh} register={list => {workspaceCommands.current = {id: w.ID, list};}} menu={workspaceMenu(w)} diff={diffs[w.ID]} diffChanged={() => loadDiff(w.ID)}
          hasToken={!!state?.Settings.GitHubToken} openSettings={() => {showSkills(false);showSettings(true);}}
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
      {state.Templates.map(t => <div className="card templateRow" key={t.ID}><strong className="grow">{t.Name}</strong><button onClick={() => openCreate(t)}>Use</button><button onClick={() => setTemplateJSON(JSON.stringify(t,null,2))}>Edit or export</button><button className="danger" onClick={() => void attempt(async () => {if (await confirmAction({title: 'Remove template ' + t.Name + '?', message: 'Workspaces created from it are not affected.', confirm: 'Remove', danger: true})) {await api().Template(t,true);await refresh();}})}>Remove</button></div>)}
      <div className="row align-end"><Field label="Template name"><input value={templateName} onChange={e => setTemplateName(e.target.value)}/></Field>
        <button disabled={!current || !templateName} onClick={() => void attempt(async () => {await api().Template({...current,ID:'',Name:templateName},false);await refresh();})}>Save current workspace</button></div>
      <Field label="Template JSON"><textarea className="mono" rows={8} value={templateJSON} onChange={e => setTemplateJSON(e.target.value)}/></Field>
      <div className="row wrap"><button onClick={() => void copy(templateJSON)}>Copy JSON</button><button onClick={() => void attempt(async () => {await api().Template(JSON.parse(templateJSON),false);await refresh();})}>Save edited or imported template</button>
        <button onClick={() => void attempt(async () => {await api().Template({...JSON.parse(templateJSON),ID:''},false);await refresh();})}>Save as new template</button></div>
    </div></Dialog>}
    {update?.Available && modal === 'update' && <UpdateDialog update={update} close={() => setModal(undefined)}/>}
    {state && modal === 'disk' && <DiskUsageDialog workspaces={state.Workspaces} open={select} close={() => setModal(undefined)}/>}
    {palette && <Palette commands={palette} close={() => {
      setPalette(undefined);
      // Unless the command focused something (the search box, a dialog field), the terminal shown gets the keyboard back.
      requestAnimationFrame(() => {if (!document.activeElement || document.activeElement === document.body) window.dispatchEvent(new Event('owm:refocus'));});
    }}/>}
    <AskHost/>
    {deleting && <Dialog title={'Remove ' + deleting.Name} close={() => setDeleting(undefined)}><div className="stack">
      <p>Odoo, tests and the terminals of this workspace are stopped, {deleting.DBManaged ? <>its database <code>{deleting.Database}</code> is dropped, </> : null}then its worktrees and its folder are deleted:</p>
      <pre className="output">{deleting.Path}</pre>
      <p className="hint">Kept: the branches{deleting.Branch ? <> (<code>{deleting.Branch}</code>)</> : null}{deleting.DBManaged ? null : <> and the database <code>{deleting.Database}</code>, which this workspace did not create</>}.</p>
      {unsaved && <pre className="error">{unsaved.replace(/^Error: /, '').replace('unsaved work: ', 'Unsaved work will be lost: ').replaceAll('; ', '\n')}</pre>}
      <div className="row end"><button onClick={() => setDeleting(undefined)}>Cancel</button>
        <button className="danger solid" disabled={removing} onClick={() => void (async () => {
          setRemoving(true);
          try {
            await api().Delete(deleting.ID, !!unsaved);
            setDeleting(undefined);
            if (deleting.ID === active) setActive(tabs.find(w => w.ID !== active)?.ID ?? '');
            setTerms(old => { const next = {...old}; delete next[deleting.ID]; return next; });
          } catch (e) {
            // Only uncommitted work asks for a second click; anything else is shown as is.
            if (String(e).includes('unsaved work')) setUnsaved(String(e)); else error(String(e));
          } finally { setRemoving(false); await refresh(); }
        })()}>{removing ? 'Removing…' : unsaved ? 'Remove anyway' : 'Remove workspace'}</button></div>
    </div></Dialog>}
  </div>;
}
createRoot(document.getElementById('root')!).render(<App/>);
