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
  // Each is about one brief, and says nothing about another one.
  const [reading, setReading] = useState<Reading>();
  // Taken when the page is drawn: a reading can end before the effect below runs, and nobody would ever say that it is over.
  const [found] = useState(() => readingOf(campaign.id));
  const [first] = useState(campaign.brief);
  const [asking, setAsking] = useState(wanted || found !== undefined);
  const [failed, setFailed] = useState<{ brief: string | undefined; why: unknown }>();
  // A call without an answer names no brief. It is about the one that is there
  // when the campaign has been loaded after it.
  if (failed && failed.brief === undefined && !asking) setFailed({ ...failed, brief: campaign.brief });

  const finish = useCallback(
    (answer: Promise<Reading>, brief?: string) =>
      answer
        .then(
          (r) => setReading(r),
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
    return finish(readBrief(campaign.id, brief, fresh));
  };

  useEffect(() => {
    const under = found ?? readingOf(campaign.id);
    if (!wanted && !under) return;
    if (wanted) void navigate('.', { replace: true, state: null });
    void (under ? finish(under.answer, under.brief) : finish(readBrief(campaign.id, first, false)));
  }, [wanted, navigate, finish, found, first, campaign.id]);

  return {
    reading,
    /** The campaign has another brief by now than the one that was read. */
    isOther: reading !== undefined && reading.brief !== campaign.brief,
    asking,
    read,
    failed: failed?.brief === campaign.brief ? failed.why : undefined,
    onClose: () => setFailed(undefined),
  };
}
