import { act, renderHook, waitFor } from '@testing-library/react';
import { expect, it } from 'vitest';

import { useLoaded } from './useLoaded';

/** Questions that are answered by hand, in any order. */
function questions() {
  const open: { key: string; answer: (v: string) => void; fail: (e: Error) => void; signal: AbortSignal }[] = [];
  const ask = (key: string) => (signal: AbortSignal) =>
    new Promise<string>((answer, fail) => {
      open.push({ key, answer, fail, signal });
    });
  return { open, ask };
}

it('shows nothing of another key, and throws a late answer away', async () => {
  const { open, ask } = questions();
  const { result, rerender } = renderHook(({ key }) => useLoaded(ask(key), key), { initialProps: { key: 'a' } });
  act(() => open[0]?.answer('of a'));
  await waitFor(() => expect(result.current.value).toBe('of a'));
  rerender({ key: 'b' });
  expect(result.current.value).toBeUndefined();
  rerender({ key: 'c' });
  expect(open.map((q) => q.key)).toEqual(['a', 'b', 'c']);
  expect(open[1]?.signal.aborted).toBe(true);
  await act(async () => {
    open[2]?.answer('of c');
    open[1]?.answer('of b, late');
    await Promise.resolve();
  });
  expect(result.current.value).toBe('of c');
});

it('keeps the value while it asks again, and when that fails', async () => {
  const { open, ask } = questions();
  const { result } = renderHook(() => useLoaded(ask('a'), 'a'));
  act(() => open[0]?.answer('first'));
  await waitFor(() => expect(result.current.value).toBe('first'));
  let over = false;
  act(() => void result.current.reload().then(() => (over = true)));
  expect(result.current.value).toBe('first');
  await act(async () => {
    await Promise.resolve();
  });
  expect(over).toBe(false);
  act(() => open[1]?.fail(new Error('no connection')));
  await waitFor(() => expect(result.current.error).toBeInstanceOf(Error));
  expect(result.current.value).toBe('first');
  expect(over).toBe(true);
});
