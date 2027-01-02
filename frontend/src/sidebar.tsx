import { useEffect, useState, type CSSProperties } from 'react';

export const sidebarLimits = { min: 220, max: 560 };
const widthKey = 'owm:sidebar-width';
const hiddenKey = 'owm:sidebar-hidden';

const clamp = (width: number) => Math.round(Math.min(sidebarLimits.max, Math.max(sidebarLimits.min, width)));

// The sidebar's width (0 for the default of the stylesheet) and whether it is hidden, kept between runs.
export function useSidebar() {
  const [width, setWidth] = useState(() => Number(localStorage.getItem(widthKey)) || 0);
  const [hidden, setHidden] = useState(() => localStorage.getItem(hiddenKey) === '1');
  useEffect(() => { if (width) localStorage.setItem(widthKey, String(width)); else localStorage.removeItem(widthKey); }, [width]);
  useEffect(() => { localStorage.setItem(hiddenKey, hidden ? '1' : '0'); }, [hidden]);
  const style: CSSProperties | undefined = hidden ? { gridTemplateColumns: 'minmax(0, 1fr)' } : width ? { gridTemplateColumns: `${width}px minmax(0, 1fr)` } : undefined;
  return { width, hidden, style, resize: (next: number) => setWidth(next ? clamp(next) : 0), setHidden, toggle: () => setHidden(h => !h) };
}

// The handle on the sidebar's right edge: drag to resize, arrow keys to nudge, double-click for the default width.
export function SidebarResizer({ width, resize }: { width: number; resize: (width: number) => void }) {
  const start = (e: React.PointerEvent<HTMLDivElement>) => {
    e.preventDefault();
    const sidebar = e.currentTarget.parentElement;
    const left = sidebar?.getBoundingClientRect().left ?? 0;
    const move = (ev: PointerEvent) => resize(ev.clientX - left);
    const stop = () => {
      window.removeEventListener('pointermove', move);
      window.removeEventListener('pointerup', stop);
      document.body.classList.remove('resizingSidebar');
    };
    document.body.classList.add('resizingSidebar');
    window.addEventListener('pointermove', move);
    window.addEventListener('pointerup', stop);
  };
  const current = () => width || (document.querySelector('.sidebar')?.getBoundingClientRect().width ?? 312);
  return <div className="sidebarResizer" role="separator" aria-orientation="vertical" aria-label="Resize the sidebar" tabIndex={0}
    aria-valuemin={sidebarLimits.min} aria-valuemax={sidebarLimits.max} aria-valuenow={width || undefined}
    title="Drag to resize, double-click for the default width"
    onPointerDown={start} onDoubleClick={() => resize(0)}
    onKeyDown={e => {
      if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') { e.preventDefault(); resize(current() + (e.key === 'ArrowLeft' ? -16 : 16)); }
    }}/>;
}
