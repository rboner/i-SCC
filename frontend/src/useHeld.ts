import { useState } from 'react';

import type { Saved } from './types/page';

/**
 * Keeps what somebody edits in its place until they save it or give it up,
 * whatever the campaign would show by now. Otherwise what is typed is gone with
 * the next version. `held` is there only while the campaign has another one.
 */
export function useHeld<T>(now: { version: number; value: T }, editing: boolean, saved: Saved | undefined) {
  const [first, setFirst] = useState<{ version: number; value: T }>();
  const mine = saved !== undefined && saved.over === first?.version ? saved : undefined;
  const isSaved = mine !== undefined && !mine.changed && now.version >= mine.as;
  const held = first && first.version !== now.version && !isSaved ? first : undefined;
  if (editing && !first) setFirst(now);
  // What was changed after a save can look like the version before it, and is none.
  if (first && !editing && !held && !mine?.changed) setFirst(undefined);
  return { held, giveUp: () => setFirst(undefined) };
}
