import { useEffect, useState } from 'react';
import { Icon } from './icons';

export type Media = { name: string; src: string; video: boolean };

// Shows pictures and videos in a popup, one at a time: the previous and next buttons, or the left and
// right arrow keys, go through them; Escape or a click outside closes it. Videos start at once.
export function MediaViewer({ items, start, close, openExternal }: {
  items: Media[]; start: number; close: () => void; openExternal?: (name: string) => void;
}) {
  const [index, setIndex] = useState(start);
  const count = items.length;
  const go = (step: number) => setIndex(i => (i + step + count) % count);
  useEffect(() => {
    // Capture: the arrows go to the viewer, not to the video (which would seek).
    const key = (e: KeyboardEvent) => {
      if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); close(); }
      else if ((e.key === 'ArrowLeft' || e.key === 'ArrowRight') && count > 1 && !e.altKey && !e.ctrlKey && !e.metaKey) {
        e.preventDefault(); e.stopPropagation();
        setIndex(i => (i + (e.key === 'ArrowLeft' ? -1 : 1) + count) % count);
      }
    };
    window.addEventListener('keydown', key, true);
    return () => window.removeEventListener('keydown', key, true);
  }, [count, close]);
  const item = items[index];
  if (!item) return null;
  return <div className="viewerBackdrop" role="dialog" aria-modal="true" aria-label={item.name} onClick={e => { if (e.target === e.currentTarget) close(); }}>
    <div className="viewer">
      <header className="row">
        <span className="mono truncate grow">{item.name}</span>
        {count > 1 && <span className="hint">{index + 1} / {count}</span>}
        {openExternal && <button className="ghost" onClick={() => openExternal(item.name)}><Icon name="external"/>Open in another app</button>}
        <button className="iconButton" aria-label="Close" title="Close (Esc)" onClick={close}><Icon name="close"/></button>
      </header>
      <div className="viewerStage">
        {count > 1 && <button className="viewerNav previous" aria-label="Previous" title="Previous (←)" onClick={() => go(-1)}><Icon name="back"/></button>}
        {item.video
          ? <video key={item.src} src={item.src} controls autoPlay/>
          : <img key={item.src} src={item.src} alt={item.name}/>}
        {count > 1 && <button className="viewerNav next" aria-label="Next" title="Next (→)" onClick={() => go(1)}><Icon name="back"/></button>}
      </div>
    </div>
  </div>;
}
