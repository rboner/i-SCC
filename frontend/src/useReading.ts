import { useCallback, useEffect, useState } from 'react';
import { useLocation, useNavigate } from 'react-router';

import { readBrief, readingOf } from './api';
import type { Campaign, Reading } from './types/api';

/**
 * The reading of a brief: what came out of the last one, whether one is under
 * way, and how to ask for another.
 */
export function useReading(campaign: Campaign, onChange: () => Promise<void>) {
  // The list opens this page and asks for the first reading. It is asked for
  // once, also when the page is loaded again. One that is under way, from an
  // earlier visit of this page, is waited for.
  const location = useLocation();
  const navigate = useNavigate();
  const wanted = (location.state as { read?: boolean } | null)?.read === true && !campaign.audience;
  const [reading, setReading] = useState<Reading>();
  // Taken when the page is drawn: a reading can end before the effect below runs, and nobody would ever say that it is over.
  const [found] = useState(() => readingOf(campaign.id));
  const [asking, setAsking] = useState(wanted || found !== undefined);
  const [error, setError] = useState<unknown>();

  const finish = useCallback(
    (answer: Promise<Reading>) =>
      answer
        .then(
          (r) => setReading(r),
          (e: unknown) => setError(e),
        )
        .then(onChange)
        .then(() => setAsking(false)),
    [onChange],
  );
  const read = (fresh: boolean) => {
    setAsking(true);
    setError(undefined);
    setReading(undefined);
    return finish(readBrief(campaign.id, fresh));
  };

  useEffect(() => {
    const under = found ?? readingOf(campaign.id);
    if (!wanted && !under) return;
    if (wanted) void navigate('.', { replace: true, state: null });
    void finish(under ?? readBrief(campaign.id, false));
  }, [wanted, navigate, finish, found, campaign.id]);

  /** What came out of a reading says nothing about another brief. */
  const forget = () => {
    setReading(undefined);
    setError(undefined);
  };
  return { reading, asking, read, error, setError, forget };
}
