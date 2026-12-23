import { useCallback, useEffect, useRef, useState } from 'react';
import { api, restartApp, type Update } from './api';
import { Dialog } from './forms';
import { Icon } from './icons';

const checkEvery = 60 * 60 * 1000;
const checkOnFocusAfter = 10 * 60 * 1000;

/** The version of this build, shown in the sidebar. */
export function useVersion() {
  const [version, setVersion] = useState('');
  useEffect(() => { if (window.go) void api().Version().then(setVersion).catch(() => {}); }, []);
  return version === 'dev' ? 'development build' : version && 'v' + version;
}

/**
 * The latest release, checked when the app starts, every hour, and when the window comes to the front
 * (at most every ten minutes); undefined until known or when offline. check() asks now.
 */
export function useUpdate() {
  const [update, setUpdate] = useState<Update>();
  const last = useRef(0);
  const check = useCallback(async () => {
    last.current = Date.now();
    const result = await api().CheckUpdate();
    setUpdate(result);
    return result;
  }, []);
  useEffect(() => {
    if (!window.go) return;
    const quiet = () => void check().catch(() => {});
    const focus = () => { if (Date.now() - last.current > checkOnFocusAfter) quiet(); };
    quiet();
    const timer = window.setInterval(quiet, checkEvery);
    window.addEventListener('focus', focus);
    return () => { window.clearInterval(timer); window.removeEventListener('focus', focus); };
  }, [check]);
  return { update, check };
}

export function UpdateDialog({ update, close }: { update: Update; close: () => void }) {
  const [installing, setInstalling] = useState(false);
  const [installed, setInstalled] = useState('');
  const [problem, setProblem] = useState('');
  const install = async () => {
    setProblem(''); setInstalling(true);
    try { setInstalled(await api().InstallUpdate()); }
    catch (e) { setProblem(String(e).replace(/^Error: /, '')); }
    finally { setInstalling(false); }
  };
  const openPage = () => window.runtime.BrowserOpenURL(update.URL);
  return <Dialog title={installed ? 'Update installed' : 'Version ' + update.Latest + ' is available'} close={() => { if (!installing) close(); }} wide>
    <div className="stack">
      {installed ? <>
        <p>Version {installed} is installed. Restart the app to use it.</p>
        <p className="hint">Restarting stops the Odoo servers, tests and terminals of every workspace, as closing the app does.</p>
        <div className="row end"><button onClick={close}>Later</button><button className="primary" onClick={() => void restartApp()}>Restart now</button></div>
      </> : <>
        <p>You have version {update.Current}.{update.Published ? ' Released on ' + new Date(update.Published).toLocaleDateString() + '.' : ''}</p>
        {update.Notes && <pre className="output updateNotes">{update.Notes}</pre>}
        {!update.Installable && <p className="hint">This copy is not the installed package (a development build, for example), so download the package from the release page instead.</p>}
        {problem && <pre className="error">{problem}</pre>}
        <div className="row end">
          <button onClick={openPage}><Icon name="external"/>Release page</button>
          {update.Installable && <button className="primary" disabled={installing} onClick={() => void install()}><Icon name="download"/>{installing ? 'Installing…' : 'Download and install'}</button>}
        </div>
      </>}
    </div>
  </Dialog>;
}
