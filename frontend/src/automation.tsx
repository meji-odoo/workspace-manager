import { useEffect, useState } from 'react';
import { api, listen, type BaseUpdate, type FetchStatus, type ForwardPort, type Workspace } from './api';

const useAction = () => {
  const [pending, busy] = useState('');
  const [problem, error] = useState('');
  const act = async (label: string, fn: () => Promise<unknown>) => {
    error(''); busy(label);
    try { await fn(); } catch (e) { error(String(e)); } finally { busy(''); }
  };
  return { pending, problem, act };
};

export const testTagsOf = (modules: string[]) => modules.map(m => '/' + m).join(',');

// The modules the workspace changes, to test them, upgrade them, or update them as Odoo restarts.
export function ChangedModules({ w, active, running, test, upgrade, restart }: {
  w: Workspace; active: boolean; running: boolean;
  test: (tags: string) => void; upgrade: (modules: string) => void; restart: (modules: string) => Promise<void>;
}) {
  const [modules, setModules] = useState<string[]>();
  const { pending, problem, act } = useAction();
  const load = () => act('Detecting', async () => setModules((await api().ChangedModules(w.ID)) ?? []));
  useEffect(() => { if (active) void load(); }, [active, w.ID]);
  const list = modules?.join(',') ?? '';
  return <section className="card panel changedModules"><h3>Changed modules</h3>
    <p className="hint">Modules with changes in this workspace: commits of the branch, uncommitted changes and new files, in Community and Enterprise.</p>
    {modules && (modules.length
      ? <div className="row wrap moduleChips">{modules.map(m => <code key={m}>{m}</code>)}</div>
      : <p className="muted">No module changed yet.</p>)}
    {problem && <pre className="error">{problem}</pre>}
    <div className="row wrap">
      <button onClick={() => void load()} disabled={!!pending}>{pending === 'Detecting' ? 'Detecting…' : 'Detect again'}</button>
      <button disabled={!list || !!pending} onClick={() => test(testTagsOf(modules ?? []))} title={'Test tags ' + testTagsOf(modules ?? [])}>Use as test tags</button>
      <button disabled={!list || !!pending} onClick={() => upgrade(list)}>Use as modules</button>
      <button disabled={!list || !!pending} onClick={() => void act('Restarting', () => restart(list))}>{running ? 'Restart Odoo updating them' : 'Start Odoo updating them'}</button>
    </div>
  </section>;
}

export const conflictPrompt = (w: Workspace, update: BaseUpdate) => {
  const repo = w.Repos.find(r => r.Name === update.Conflict);
  return `Updating this workspace from its base branch stopped on a rebase conflict in ${update.Conflict}${repo ? ` (${repo.Path})` : ''}.\n` +
    `Conflicting files:\n${(update.Files ?? []).map(f => '- ' + f).join('\n')}\n\n` +
    'Resolve each conflict, keeping the upstream changes and the intent of my commits. Then stage the files and run ' +
    '`GIT_EDITOR=true git rebase --continue`, and repeat until the rebase is done. Do not push. Tell me what you chose in each file.';
};

// Fetches the base branches and rebases the workspace on them; restarts Odoo updating the modules that changed.
export function UpdateFromBase({ w, running, restart, send, changed }: {
  w: Workspace; running: boolean; restart: (modules: string) => Promise<void>; send: (prompt: string) => Promise<unknown>; changed: () => void;
}) {
  const [result, setResult] = useState<BaseUpdate>();
  const [restarted, setRestarted] = useState('');
  const { pending, problem, act } = useAction();
  const modules = (result?.Modules ?? []).join(',');
  const update = () => act('Updating', async () => {
    setResult(undefined); setRestarted('');
    const next = await api().UpdateFromBase(w.ID);
    setResult(next); changed();
    const list = (next.Modules ?? []).join(',');
    if (!next.Conflict && list && running) {
      await restart(list);
      setRestarted(list);
    }
  });
  return <section className="card panel"><h3>Update from base</h3>
    <p className="hint">Fetches the base branches, then rebases your branch on them (a base branch or a base commit moves forward). A conflict stops the update and leaves the rebase to resolve or abort. If Odoo is running, it restarts updating the modules the update changed.</p>
    <div className="row wrap"><button className="primary" disabled={!!pending} onClick={() => void update()}>{pending === 'Updating' ? 'Updating…' : 'Update from base'}</button></div>
    {problem && <pre className="error">{problem}</pre>}
    {result?.Report && <pre className="output">{result.Report}</pre>}
    {result?.Conflict && <div className="conflictBox">
      <strong>Conflict in {result.Conflict}</strong>
      <ul>{(result.Files ?? []).map(f => <li key={f}><code>{f}</code></li>)}</ul>
      <div className="row wrap">
        <button className="primary" disabled={!!pending} onClick={() => void act('Asking Claude', () => send(conflictPrompt(w, result)))}>Resolve with Claude</button>
        <button className="danger" disabled={!!pending} onClick={() => void act('Aborting', async () => {await api().AbortRebase(w.ID, result.Conflict); setResult(undefined); changed();})}>Abort rebase</button>
      </div>
    </div>}
    {result && !result.Conflict && modules && (restarted
      ? <p className="hint">Odoo restarted updating {restarted.split(',').length} modules.</p>
      : <div className="row wrap"><span className="hint grow">The update changed {result.Modules!.length} modules: {result.Modules!.join(', ')}.</span>
        <button disabled={!!pending} onClick={() => void act('Restarting', async () => {await restart(modules); setRestarted(modules);})}>{running ? 'Restart Odoo updating them' : 'Start Odoo updating them'}</button></div>)}
  </section>;
}

