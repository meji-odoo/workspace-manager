import { useEffect, useState } from 'react';
import { api, type Finding, type SelfReviewResult, type Skill, type Workspace } from './api';

function stored<T>(key: string, fallback: T): T {
  try { const v = localStorage.getItem(key); return v ? JSON.parse(v) as T : fallback; } catch { return fallback; }
}
function store(key: string, value: unknown) { try { localStorage.setItem(key, JSON.stringify(value)); } catch { /* storage unavailable */ } }

export const fixRequest = (f: Finding) => [
  'Fix this finding of the self review, and nothing else:',
  `${f.Repo}/${f.File}${f.Line ? ':' + f.Line : ''} (${f.Severity}) ${f.Title}`,
  f.Detail, f.Suggestion ? 'Suggested fix: ' + f.Suggestion : '',
].filter(Boolean).join('\n');

/**
 * Self review: Claude checks this workspace's changes with the chosen skills and writes findings, without
 * changing code. Each finding can be sent back to Claude to fix, or skipped.
 */
/** start runs the review in a new Claude conversation (false when the person cancels); send asks the open one for a fix. */
export function SelfReview({ w, active, start, send, showClaude }: { w: Workspace; active: boolean; start: (prompt: () => Promise<string>) => Promise<boolean>; send: (text: string) => Promise<void>; showClaude: () => void }) {
  const [skills, setSkills] = useState<Skill[]>();
  const [chosen, setChosen] = useState<string[]>(() => stored<string[]>('selfReviewSkills', []));
  const [result, setResult] = useState<SelfReviewResult>();
  const [running, setRunning] = useState(false);
  const [skipped, setSkipped] = useState<string[]>(() => stored<string[]>('skipped:' + w.ID, []));
  const [showSkipped, setShowSkipped] = useState(false);
  const [problem, setProblem] = useState('');
  useEffect(() => {
    if (!active || skills) return;
    void api().Skills().then(list => setSkills(list ?? [])).catch(e => setProblem(String(e)));
  }, [active, skills]);
  // Until a choice is saved, the skills whose name ends with "review" are chosen.
  const names = chosen.length ? chosen.filter(n => skills?.some(s => s.Name === n)) : (skills ?? []).filter(s => s.Name.endsWith('review')).map(s => s.Name);
  // The findings file is read when the tab is shown, then every few seconds while Claude writes it.
  useEffect(() => {
    if (!active) return;
    let current = true;
    const load = () => void api().SelfReview(w.ID).then(r => {
      if (!current) return;
      setResult(r);
      if (r.Ready) setRunning(false);
    }).catch(() => {});
    load();
    const timer = running ? window.setInterval(load, 4000) : undefined;
    return () => { current = false; window.clearInterval(timer); };
  }, [active, running, w.ID]);
  const toggle = (name: string) => { const next = names.includes(name) ? names.filter(n => n !== name) : [...names, name]; setChosen(next); store('selfReviewSkills', next); };
  const skip = (id: string, on: boolean) => { const next = on ? [...skipped, id] : skipped.filter(s => s !== id); setSkipped(next); store('skipped:' + w.ID, next); };
  const run = async () => {
    setProblem('');
    try {
      const started = await start(async () => {
        const prompt = await api().StartSelfReview(w.ID, names);
        setResult(undefined); setSkipped([]); store('skipped:' + w.ID, []);
        setRunning(true);
        return prompt;
      });
      if (!started) setRunning(false);
    } catch (e) { setProblem(String(e)); setRunning(false); }
  };
  const findings = result?.Findings ?? [];
  const open = findings.filter(f => !skipped.includes(f.ID));
  const shown = showSkipped ? findings : open;
  return <div className="stack">
    <section className="card panel"><h3>Run a self review</h3>
      <p className="hint">Claude reviews the changes of this branch in every repository with the skills you choose, and writes its findings here. It changes no code.</p>
      <div className="skillChoices">{skills === undefined ? <span className="muted">Looking for skills…</span>
        : skills.length === 0 ? <span className="muted">No skills found. Add one on the Skills page.</span>
          : skills.map(s => <label key={s.Path} className="checkRow" title={s.Description}><input type="checkbox" checked={names.includes(s.Name)} onChange={() => toggle(s.Name)}/>{s.Name}</label>)}</div>
      <div className="row"><button className="primary" disabled={!names.length || running} onClick={() => void run()}>{running ? 'Reviewing…' : 'Run self review'}</button>
        {running && <><span className="muted">Claude is reviewing in the Claude tab.</span><button className="ghost" onClick={showClaude}>Show Claude</button></>}</div>
      {problem && <pre className="error">{problem}</pre>}
    </section>
    {result?.Ready && <section className="stack">
      <div className="row spread"><h3>{open.length ? `${open.length} finding${open.length === 1 ? '' : 's'} to look at` : 'Nothing left to look at'}</h3>
        <span className="row">{skipped.length > 0 && <button className="ghost" onClick={() => setShowSkipped(!showSkipped)}>{showSkipped ? 'Hide skipped' : `Show ${skipped.length} skipped`}</button>}
          <span className="hint">Written {new Date(result.Updated).toLocaleTimeString()}</span></span></div>
      {findings.length === 0 && <p className="muted">Claude found nothing to report.</p>}
      {shown.map(f => <article key={f.ID} className={'card finding ' + f.Severity + (skipped.includes(f.ID) ? ' skipped' : '')}>
        <header className="row spread"><strong>{f.Title}</strong><span className={'severity ' + f.Severity}>{f.Severity}</span></header>
        <span className="mono hint">{f.Repo}/{f.File}{f.Line ? ':' + f.Line : ''}</span>
        {f.Detail && <p>{f.Detail}</p>}
        {f.Suggestion && <p className="muted">Suggested fix: {f.Suggestion}</p>}
        <div className="row">{skipped.includes(f.ID)
          ? <button onClick={() => skip(f.ID, false)}>Restore</button>
          : <><button className="primary" onClick={() => void send(fixRequest(f)).catch(e => setProblem(String(e)))}>Ask Claude to fix</button><button onClick={() => skip(f.ID, true)}>Skip</button></>}</div>
      </article>)}
    </section>}
  </div>;
}
