import { useEffect, useRef, useState } from 'react';
import { api, type Usage, type Workspace } from './api';
import { Dialog } from './forms';

export type Command = { label: string; group: string; keys?: string; run: () => void };

/** Commands whose group and label contain every word typed, in order of the list. */
export function filterCommands(commands: Command[], query: string) {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  return commands.filter(c => { const text = (c.group + ' ' + c.label).toLowerCase(); return words.every(w => text.includes(w)); });
}

/** Ctrl+P: type to find a command or a workspace, arrows to choose, Enter to run, Escape to close. */
export function Palette({ commands, close }: { commands: Command[]; close: () => void }) {
  const [query, setQuery] = useState('');
  const [index, setIndex] = useState(0);
  const list = useRef<HTMLUListElement>(null);
  const shown = filterCommands(commands, query);
  const current = Math.min(index, shown.length - 1);
  useEffect(() => { list.current?.querySelector('[aria-selected="true"]')?.scrollIntoView({ block: 'nearest' }); }, [current, query]);
  const pick = (c: Command) => { close(); c.run(); };
  return <div className="overlay paletteOverlay" onMouseDown={e => { if (e.target === e.currentTarget) close(); }}>
    <section className="palette" role="dialog" aria-modal="true" aria-label="Command palette">
      <input autoFocus role="combobox" aria-expanded="true" aria-controls="palette-list" aria-label="Command" placeholder="Type a command or a workspace name"
        value={query} onChange={e => { setQuery(e.target.value); setIndex(0); }}
        onKeyDown={e => {
          if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
            e.preventDefault();
            setIndex(Math.max(0, Math.min(shown.length - 1, current + (e.key === 'ArrowDown' ? 1 : -1))));
          } else if (e.key === 'Enter' && shown[current]) { e.preventDefault(); pick(shown[current]); }
          else if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); close(); }
        }}/>
      <ul id="palette-list" role="listbox" ref={list}>
        {shown.map((c, i) => <li key={c.group + '\n' + c.label} role="option" aria-selected={i === current} className={i === current ? 'on' : ''}
          onMouseMove={() => { if (i !== current) setIndex(i); }} onClick={() => pick(c)}>
          <span className="paletteGroup">{c.group}</span><span className="grow">{c.label}</span>{c.keys && <kbd>{c.keys}</kbd>}
        </li>)}
        {!shown.length && <li className="muted">No command matches “{query}”.</li>}
      </ul>
    </section>
  </div>;
}

export const formatSize = (bytes: number) => bytes < 0 ? '—'
  : bytes >= 1024 ** 3 ? (bytes / 1024 ** 3).toFixed(1) + ' GB'
    : bytes >= 1024 ** 2 ? Math.round(bytes / 1024 ** 2) + ' MB' : Math.round(bytes / 1024) + ' KB';

/** The folder and database size of every workspace, largest first. */
export function DiskUsageDialog({ workspaces, open, close }: { workspaces: Workspace[]; open: (w: Workspace) => void; close: () => void }) {
  const [usage, setUsage] = useState<Usage[]>();
  const [problem, error] = useState('');
  const [round, setRound] = useState(0);
  useEffect(() => {
    let current = true;
    api().DiskUsage().then(result => { if (current) setUsage(result ?? []); }).catch(e => { if (current) error(String(e)); });
    return () => { current = false; };
  }, [round]);
  const rows = (usage ?? []).flatMap(u => {
    const w = workspaces.find(x => x.ID === u.ID);
    return w ? [{ w, ...u, total: u.Folder + Math.max(u.Database, 0) }] : [];
  }).sort((a, b) => b.total - a.total);
  const sum = (pick: (r: typeof rows[number]) => number) => rows.reduce((n, r) => n + Math.max(pick(r), 0), 0);
  return <Dialog title="Disk usage" close={close} wide><div className="stack">
    <p className="hint">A folder holds the worktrees, the filestore and the logs of its workspace. Worktrees share Git objects with your main clones, which are not counted.</p>
    {problem && <pre className="error">{problem}</pre>}
    {!usage && !problem && <p className="muted" role="status">Measuring folders and databases…</p>}
    {usage && <div className="scroll"><table className="usage">
      <thead><tr><th>Workspace</th><th>Folder</th><th>Database</th><th>Total</th></tr></thead>
      <tbody>
        <tr className="usageTotal"><td>All {rows.length} workspaces</td><td>{formatSize(sum(r => r.Folder))}</td><td>{formatSize(sum(r => r.Database))}</td><td>{formatSize(sum(r => r.total))}</td></tr>
        {rows.map(r => <tr key={r.ID}>
          <td><button className="linkButton" onClick={() => { close(); open(r.w); }}>{r.w.Name}</button>{r.w.Archived && <span className="muted"> · archived</span>}</td>
          <td>{formatSize(r.Folder)}</td><td title={r.Database < 0 ? 'No database, or it could not be measured' : r.w.Database}>{formatSize(r.Database)}</td><td><strong>{formatSize(r.total)}</strong></td>
        </tr>)}
      </tbody>
    </table></div>}
    <footer className="row end"><button disabled={!usage && !problem} onClick={() => { setUsage(undefined); error(''); setRound(n => n + 1); }}>Measure again</button><button className="primary" onClick={close}>Close</button></footer>
  </div></Dialog>;
}
