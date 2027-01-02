import { act, renderHook, waitFor } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';

import { ApiError } from './api';
import { useLoaded } from './useLoaded';

afterEach(() => vi.useRealTimers());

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

it('tries again a second after it failed, until it succeeds or nobody waits for it', async () => {
  vi.useFakeTimers();
  const { open, ask } = questions();
  const { result, unmount } = renderHook(() => useLoaded(ask('a'), 'a'));
  const fail = (n: number) => act(async () => Promise.resolve(open[n]?.fail(new Error('no connection'))));
  const pass = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));
  await fail(0);
  expect(result.current.error).toBeInstanceOf(Error);
  await pass(999);
  expect(open).toHaveLength(1);
  await pass(1);
  expect(open).toHaveLength(2);
  // What went wrong stands there until there is something else to say.
  expect(result.current.error).toBeInstanceOf(Error);
  await act(async () => Promise.resolve(open[1]?.answer('here')));
  expect(result.current).toMatchObject({ value: 'here', error: undefined });
  await pass(5000);
  expect(open).toHaveLength(2);
  act(() => void result.current.reload());
  await fail(2);
  unmount();
  await pass(5000);
  expect(open).toHaveLength(3);
});

it('does not try again for a question that is over', async () => {
  vi.useFakeTimers();
  const { open, ask } = questions();
  const { result, rerender } = renderHook(({ key }) => useLoaded(ask(key), key), { initialProps: { key: 'a' } });
  await act(async () => Promise.resolve(open[0]?.fail(new ApiError(503, 'not_ready', 'x'))));
  // Somebody was faster than the second.
  act(() => void result.current.reload());
  await act(async () => Promise.resolve(open[1]?.answer('of a')));
  await act(() => vi.advanceTimersByTimeAsync(5000));
  expect(open).toHaveLength(2);
  act(() => void result.current.reload());
  rerender({ key: 'b' });
  await act(async () => Promise.resolve(open[2]?.fail(new Error('given up'))));
  await act(async () => Promise.resolve(open[3]?.answer('of b')));
  await act(() => vi.advanceTimersByTimeAsync(5000));
  expect(open).toHaveLength(4);
  // A server that is not ready is no answer.
  act(() => void result.current.reload());
  await act(async () => Promise.resolve(open[4]?.fail(new ApiError(503, 'not_ready', 'x'))));
  await act(() => vi.advanceTimersByTimeAsync(1000));
  expect(open).toHaveLength(6);
});

it('takes a server that is silent for one that is away', async () => {
  vi.useFakeTimers();
  const { open, ask } = questions();
  const { result } = renderHook(() => useLoaded(ask('a'), 'a'));
  let over = false;
  act(() => void result.current.reload().then(() => (over = true)));
  await act(() => vi.advanceTimersByTimeAsync(14_999));
  expect(result.current.error).toBeUndefined();
  await act(() => vi.advanceTimersByTimeAsync(1));
  expect(result.current.error).toBeInstanceOf(Error);
  expect(over).toBe(true);
  expect(open[1]?.signal.aborted).toBe(true);
  // What comes after that is late, and the next question is asked once.
  await act(async () => Promise.resolve(open[1]?.fail(new Error('given up'))));
  await act(() => vi.advanceTimersByTimeAsync(1000));
  expect(open).toHaveLength(3);
  await act(async () => Promise.resolve(open[2]?.answer('here')));
  await act(() => vi.advanceTimersByTimeAsync(60_000));
  expect(result.current).toMatchObject({ value: 'here', error: undefined });
  expect(open).toHaveLength(3);
});

it('takes a no for an answer', async () => {
  vi.useFakeTimers();
  const { open, ask } = questions();
  const { result } = renderHook(() => useLoaded(ask('a'), 'a'));
  await act(async () => Promise.resolve(open[0]?.fail(new ApiError(404, 'not_found', 'x'))));
  expect(result.current.error).toBeInstanceOf(ApiError);
  await act(() => vi.advanceTimersByTimeAsync(5000));
  expect(open).toHaveLength(1);
});
