import { useEffect, useState, type ReactNode } from 'react';
import { api, type Finding, type Proof, type SelfReviewResult, type Skill, type Workspace } from './api';
import { Segmented, ask } from './forms';
import { Icon } from './icons';
import { MediaViewer, type Media } from './viewer';

function stored<T>(key: string, fallback: T): T {
  try { const v = localStorage.getItem(key); return v ? JSON.parse(v) as T : fallback; } catch { return fallback; }
}
function store(key: string, value: unknown) { try { localStorage.setItem(key, JSON.stringify(value)); } catch { /* storage unavailable */ } }

export const fixRequest = (f: Finding) => [
  'Fix this finding of the self review, and nothing else:',
  `${f.Repo}/${f.File}${f.Line ? ':' + f.Line : ''} (${f.Severity}) ${f.Title}`,
  f.Detail, f.Suggestion ? 'Suggested fix: ' + f.Suggestion : '',
].filter(Boolean).join('\n');

/** The address where the window shows a picture or video of a workspace's self review. */
export const reviewFile = (id: string, name: string) => '/review-file/' + encodeURIComponent(id) + '/' + encodeURIComponent(name);
const isVideo = (name: string) => /\.(webm|mp4)$/i.test(name);

// Videos are played from the app's local media server (see MediaAddress); pictures from the window's own address.
let mediaAddress: Promise<string> | undefined;
const videoAddress = () => mediaAddress ??= Promise.resolve().then(() => api().MediaAddress()).catch(() => '');

function ProofView({ w, proof }: { w: Workspace; proof: Proof }) {
  const files = proof.Files ?? [];
  const [base, setBase] = useState('');
  const [open, setOpen] = useState<number>();
  const hasVideo = files.some(isVideo);
  useEffect(() => { if (hasVideo) void videoAddress().then(setBase); }, [hasVideo]);
  const items: Media[] = files.map(name => ({ name, video: isVideo(name), src: (isVideo(name) ? base : '') + reviewFile(w.ID, name) }));
  return <div className="proof">
    <p><strong className={'proofResult ' + proof.Result.replace(/ /g, '-').toLowerCase()}>{proof.Result}</strong> <span className="hint">{new Date(proof.Updated).toLocaleTimeString()}</span>{proof.Note && <><br/>{proof.Note}</>}</p>
    {files.length > 0 && <div className="proofFiles">{items.map((item, i) => <figure key={item.name}>
      <button className="proofThumb" aria-label={'View ' + item.name} title="View" onClick={() => setOpen(i)}>
        {item.video ? <video src={item.src} muted preload="metadata"/> : <img src={item.src} alt={item.name}/>}
        {item.video && <span className="playBadge"><Icon name="play"/></span>}
      </button>
      <figcaption className="row"><span className="mono hint grow">{item.name}</span><button className="ghost" onClick={() => setOpen(i)}>View</button></figcaption>
    </figure>)}</div>}
    {files.length > 0 && <div className="row"><button onClick={() => void api().OpenReviewOutput(w.ID, '')}>Show the folder</button><span className="hint">Drag a file from there into your GitHub comment.</span></div>}
    {open !== undefined && <MediaViewer items={items} start={open} close={() => setOpen(undefined)} openExternal={name => void api().OpenReviewOutput(w.ID, name)}/>}
  </div>;
}

/**
 * Self review: Claude checks this workspace's changes with the chosen skills and writes findings, without
 * changing code. It works in a conversation of its own, shown here under Claude review, so the workspace's
 * conversation keeps going. Each finding can be shown on the running Odoo (a screenshot or a video), sent to
 * the workspace's Claude to fix, or skipped.
 *
 * start runs a review in a new review conversation; ask sends to the open review conversation (or starts
 * one); send asks the workspace's conversation for a fix; terminal shows the review conversation.
 */
