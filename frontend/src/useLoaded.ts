import { useCallback, useEffect, useRef, useState } from 'react';
import { ApiError } from './api';
import type { Loaded } from './types/page';

/** How long it waits after a load that failed. */
const PAUSE = 1000;
/** A server that is there and does not answer is away as well. */
const LATE = 15_000;
/** An answer that stays the same however often it is asked for, such as that there is no such campaign. */
const isFinal = (error: unknown) => error instanceof ApiError && error.status >= 400 && error.status < 500;

/**
 * Loads a value when the component appears and whenever key changes. An
 * answer that comes after a newer question, or after the component has gone,
 * is thrown away. While it asks again for the same key the old value stays;
 * for another key there is none until the new one is here, so that nobody
 * reads the numbers of one rule under another. A load that failed is tried again
 * until it succeeds: most of them have no button for that.
 */
export function useLoaded<T>(load: (signal: AbortSignal) => Promise<T>, key: string): Loaded<T> {
  const [state, setState] = useState<{ key: string; value?: T; error?: unknown }>({ key });
  const [asked, setAsked] = useState(0);
  const waiting = useRef<(() => void)[]>([]);
  // load is a new function on every render, and key says when it is another question.
  const [question, setQuestion] = useState({ key, load });
  if (question.key !== key) setQuestion({ key, load });

  useEffect(() => {
    const stop = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    // There is an answer, or nobody waits for one any more.
    let isOver = false;
    const end = (next: (before: typeof state) => typeof state) => {
      isOver = true;
      setState(next);
      waiting.current.splice(0).forEach((done) => done());
    };
    const fail = (error: unknown) => {
      if (isOver) return;
      end((before) => ({ key: question.key, value: before.key === question.key ? before.value : undefined, error }));
      if (!isFinal(error)) timer = setTimeout(() => setAsked((n) => n + 1), PAUSE);
    };
    question.load(stop.signal).then((value) => {
      if (!isOver) end(() => ({ key: question.key, value }));
    }, fail);
    timer = setTimeout(() => {
      fail(new Error('no answer'));
      stop.abort();
    }, LATE);
    return () => {
      isOver = true;
      stop.abort();
      clearTimeout(timer);
    };
  }, [question, asked]);

  const reload = useCallback(
    () =>
      new Promise<void>((done) => {
        waiting.current.push(done);
        setAsked((n) => n + 1);
      }),
    [],
  );
  const current = state.key === key;
  return { value: current ? state.value : undefined, error: current ? state.error : undefined, reload };
}
