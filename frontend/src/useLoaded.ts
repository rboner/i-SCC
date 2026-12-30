import { useCallback, useEffect, useRef, useState } from 'react';

export interface Loaded<T> {
  value: T | undefined;
  error: unknown;
  /** Asks again. It is over when the answer is there, or the error. */
  reload: () => Promise<void>;
}

/**
 * Loads a value when the component appears and whenever key changes. An
 * answer that comes after a newer question, or after the component has gone,
 * is thrown away. While it asks again for the same key the old value stays;
 * for another key there is none until the new one is here, so that nobody
 * reads the numbers of one rule under another.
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
    const end = (next: (before: typeof state) => typeof state) => {
      if (stop.signal.aborted) return;
      setState(next);
      waiting.current.splice(0).forEach((done) => done());
    };
    question.load(stop.signal).then(
      (value) => end(() => ({ key: question.key, value })),
      (error: unknown) =>
        end((before) => ({ key: question.key, value: before.key === question.key ? before.value : undefined, error })),
    );
    return () => stop.abort();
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
