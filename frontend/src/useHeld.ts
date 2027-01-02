import { useState } from 'react';

import type { Edited } from './types/page';

/**
 * Keeps what somebody edits in its place until they save it or give it up,
 * whatever the campaign would show by now. Otherwise what is typed is gone with
 * the next version. `held` is there only while the campaign has another one.
 * `isOver` says that it takes none any more, so that a save is not waited for.
 */
export function useHeld<T>(now: { version: number; value: T }, typed: boolean, isOver = false) {
  const [edited, setEdited] = useState<Edited<T>>();
  const { version, value, saved }: Edited<T> = edited ?? now;
  const other = version !== now.version;
  if (!edited) {
    if (typed) setEdited(now);
  } else if (saved && (now.version >= saved.as || isOver)) {
    // What was saved is here. What was changed after it is an edit like any other.
    setEdited(saved.changed ? { version, value } : undefined);
  } else if (!typed && !other) {
    setEdited(undefined);
  }
  return {
    held: other ? edited : undefined,
    // What was changed after a save can look like the version before it, and is none.
    outdated: other || saved?.changed === true,
    isEdited: edited !== undefined,
    onEdit: () => setEdited((e) => (e?.saved ? { ...e, saved: { ...e.saved, changed: true } } : e)),
    onSaved: (as: number) => setEdited((e) => e && { ...e, saved: { as, changed: false } }),
    giveUp: () => setEdited(undefined),
  };
}
