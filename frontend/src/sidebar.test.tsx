// @vitest-environment jsdom
import { afterEach, expect, it } from 'vitest';
import { act, cleanup, fireEvent, render, renderHook, screen } from '@testing-library/react';
import { SidebarResizer, useSidebar } from './sidebar';

afterEach(() => { cleanup(); localStorage.clear(); });

it('keeps the width within limits and remembers it and the hidden state', () => {
  const { result, unmount } = renderHook(() => useSidebar());
  expect(result.current.style).toBeUndefined(); // the stylesheet's default width
  act(() => result.current.resize(1000));
  expect(result.current.width).toBe(560);
  act(() => result.current.resize(100));
  expect(result.current.style).toEqual({ gridTemplateColumns: '220px minmax(0, 1fr)' });
  act(() => result.current.toggle());
  expect(result.current.style).toEqual({ gridTemplateColumns: 'minmax(0, 1fr)' });
  unmount();
  const again = renderHook(() => useSidebar()).result;
  expect(again.current.hidden).toBe(true);
  expect(again.current.width).toBe(220);
  act(() => again.current.resize(0));
  expect(localStorage.getItem('owm:sidebar-width')).toBeNull();
});

it('resizes with the keyboard and resets on double-click', () => {
  const sizes: number[] = [];
  render(<SidebarResizer width={300} resize={w => sizes.push(w)}/>);
  const handle = screen.getByRole('separator', { name: 'Resize the sidebar' });
  fireEvent.keyDown(handle, { key: 'ArrowRight' });
  fireEvent.keyDown(handle, { key: 'ArrowLeft' });
  fireEvent.doubleClick(handle);
  expect(sizes).toEqual([316, 284, 0]);
});
