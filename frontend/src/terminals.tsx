import { useEffect, useRef, useState } from 'react';
import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import { SearchAddon } from '@xterm/addon-search';
import { WebLinksAddon } from '@xterm/addon-web-links';
import '@xterm/xterm/css/xterm.css';
import { api, listen, type TerminalEvent, type Term } from './api';

const buffers = new Map<string, TerminalEvent[]>();

// One font size for every terminal: two zoom steps above xterm's 14px by default, changed with
// Ctrl+= / Ctrl+- / Ctrl+0 in any terminal and remembered in this browser profile.
const DEFAULT_FONT = 17;
let fontSize = (() => { try { return Number(localStorage.getItem('terminalFontSize')) || DEFAULT_FONT; } catch { return DEFAULT_FONT; } })();
const fontListeners = new Set<(size: number) => void>();
function setFontSize(size: number) {
  fontSize = Math.min(32, Math.max(9, size));
  try { localStorage.setItem('terminalFontSize', String(fontSize)); } catch { /* storage unavailable */ }
  fontListeners.forEach(listener => listener(fontSize));
}
// Several panels may show the same session, for example the Odoo server in Terminal and in Server logs.
const subscribers = new Map<string, Set<(event: TerminalEvent) => void>>();
export function terminalEvents() {
  return listen<TerminalEvent>('terminal', event => {
    const handlers = subscribers.get(event.Key);
    if (handlers?.size) handlers.forEach(handler => handler(event));
    else {
      const queue = buffers.get(event.Key) ?? [];
      if (queue.length >= 128) queue.shift();
      buffers.set(event.Key, [...queue, event]);
    }
  });
}
/** Alt+0 to Alt+9, read from the key's position so it works on any keyboard layout; -1 for other keys. */
export function altDigit(event: KeyboardEvent) {
  if (event.type !== 'keydown' || !event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return -1;
  const match = /^(?:Digit|Numpad)([0-9])$/.exec(event.code);
  return match ? Number(match[1]) : -1;
}
/**
 * Keys the app handles even while a terminal has the keyboard, so they never reach the shell: Alt+digit
 * (terminal tabs), Alt+C/L/G (Claude, Server logs, Git), Ctrl+Tab (workspaces), Ctrl+Shift+K (find a
 * workspace), Ctrl+Shift+T/W (open or close a terminal), Ctrl+Shift+R/S (restart, start or stop Odoo),
 * Ctrl+Shift+N (new workspace) and Ctrl+, (Settings). Ctrl+K alone stays bash's kill-line in terminals.
 */
export function appShortcut(event: KeyboardEvent) {
  if (event.type !== 'keydown' || event.metaKey) return false;
  if (altDigit(event) >= 0) return true;
  if (event.altKey && !event.ctrlKey && !event.shiftKey) return ['KeyC', 'KeyL', 'KeyG'].includes(event.code);
  if (!event.ctrlKey || event.altKey) return false;
  if (event.code === 'Tab' || (event.code === 'Comma' && !event.shiftKey)) return true;
  return event.shiftKey && ['KeyK', 'KeyP', 'KeyT', 'KeyW', 'KeyR', 'KeyS', 'KeyN'].includes(event.code);
}
/**
 * history: earlier output (for the Odoo server, its log file) written before live output.
 * clearRef: receives a function that wipes the screen.
 * focused: the terminal takes the keyboard whenever this becomes true, or focusTick changes while it is,
 * so typing needs no click first.
 * activity: called with 'output' when the terminal prints while hidden, and 'exited' when its program ends.
 */
export function TerminalPanel({ item, visible, focused = false, focusTick = 0, history, clearRef, activity, search: showSearch = true }: {
  item: Term; visible: boolean; focused?: boolean; focusTick?: number; history?: () => Promise<string>; clearRef?: (clear: () => void) => void;
  activity?: (kind: 'output' | 'exited') => void; search?: boolean;
}) {
  // Read by the output handler, which lives as long as the terminal.
  const shown = useRef(visible);
  shown.current = visible;
  const notify = useRef(activity);
  notify.current = activity;
  const el = useRef<HTMLDivElement>(null);
  const terminal = useRef<Terminal | null>(null);
  const fit = useRef<FitAddon | null>(null);
  const search = useRef<SearchAddon | null>(null);
  const [query, setQuery] = useState('');
  useEffect(() => {
    if (!el.current) return;
    const term = new Terminal({ cursorBlink: true, fontSize, scrollback: 10000, fontFamily: '"IBM Plex Mono", "JetBrains Mono", "Ubuntu Mono", monospace', theme: { background: '#0D0E10', foreground: '#E6E7EB', cursor: '#FFD66B', selectionBackground: '#463B24' } });
    const fitter = new FitAddon();
    const finder = new SearchAddon();
    fit.current = fitter;
    search.current = finder;
    term.loadAddon(fitter);
    term.loadAddon(finder);
    // Ctrl+click opens a link (localhost, Runbot, GitHub, …) in the browser; a plain click still selects text.
    term.loadAddon(new WebLinksAddon((event, uri) => { if (event.ctrlKey) window.runtime.BrowserOpenURL(uri); }));
    term.open(el.current);
    terminal.current = term;
    const write = (event: TerminalEvent) => {
      if (event.Data) term.write(Uint8Array.from(atob(event.Data), c => c.charCodeAt(0)));
      if (event.Exited) term.writeln('\r\n[Session ended]');
      if (event.Exited) notify.current?.('exited');
      else if (event.Data && !shown.current) notify.current?.('output');
    };
    // Live output that arrives while the history loads waits behind it.
    let pending: TerminalEvent[] | null = history ? [] : null;
    const feed = (event: TerminalEvent) => { if (pending) pending.push(event); else write(event); };
    subscribers.set(item.Key, (subscribers.get(item.Key) ?? new Set()).add(feed));
    buffers.get(item.Key)?.forEach(feed);
    buffers.delete(item.Key);
    if (history) void history().catch(() => '').then(text => {
      if (text) term.write(text.replaceAll(/\r?\n/g, '\r\n'));
      const queued = pending ?? [];
      pending = null;
      queued.forEach(write);
    });
    clearRef?.(() => term.clear());
    let input = Promise.resolve();
    term.onData(data => { input = input.then(() => api().TerminalInput(item.Key, data)).catch(() => {}); });
    term.onResize(({ rows, cols }) => { void api().TerminalResize(item.Key, rows, cols).catch(() => {}); });
    const zoom = (size: number) => { term.options.fontSize = size; if (el.current?.clientWidth) fitter.fit(); };
    fontListeners.add(zoom);
    term.attachCustomKeyEventHandler(event => {
      // Handled by the window (the event still bubbles there); the shell must not receive it too.
      if (appShortcut(event)) return false;
      if (event.type === 'keydown' && event.ctrlKey && !event.shiftKey && !event.altKey) {
        if (event.key === '=' || event.key === '+') { setFontSize(fontSize + 1); return false; }
        if (event.key === '-') { setFontSize(fontSize - 1); return false; }
        if (event.key === '0') { setFontSize(DEFAULT_FONT); return false; }
      }
      if (event.type !== 'keydown' || !event.ctrlKey || !event.shiftKey) return true;
      if (event.code === 'KeyC') { void navigator.clipboard.writeText(term.getSelection()); return false; }
      // The webview already pastes on Ctrl+Shift+V, as on Ctrl+V: only keep the key from reaching the
      // program, or the text would be pasted twice.
      if (event.code === 'KeyV') return false;
      return true;
    });
    const observer = new ResizeObserver(() => { if (el.current?.clientWidth) fitter.fit(); });
    observer.observe(el.current);
    return () => { terminal.current = null; fontListeners.delete(zoom); subscribers.get(item.Key)?.delete(feed); observer.disconnect(); term.dispose(); };
  }, [item.Key]);
  useEffect(() => { if (visible) requestAnimationFrame(() => fit.current?.fit()); }, [visible]);
  // After the panel is shown (hidden elements cannot take focus).
  useEffect(() => { if (visible && focused) requestAnimationFrame(() => terminal.current?.focus()); }, [visible, focused, focusTick]);
  return <div hidden={!visible} className="terminalPanel">
    {showSearch && <form className="row" onSubmit={e => { e.preventDefault(); if (query) search.current?.findNext(query); }}>
      <input placeholder="Find in scrollback" value={query} onChange={e => setQuery(e.target.value)} /><button>Find</button>
    </form>}
    <div className="terminal" ref={el} />
  </div>;
}
