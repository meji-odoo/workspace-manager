import { useEffect, useRef, useState } from 'react';
import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import { SearchAddon } from '@xterm/addon-search';
import '@xterm/xterm/css/xterm.css';
import { api, listen, type TerminalEvent, type Term } from './api';

const buffers = new Map<string, TerminalEvent[]>();
const subscribers = new Map<string, (event: TerminalEvent) => void>();
export function terminalEvents() {
  return listen<TerminalEvent>('terminal', event => {
    const handler = subscribers.get(event.Key);
    if (handler) handler(event);
    else {
      const queue = buffers.get(event.Key) ?? [];
      if (queue.length >= 128) queue.shift();
      buffers.set(event.Key, [...queue, event]);
    }
  });
}
export function TerminalPanel({ item, visible }: { item: Term; visible: boolean }) {
  const el = useRef<HTMLDivElement>(null);
  const fit = useRef<FitAddon | null>(null);
  const search = useRef<SearchAddon | null>(null);
  const [query, setQuery] = useState('');
  useEffect(() => {
    if (!el.current) return;
    const term = new Terminal({ cursorBlink: true, fontSize: 14, scrollback: 10000, fontFamily: '"IBM Plex Mono", "JetBrains Mono", "Ubuntu Mono", monospace', theme: { background: '#0D0E10', foreground: '#E6E7EB', cursor: '#FFD66B', selectionBackground: '#463B24' } });
    const fitter = new FitAddon();
    const finder = new SearchAddon();
    fit.current = fitter;
    search.current = finder;
    term.loadAddon(fitter);
    term.loadAddon(finder);
    term.open(el.current);
    const feed = (event: TerminalEvent) => {
      if (event.Data) term.write(Uint8Array.from(atob(event.Data), c => c.charCodeAt(0)));
      if (event.Exited) term.writeln('\r\n[Session ended]');
    };
    subscribers.set(item.Key, feed);
    buffers.get(item.Key)?.forEach(feed);
    buffers.delete(item.Key);
    let input = Promise.resolve();
    term.onData(data => { input = input.then(() => api().TerminalInput(item.Key, data)).catch(() => {}); });
    term.onResize(({ rows, cols }) => { void api().TerminalResize(item.Key, rows, cols).catch(() => {}); });
    term.attachCustomKeyEventHandler(event => {
      if (event.type !== 'keydown' || !event.ctrlKey || !event.shiftKey) return true;
      if (event.code === 'KeyC') { void navigator.clipboard.writeText(term.getSelection()); return false; }
      if (event.code === 'KeyV') { void navigator.clipboard.readText().then(text => term.paste(text)); return false; }
      return true;
    });
    const observer = new ResizeObserver(() => { if (el.current?.clientWidth) fitter.fit(); });
    observer.observe(el.current);
    return () => { subscribers.delete(item.Key); observer.disconnect(); term.dispose(); };
  }, [item.Key]);
  useEffect(() => { if (visible) requestAnimationFrame(() => fit.current?.fit()); }, [visible]);
  return <div hidden={!visible} className="terminalPanel">
    <form className="row" onSubmit={e => { e.preventDefault(); if (query) search.current?.findNext(query); }}>
      <input placeholder="Find in scrollback" value={query} onChange={e => setQuery(e.target.value)} /><button>Find</button>
    </form>
    <div className="terminal" ref={el} />
  </div>;
}
