import { useEffect, useState } from 'react';
import { api, type PRComment, type PRComments, type PRThread, type Workspace } from './api';

const openLink = (url: string) => window.runtime.BrowserOpenURL(url);
const quote = (c: PRComment) => `${c.Author}${c.State && c.State !== 'COMMENTED' ? ' (' + c.State.toLowerCase().replace('_', ' ') + ')' : ''}:\n${c.Body.trim()}`;
// The last lines of the diff hunk: the commented line and a little context.
const hunkTail = (hunk: string) => hunk.split('\n').slice(-6).join('\n');

/** The message asking the workspace's Claude to address one review thread. */
export const threadRequest = (pr: PRComments, t: PRThread) => [
  `Address this review comment on ${pr.URL}, in ${pr.Repo.split('/')[1]}/${t.Path}${t.Line ? ':' + t.Line : ''}${t.Outdated ? ' (written on an older version of the code)' : ''}.`,
  'Change the code as the reviewer asks; if you disagree or it is unclear, say why instead of changing it. Do not commit, push or reply on GitHub.',
  '', ...(t.Comments ?? []).map(quote),
  ...(t.DiffHunk ? ['', 'Where it was written:', '```diff', hunkTail(t.DiffHunk), '```'] : []),
].join('\n');

/** The message asking the workspace's Claude to address a comment of the conversation or a review summary. */
export const commentRequest = (pr: PRComments, c: PRComment) => [
  `Address this review comment on ${pr.URL}.`,
  'Change the code as the reviewer asks; if you disagree or it is unclear, say why instead of changing it. Do not commit, push or reply on GitHub.',
  '', quote(c),
].join('\n');

/** The message asking Claude to address every open thread of a pull request, one after the other. */
export const allRequest = (pr: PRComments, threads: PRThread[]) => [
  `Address these ${threads.length} open review comments on ${pr.URL}, one after the other.`,
  'Change the code as each reviewer asks; if you disagree or one is unclear, say why instead of changing it. Do not commit, push or reply on GitHub. Finish with a short list: what you changed for each comment.',
  ...threads.map((t, i) => [`\n${i + 1}. ${pr.Repo.split('/')[1]}/${t.Path}${t.Line ? ':' + t.Line : ''}${t.Outdated ? ' (outdated)' : ''}`, ...(t.Comments ?? []).map(quote)].join('\n')),
].join('\n');

function Body({ c }: { c: PRComment }) {
  return <div className="prComment">
    <div className="row"><strong>{c.Author}</strong>{c.State && c.State !== 'COMMENTED' && <span className="severity">{c.State.toLowerCase().replace('_', ' ')}</span>}
      <span className="hint grow">{c.Created ? new Date(c.Created).toLocaleString() : ''}</span>
      {c.URL && <button className="ghost" onClick={() => openLink(c.URL)}>On GitHub</button>}</div>
    <p className="prBody">{c.Body}</p>
  </div>;
}

/**
 * What reviewers wrote on this workspace's pull requests, read from GitHub with the token of Settings.
 * Each comment, or every open one, can be handed to the workspace's Claude to implement.
 */
export function PullRequestComments({ w, active, hasToken, send, openSettings }: {
  w: Workspace; active: boolean; hasToken: boolean; send: (text: string) => Promise<void>; openSettings: () => void;
}) {
  const [pulls, setPulls] = useState<PRComments[]>();
  const [loading, setLoading] = useState(false);
  const [problem, setProblem] = useState('');
  const [resolved, setResolved] = useState(false);
  const load = async () => {
    setLoading(true); setProblem('');
    try { setPulls(await api().PullRequestComments(w.ID) ?? []); }
    catch (e) { setProblem(String(e)); }
    finally { setLoading(false); }
  };
  // Read once when the section is first shown; Refresh reads again.
  useEffect(() => { if (active && hasToken && pulls === undefined && !loading && !problem) void load(); });
  const ask = (text: string) => void send(text).catch(e => setProblem(String(e)));
  if (!hasToken) return <div className="card emptyCard">
    <p>Set a GitHub token to read the review comments of this workspace's pull requests.</p>
    <div><button className="primary" onClick={openSettings}>Open Settings</button></div>
  </div>;
  return <div className="stack">
    <div className="row">
      <button disabled={loading} onClick={() => void load()}>{loading ? 'Reading GitHub…' : 'Refresh'}</button>
      <label className="checkRow"><input type="checkbox" checked={resolved} onChange={e => setResolved(e.target.checked)}/>Show resolved threads</label>
      <span className="hint grow">The pull requests of this workspace's branches, and the one it was created from. Bot messages are left out.</span>
    </div>
    {problem && <pre className="error">{problem}</pre>}
    {pulls?.length === 0 && <p className="muted">No pull request found.</p>}
    {pulls?.map(pr => {
      const threads = pr.Threads ?? [];
      const open = threads.filter(t => !t.Resolved);
      const shown = resolved ? threads : open;
      const comments = pr.Comments ?? [];
      return <section className="stack" key={pr.URL}>
        <div className="row spread">
          <h3><button className="linkButton" onClick={() => openLink(pr.URL)}>{pr.Repo}#{pr.Number}</button> {pr.Title} <span className="severity">{pr.State.toLowerCase()}</span></h3>
          {open.length > 0 && <button className="primary" onClick={() => ask(allRequest(pr, open))}>Ask Claude to address all {open.length} open</button>}
        </div>
        <p className="hint">{open.length} open thread{open.length === 1 ? '' : 's'}, {threads.length - open.length} resolved, {comments.length} other comment{comments.length === 1 ? '' : 's'}.</p>
        {shown.map((t, i) => <article key={i} className={'card finding prThread' + (t.Resolved ? ' skipped' : '')}>
          <header className="row spread"><span className="mono">{t.Path}{t.Line ? ':' + t.Line : ''}</span>
            <span className="row">{t.Outdated && <span className="severity">outdated</span>}{t.Resolved && <span className="severity">resolved</span>}</span></header>
          {t.DiffHunk && <pre className="prHunk">{hunkTail(t.DiffHunk)}</pre>}
          {(t.Comments ?? []).map((c, j) => <Body key={j} c={c}/>)}
          <div className="row"><button className="primary" onClick={() => ask(threadRequest(pr, t))}>Ask Claude to implement</button></div>
        </article>)}
        {comments.length > 0 && <details className="card panel"><summary>Conversation and review summaries ({comments.length})</summary>
          {comments.map((c, i) => <div key={i} className="stack"><Body c={c}/><div><button onClick={() => ask(commentRequest(pr, c))}>Ask Claude to implement</button></div></div>)}
        </details>}
      </section>;
    })}
  </div>;
}