export function SelfReview({ w, active, start, ask: askReview, send, terminal, hasTerminal, serverRunning }: {
  w: Workspace; active: boolean; start: (text: string) => Promise<void>; ask: (text: string) => Promise<void>; send: (text: string) => Promise<void>;
  terminal: (visible: boolean) => ReactNode; hasTerminal: boolean; serverRunning: boolean;
}) {
  const [view, setView] = useState<'findings' | 'claude'>('findings');
  const [skills, setSkills] = useState<Skill[]>();
  const [chosen, setChosen] = useState<string[]>(() => stored<string[]>('selfReviewSkills', []));
  const [result, setResult] = useState<SelfReviewResult>();
  const [running, setRunning] = useState(false);
  // Findings Claude is showing on screen: their proof is waited for.
  const [showing, setShowing] = useState<string[]>([]);
  const [skipped, setSkipped] = useState<string[]>(() => stored<string[]>('skipped:' + w.ID, []));
  const [showSkipped, setShowSkipped] = useState(false);
  const [problem, setProblem] = useState('');
  useEffect(() => {
    if (!active || skills) return;
    void api().Skills().then(list => setSkills(list ?? [])).catch(e => setProblem(String(e)));
  }, [active, skills]);
  // Until a choice is saved, the skills whose name ends with "review" are chosen.
  const names = chosen.length ? chosen.filter(n => skills?.some(s => s.Name === n)) : (skills ?? []).filter(s => s.Name.endsWith('review')).map(s => s.Name);
  const waiting = running || showing.length > 0;
  // The findings file is read when the tab is shown, then every few seconds while Claude works.
  useEffect(() => {
    if (!active) return;
    let current = true;
    const load = () => void api().SelfReview(w.ID).then(r => {
      if (!current) return;
      setResult(r);
      if (r.Ready) setRunning(false);
      setShowing(old => old.filter(id => !r.Findings?.some(f => f.ID === id && f.Proof)));
    }).catch(() => {});
    load();
    const timer = waiting ? window.setInterval(load, 4000) : undefined;
    return () => { current = false; window.clearInterval(timer); };
  }, [active, waiting, w.ID]);
  const toggle = (name: string) => { const next = names.includes(name) ? names.filter(n => n !== name) : [...names, name]; setChosen(next); store('selfReviewSkills', next); };
  const skip = (id: string, on: boolean) => { const next = on ? [...skipped, id] : skipped.filter(s => s !== id); setSkipped(next); store('skipped:' + w.ID, next); };
  const run = async () => {
    setProblem('');
    try {
      const prompt = await api().StartSelfReview(w.ID, names);
      setResult(undefined); setSkipped([]); store('skipped:' + w.ID, []); setShowing([]);
      setRunning(true);
      await start(prompt);
      setView('claude');
    } catch (e) { setProblem(String(e)); setRunning(false); }
  };
  const show = async (f: Finding, kind: string) => {
    setProblem('');
    const note = await ask({ title: kind === 'video' ? 'Record a video of this finding' : 'Take a screenshot of this finding', input: true, optional: true, value: '',
      message: 'Claude does the steps on your running Odoo, in a browser, and saves what it sees. It can create records, such as orders, in the database ' + w.Database + '. Anything it should know? (optional)',
      placeholder: 'For example: use the restaurant shop, with a table', confirm: kind === 'video' ? 'Record video' : 'Take screenshot' });
    if (note === null) return;
    try {
      const prompt = await api().ShowFinding(w.ID, f.ID, kind, note);
      setResult(old => old && { ...old, Findings: old.Findings?.map(x => x.ID === f.ID ? { ...x, Proof: null } : x) ?? null });
      setShowing(old => [...old.filter(id => id !== f.ID), f.ID]);
      await askReview(prompt);
    } catch (e) { setProblem(String(e)); setShowing(old => old.filter(id => id !== f.ID)); }
  };
  // One message for every finding not skipped: Claude records them one after the other.
  const showAll = async (list: Finding[]) => {
    setProblem('');
    const note = await ask({ title: `Record videos of ${list.length} findings`, input: true, optional: true, value: '',
      message: 'Claude does the steps of each finding on your running Odoo, one after the other, and records a video of each. It can create records, such as orders, in the database ' + w.Database + '. Each video shows under its finding as soon as it is done. Anything it should know? (optional)',
      placeholder: 'For example: use the restaurant shop, with a table', confirm: 'Record all videos' });
    if (note === null) return;
    const ids = list.map(f => f.ID);
    try {
      const prompt = await api().ShowFindings(w.ID, ids, 'video', note);
      setResult(old => old && { ...old, Findings: old.Findings?.map(x => ids.includes(x.ID) ? { ...x, Proof: null } : x) ?? null });
      setShowing(old => [...old.filter(id => !ids.includes(id)), ...ids]);
      await askReview(prompt);
    } catch (e) { setProblem(String(e)); setShowing(old => old.filter(id => !ids.includes(id))); }
  };
  const findings = result?.Findings ?? [];
  const open = findings.filter(f => !skipped.includes(f.ID));
  const shown = showSkipped ? findings : open;
  return <div className="stack selfReview">
    <div className="row">
      <Segmented label="Self review view" value={view} options={[['findings', 'Findings'], ['claude', 'Claude review']]} change={setView}/>
      {waiting && <span className="hint">{running ? 'Claude is reviewing.' : showing.length > 1 ? `Claude is showing ${showing.length} findings on screen.` : 'Claude is showing a finding on screen.'} It may ask for your approval under Claude review.</span>}
    </div>
    <div hidden={view !== 'claude'} className="stack grow">
      {!hasTerminal && <p className="muted">No review conversation is open. Run a self review to start one; the workspace's own Claude conversation is not used.</p>}
      {terminal(active && view === 'claude')}
    </div>
    <div hidden={view !== 'findings'} className="stack">
    <section className="card panel"><h3>Run a self review</h3>
      <p className="hint">Claude reviews the changes of this branch in every repository with the skills you choose, and writes its findings here. It changes no code, and works in a conversation of its own: the one in the Claude tab keeps going.</p>
      <div className="skillChoices">{skills === undefined ? <span className="muted">Looking for skills…</span>
        : skills.length === 0 ? <span className="muted">No skills found. Add one on the Skills page.</span>
          : skills.map(s => <label key={s.Path} className="checkRow" title={s.Description}><input type="checkbox" checked={names.includes(s.Name)} onChange={() => toggle(s.Name)}/>{s.Name}</label>)}</div>
      <div className="row"><button className="primary" disabled={!names.length || running} onClick={() => void run()}>{running ? 'Reviewing…' : 'Run self review'}</button>
        {running && <button className="ghost" onClick={() => setView('claude')}>Show Claude review</button>}</div>
      {problem && <pre className="error">{problem}</pre>}
    </section>
    {result?.Ready && <section className="stack">
      <div className="row spread"><h3>{open.length ? `${open.length} finding${open.length === 1 ? '' : 's'} to look at` : 'Nothing left to look at'}</h3>
        <span className="row">{open.length > 1 && <button disabled={!serverRunning || open.some(f => showing.includes(f.ID))} title={serverRunning ? 'Claude records a video of each finding not skipped, one after the other' : 'Start Odoo first'}
          onClick={() => void showAll(open)}>{open.some(f => showing.includes(f.ID)) ? 'Claude is recording…' : `Record all videos (${open.length})`}</button>}
          {skipped.length > 0 && <button className="ghost" onClick={() => setShowSkipped(!showSkipped)}>{showSkipped ? 'Hide skipped' : `Show ${skipped.length} skipped`}</button>}
          <span className="hint">Written {new Date(result.Updated).toLocaleTimeString()}</span></span></div>
      {findings.length === 0 && <p className="muted">Claude found nothing to report.</p>}
      {!serverRunning && findings.length > 0 && <p className="hint">Start Odoo to let Claude record a video or take a screenshot of a finding.</p>}
      {shown.map(f => <article key={f.ID} className={'card finding ' + f.Severity + (skipped.includes(f.ID) ? ' skipped' : '')}>
        <header className="row spread"><strong>{f.Title}</strong><span className={'severity ' + f.Severity}>{f.Severity}</span></header>
        <span className="mono hint">{f.Repo}/{f.File}{f.Line ? ':' + f.Line : ''}</span>
        {f.Detail && <p>{f.Detail}</p>}
        {f.Suggestion && <p className="muted">Suggested fix: {f.Suggestion}</p>}
        <div className="row wrap">{skipped.includes(f.ID)
          ? <button onClick={() => skip(f.ID, false)}>Restore</button>
          : <><button className="primary" onClick={() => void send(fixRequest(f)).catch(e => setProblem(String(e)))}>Ask Claude to fix</button>
            <button disabled={!serverRunning || showing.includes(f.ID)} onClick={() => void show(f, 'video')}>{showing.includes(f.ID) ? 'Claude is on it…' : 'Record video'}</button>
            <button disabled={!serverRunning || showing.includes(f.ID)} onClick={() => void show(f, 'image')}>Screenshot</button>
            <button onClick={() => skip(f.ID, true)}>Skip</button></>}</div>
        {f.Proof && <ProofView w={w} proof={f.Proof}/>}
      </article>)}
    </section>}
    </div>
  </div>;
}
