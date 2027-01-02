import Box from '@mui/material/Box';
import { useCallback, useEffect, useState } from 'react';

import { api, CHANNELS, mayHaveChanged } from '../api';
import { Approval } from '../components/Approval';
import { Brief } from '../components/Brief';
import { Failure } from '../components/Failure';
import { Messages } from '../components/Messages';
import { ReadingProgress } from '../components/ReadingProgress';
import { WhatCameOut } from '../components/WhatCameOut';
import { Who } from '../components/Who';
import type { Campaign, Catalog, Channel } from '../types/api';
import { useLoaded } from '../useLoaded';
import { useReading } from '../useReading';
import { ruled } from '../words';

/** A campaign that can still be changed: its brief, its audience, its texts and its approval. */
export function DraftCampaign({
  campaign,
  catalog,
  onChange,
  onApproved,
  onElsewhere,
}: {
  campaign: Campaign;
  catalog: Catalog | undefined;
  onChange: () => Promise<void>;
  onApproved: () => void;
  /** It turns out that somebody has approved it from another preview. */
  onElsewhere: () => void;
}) {
  const { reading, isOther, asking, read, failed, onClose } = useReading(campaign, onChange);
  // Why a change of the rule or of a phrase was not taken, also when the campaign has another brief by now.
  const [error, setError] = useState<unknown>();
  const [saving, setSaving] = useState<'brief' | 'change'>();
  const busy = saving !== undefined;
  // Why nothing was sent. The campaign can come back with another brief and
  // without an audience, and then the part that asked is gone with its message.
  const [refused, setRefused] = useState<{ why: unknown; campaign: Campaign }>();
  const audience = campaign.audience;
  // The part of the page that sends. While it is there it says such things itself.
  const sends = audience !== undefined && !asking && ruled(audience);
  if (sends && refused && refused.campaign !== campaign) setRefused(undefined);
  // The numbers are those of one version of the rule. With no rule there is nobody to count.
  const reach = useLoaded(
    (signal) =>
      audience && ruled(audience) && !campaign.rule_problem
        ? api.reach(campaign.id, signal)
        : Promise.resolve(undefined),
    `${campaign.id}/${campaign.version ?? 0}`,
  );
  // Another tab has saved another rule since the campaign was loaded, and these are its numbers.
  const isAhead = reach.value !== undefined && reach.value.version !== campaign.version;
  useEffect(() => {
    if (isAhead) void onChange();
  }, [isAhead, onChange]);
  const counted = isAhead ? undefined : reach.value;

  // What is changed on the page and not saved. A new reading would throw it
  // away, and an approval would send something else than what is seen here.
  const [typed, setTyped] = useState<Partial<Record<Channel | 'rule' | 'brief', boolean>>>({});
  const onTyped = useCallback((what: Channel | 'rule' | 'brief', is: boolean) => {
    setTyped((t) => ({ ...t, [what]: is }));
  }, []);
  const onRuleTyped = useCallback((is: boolean) => onTyped('rule', is), [onTyped]);
  const onBriefTyped = useCallback((is: boolean) => onTyped('brief', is), [onTyped]);
  const typedIn = CHANNELS.filter((c) => typed[c]);
  const below = typed.rule === true || typedIn.length > 0;
  const unsaved = below || typed.brief === true;

  const change = async (what: () => Promise<unknown>) => {
    setSaving('change');
    setError(undefined);
    onClose();
    try {
      await what();
    } catch (e) {
      setError(e);
    }
    await onChange();
    setSaving(undefined);
  };

  return (
    <>
      <Box component="section" aria-label="Brief">
        <Brief
          campaign={campaign}
          catalog={catalog}
          disabled={asking || busy}
          unsaved={below}
          onTyped={onBriefTyped}
          onRead={() => {
            setRefused(undefined);
            setError(undefined);
            void read(campaign.brief, audience !== undefined);
          }}
          onSave={async (brief) => {
            // From the first click on, so that a second one asks for nothing.
            setSaving('brief');
            try {
              await api.setBrief(campaign.id, brief);
            } catch (e) {
              if (mayHaveChanged(e)) void onChange();
              throw e;
            } finally {
              setSaving(undefined);
            }
            setRefused(undefined);
            setError(undefined);
            await read(brief.trim(), false);
          }}
        />
        {asking && <ReadingProgress />}
        <Failure error={failed} onClose={onClose} />
        <Failure error={error} onClose={() => setError(undefined)} />
        <Failure error={sends ? undefined : refused?.why} onClose={() => setRefused(undefined)} />
        {reading && !asking && <WhatCameOut reading={reading} isOther={isOther} />}
      </Box>
      {audience && !asking && (
        <>
          <Who
            campaign={campaign}
            audience={audience}
            reach={{ ...reach, value: counted }}
            catalog={catalog}
            busy={busy}
            typed={typed.rule === true}
            typedIn={typedIn}
            onTyped={onRuleTyped}
            onGivenUp={() => setError(undefined)}
            onChange={(what) => void change(what)}
          />
          {ruled(audience) && (
            <>
              {/* Another brief takes the texts with it, and what is typed into them by then. */}
              <Box component="section" aria-label="Mesajlar" inert={saving === 'brief'}>
                <Messages
                  campaign={campaign}
                  channels={audience.channels}
                  waits={audience.criteria.some((p) => p.open)}
                  typedIn={typedIn}
                  catalog={catalog}
                  onTyped={onTyped}
                  onChange={onChange}
                />
              </Box>
              <Approval
                campaign={campaign}
                audience={audience}
                unsaved={unsaved}
                everybody={audience.segment.scope === 'everyone' || counted?.everyone === true}
                reach={counted}
                // The numbers come after the campaign: they are those of its rule.
                onRefused={async (why) => {
                  setRefused({ why, campaign });
                  await onChange();
                  void reach.reload();
                }}
                onApproved={onApproved}
                onElsewhere={onElsewhere}
              />
            </>
          )}
        </>
      )}
    </>
  );
}
