import { useEffect } from 'react';

const PAUSE = 1000;

/** Loads something again a second after it failed, where nobody presses a button that does. */
export function useAgain(error: unknown, reload: () => Promise<void>) {
  useEffect(() => {
    if (error === undefined) return;
    const timer = setTimeout(() => void reload(), PAUSE);
    return () => clearTimeout(timer);
  }, [error, reload]);
}
