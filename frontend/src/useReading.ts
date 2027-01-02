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
  // Each with the brief that it is about. It says nothing about another one.
  const [reading, setReading] = useState<{ brief: string; of: Reading }>();
  // Taken when the page is drawn: a reading can end before the effect below runs, and nobody would ever say that it is over.
  const [found] = useState(() => readingOf(campaign.id));
  const [first] = useState(campaign.brief);
  const [asking, setAsking] = useState(wanted || found !== undefined);
  const [failed, setFailed] = useState<{ brief: string; why: unknown }>();

  const finish = useCallback(
    (brief: string, answer: Promise<Reading>) =>
      answer
        .then(
          (of) => setReading({ brief, of }),
          (why: unknown) => setFailed({ brief, why }),
        )
        .then(onChange)
        .then(() => setAsking(false)),
    [onChange],
  );
  const read = (brief: string, fresh: boolean) => {
    setAsking(true);
    setFailed(undefined);
    setReading(undefined);
    return finish(brief, readBrief(campaign.id, fresh));
  };

  useEffect(() => {
    const under = found ?? readingOf(campaign.id);
    if (!wanted && !under) return;
    if (wanted) void navigate('.', { replace: true, state: null });
    void finish(first, under ?? readBrief(campaign.id, false));
  }, [wanted, navigate, finish, found, first, campaign.id]);

  return {
    reading: reading?.of,
    /** The campaign has another brief by now than the one that was read. */
    isOther: reading !== undefined && reading.brief !== campaign.brief,
    asking,
    read,
    error: failed?.brief === campaign.brief ? failed.why : undefined,
    setError: (why: unknown) => setFailed(why === undefined ? undefined : { brief: campaign.brief, why }),
  };
}
