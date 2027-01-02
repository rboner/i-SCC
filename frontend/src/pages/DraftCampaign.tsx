import Box from '@mui/material/Box';
import LinearProgress from '@mui/material/LinearProgress';
import Typography from '@mui/material/Typography';
import { useCallback, useState } from 'react';

import { api, CHANNELS } from '../api';
import { Approval } from '../components/Approval';
import { Brief } from '../components/Brief';
import { Failure } from '../components/Failure';
import { Messages } from '../components/Messages';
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
}: {
  campaign: Campaign;
  catalog: Catalog | undefined;
  onChange: () => Promise<void>;
  onApproved: () => void;
}) {
  const { reading, asking, read, error, setError } = useReading(campaign, onChange);
  const [busy, setBusy] = useState(false);
  const audience = campaign.audience;
  // The numbers are those of one version of the rule. With no rule there is nobody to count.
  const reach = useLoaded(
    (signal) =>
      audience && ruled(audience) && !campaign.rule_problem
        ? api.reach(campaign.id, signal)
        : Promise.resolve(undefined),
    `${campaign.id}/${campaign.version ?? 0}`,
  );

  // What is changed on the page and not saved. A new reading would throw it
  // away, and an approval would send something else than what is seen here.
  const [typed, setTyped] = useState<Partial<Record<Channel | 'rule' | 'brief', boolean>>>({});
  const onTyped = useCallback((what: Channel | 'rule' | 'brief', is: boolean) => {
    setTyped((t) => ({ ...t, [what]: is }));
  }, []);
  const onRuleTyped = useCallback((is: boolean) => onTyped('rule', is), [onTyped]);
  const onBriefTyped = useCallback((is: boolean) => onTyped('brief', is), [onTyped]);
  const below = typed.rule === true || CHANNELS.some((c) => typed[c]);
  const unsaved = below || typed.brief === true;

  const change = async (what: () => Promise<unknown>) => {
    setBusy(true);
    setError(undefined);
    try {
      await what();
    } catch (e) {
      setError(e);
    }
    await onChange();
    setBusy(false);
  };

  return (
    <>
      <Box component="section" aria-label="Brief">
        <Brief
          campaign={campaign}
          disabled={asking || busy}
          unsaved={below}
          onTyped={onBriefTyped}
          onRead={() => void read(audience !== undefined)}
          onSave={async (brief) => {
            // From the first click on, so that a second one asks for nothing.
            setBusy(true);
            try {
              await api.setBrief(campaign.id, brief);
            } finally {
              setBusy(false);
            }
            await read(false);
          }}
        />
        {asking && (
          <Box sx={{ mt: 2 }} role="status">
            <Typography sx={{ mb: 1 }}>Brief okunuyor. Bu bir dakikayı bulabilir.</Typography>
            <LinearProgress aria-label="Brief okunuyor" />
          </Box>
        )}
        <Failure error={error} onClose={() => setError(undefined)} />
        {reading && !asking && <WhatCameOut reading={reading} />}
      </Box>
      {audience && !asking && (
        <>
          <Who
            campaign={campaign}
            audience={audience}
            reach={reach}
            catalog={catalog}
            busy={busy}
            typed={typed.rule === true}
            onTyped={onRuleTyped}
            onChange={(what) => void change(what)}
          />
          {ruled(audience) && (
            <>
              <Box component="section" aria-label="Mesajlar">
                <Messages
                  campaign={campaign}
                  channels={audience.channels}
                  waits={audience.criteria.some((p) => p.open)}
                  catalog={catalog}
                  onTyped={onTyped}
                  onChange={onChange}
                />
              </Box>
              <Approval
                campaign={campaign}
                audience={audience}
                unsaved={unsaved}
                everybody={audience.segment.scope === 'everyone' || reach.value?.everyone === true}
                onRefused={() => void reach.reload()}
                onApproved={onApproved}
              />
            </>
          )}
        </>
      )}
    </>
  );
}
