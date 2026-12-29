import { useEffect, useState } from 'react';
import { api, type Skill } from './api';
import { ask, confirmAction } from './forms';
import { Icon } from './icons';

const sourceLabel: Record<Skill['Source'], string> = { personal: 'Yours (~/.claude/skills)', project: 'Project (.claude/skills next to your Odoo clones)', community: 'Community (skills in your Community clone)' };

export const skillTemplate = (name: string) => `---
name: ${name}
description: When Claude should use this skill, in one or two sentences.
---

# ${name}

What to do, step by step.
`;

/** Every skill Claude can use. Yours can be edited and deleted; linked and shipped ones are read-only. */
export function SkillsPage({ close }: { close: () => void }) {
  const [skills, setSkills] = useState<Skill[]>();
  const [chosen, setChosen] = useState<Skill>();
  const [text, setText] = useState('');
  const [saved, setSaved] = useState('');
  const [query, setQuery] = useState('');
  const [problem, setProblem] = useState('');
  const [round, setRound] = useState(0);
  useEffect(() => {
    let current = true;
    void api().Skills().then(list => { if (current) setSkills(list ?? []); }).catch(e => { if (current) setProblem(String(e)); });
    return () => { current = false; };
  }, [round]);
  const open = async (skill: Skill) => {
    if (text !== saved && !await confirmAction({ title: 'Discard your changes?', message: 'The skill you are editing has unsaved changes.', confirm: 'Discard', danger: true })) return;
    setProblem('');
    try { const content = await api().SkillText(skill.Path); setChosen(skill); setText(content); setSaved(content); } catch (e) { setProblem(String(e)); }
  };
  const create = async () => {
    const name = await ask({ title: 'New skill', input: true, placeholder: 'pos-review', confirm: 'Create', message: 'Lowercase letters, digits and dashes. It is created in ~/.claude/skills.' });
    if (!name) return;
    try {
      const skill = await api().SaveSkill(name, skillTemplate(name));
      setRound(n => n + 1);
      setChosen(skill); setText(skillTemplate(name)); setSaved(skillTemplate(name));
    } catch (e) { setProblem(String(e)); }
  };
  const save = async () => {
    if (!chosen) return;
    setProblem('');
    try { await api().SaveSkill(chosen.Path.split('/').at(-2)!, text); setSaved(text); setRound(n => n + 1); } catch (e) { setProblem(String(e)); }
  };
  const remove = async () => {
    if (!chosen || !await confirmAction({ title: 'Delete ' + chosen.Name + '?', message: <>Its folder <code>{chosen.Path.replace(/\/SKILL\.md$/, '')}</code> is deleted with everything in it.</>, confirm: 'Delete skill', danger: true })) return;
    try { await api().DeleteSkill(chosen.Path); setChosen(undefined); setText(''); setSaved(''); setRound(n => n + 1); } catch (e) { setProblem(String(e)); }
  };
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  const shown = (skills ?? []).filter(s => words.every(w => (s.Name + ' ' + s.Description).toLowerCase().includes(w)));
  return <section className="settingsPage skillsPage" aria-labelledby="skills-title">
    <header className="settingsHeader">
      <button type="button" className="ghost" onClick={close}><Icon name="back"/>Back to workspaces</button>
      <h1 id="skills-title">Skills</h1>
      <p>The skills Claude uses in your workspaces. Yours can be edited here; links to a kit and Community skills are changed in their own repository.</p>
    </header>
    {problem && <pre role="alert" className="error">{problem}</pre>}
    <div className="skillsLayout">
      <div className="card skillList">
        <div className="row"><input aria-label="Find a skill" placeholder="Find a skill" value={query} onChange={e => setQuery(e.target.value)}/>
          <button type="button" className="primary" onClick={() => void create()}><Icon name="plus"/>New</button></div>
        {!skills && <p className="muted">Looking for skills…</p>}
        {(['personal', 'project', 'community'] as const).map(source => {
          const group = shown.filter(s => s.Source === source);
          return group.length > 0 && <section key={source}><h3>{sourceLabel[source]}</h3>
            {group.map(s => <button type="button" key={s.Path} className={'skillItem' + (chosen?.Path === s.Path ? ' on' : '')} onClick={() => void open(s)}>
              <strong>{s.Name}</strong>{!s.Editable && <span className="muted"> · {s.Target ? 'linked' : 'read-only'}</span>}
              <span className="hint">{s.Description}</span></button>)}
          </section>;
        })}
        {skills && !shown.length && <p className="muted">{skills.length ? 'Nothing matches.' : 'No skills found.'}</p>}
      </div>
      <div className="card skillEditor">
        {!chosen ? <p className="muted">Choose a skill to read it, or create one with New.</p> : <>
          <header className="row spread"><div><h2>{chosen.Name}</h2><span className="hint mono">{chosen.Target || chosen.Path}</span></div>
            {chosen.Editable && <button type="button" className="danger" onClick={() => void remove()}>Delete</button>}</header>
          <textarea className="mono" aria-label="Skill text" readOnly={!chosen.Editable} value={text} onChange={e => setText(e.target.value)} spellCheck={false}/>
          {chosen.Editable && <footer className="row end"><span className="muted grow">{text !== saved ? 'Unsaved changes.' : 'Saved.'}</span>
            <button type="button" disabled={text === saved} onClick={() => setText(saved)}>Discard</button>
            <button type="button" className="primary" disabled={text === saved} onClick={() => void save()}>Save skill</button></footer>}
        </>}
      </div>
    </div>
  </section>;
}