export const forwardPortPrompt = (p: ForwardPort) =>
  `This workspace is the forward-port ${p.URL} (${p.Title}), onto ${p.Base}. The forward-port bot stopped on a conflict and committed it with its conflict markers` +
  ((p.Files?.length ?? 0) > 0 ? ` in:\n${p.Files!.map(f => '- ' + f).join('\n')}\n\n` : '.\n\n') +
  `Resolve the conflict markers in the last commit, keeping what the original change does in a way that fits ${p.Base}. ` +
  'Amend the commit (keep its message), then tell me what you chose. Do not push.';

// The new-workspace values for a forward-port to resolve.
export const forwardPortSeed = (p: ForwardPort): Partial<Workspace> => ({
  Name: p.Title.replace(/^\[FW\]\s*/, '').slice(0, 80), Base: p.Base, Branch: p.Branch, PR: p.URL, AutoClaude: true, Prompt: forwardPortPrompt(p),
});

const seenKey = 'owm:forward-ports-seen';

// Your forward-ports with a conflict, read from GitHub every 15 minutes; a desktop notification for new ones.
export function useForwardPorts(hasToken: boolean) {
  const [ports, setPorts] = useState<ForwardPort[]>([]);
  useEffect(() => {
    if (!hasToken) { setPorts([]); return; }
    const load = () => void api().ForwardPorts().then(list => {
      const found = list ?? [];
      setPorts(found);
      const seen = new Set<string>(JSON.parse(localStorage.getItem(seenKey) ?? '[]') as string[]);
      for (const p of found.filter(p => !seen.has(p.URL)))
        void api().Notify('Forward-port conflict', `${p.Title} (${p.Base})`).catch(() => {});
      localStorage.setItem(seenKey, JSON.stringify(found.map(p => p.URL)));
    }).catch(() => {});
    load();
    const timer = window.setInterval(load, 15 * 60 * 1000);
    return () => window.clearInterval(timer);
  }, [hasToken]);
  return ports;
}

export function ForwardPorts({ ports, open }: { ports: ForwardPort[]; open: (p: ForwardPort) => void }) {
  if (!ports.length) return null;
  return <section className="forwardPorts">
    <h3 className="row spread"><span>Forward-port conflicts</span><span>{ports.length}</span></h3>
    {ports.map(p => <div className="item" key={p.URL}>
      <button className="itemMain" title="Create a workspace to resolve it" onClick={() => open(p)}>
        <span className="itemName"><span className="truncate">{p.Title}</span></span>
        <span className="itemMeta"><span className="truncate">{p.Repo}#{p.Number} · {p.Base}{p.Files?.length ? ' · ' + p.Files.length + (p.Files.length === 1 ? ' file' : ' files') : ''}</span><span className="status error"><i/>Conflict</span></span>
      </button>
    </div>)}
  </section>;
}

// The last background fetch of the base branches, in Settings.
export function BackgroundFetchStatus() {
  const [status, setStatus] = useState<FetchStatus>();
  const [problem, error] = useState('');
  useEffect(() => {
    if (!window.go || !window.runtime) return; // outside the desktop app
    void api().BackgroundFetchStatus().then(setStatus).catch(() => {});
    return listen<FetchStatus>('fetched', setStatus);
  }, []);
  const now = () => { error(''); setStatus(old => ({...(old ?? {Last: '', Report: '', Error: ''}), Running: true})); void api().FetchAllBases().catch(e => error(String(e))).finally(() => void api().BackgroundFetchStatus().then(setStatus)); };
  const last = status?.Last ? new Date(status.Last).toLocaleString() : '';
  return <div className="fetchStatus">
    <span className="hint">{status?.Running ? 'Fetching…' : last ? 'Last fetch: ' + last + (status?.Error ? ', with errors' : '') : 'No fetch yet since the app started.'}</span>
    <button type="button" disabled={status?.Running} onClick={now}>Fetch now</button>
    {(problem || status?.Error) && <pre className="error">{problem || status?.Error}</pre>}
  </div>;
}
