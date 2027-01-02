import LinearProgress from '@mui/material/LinearProgress';
import Stack from '@mui/material/Stack';
import { useEffect, useState } from 'react';

import { api } from '../api';
import { Failure } from '../components/Failure';
import { useLoaded } from '../useLoaded';
import { DraftCampaign } from './DraftCampaign';
import { SentCampaign } from './SentCampaign';

/** How long the page waits before it loads a campaign again that was sent and could not be loaded. */
const AGAIN = 1000;

/** One campaign, from its brief to its last message. */
export function CampaignPage({ id }: { id: number }) {
  const { value: campaign, error, reload } = useLoaded((signal) => api.read(id, signal), String(id));
  const { value: catalog, error: noCatalog } = useLoaded(api.catalog, 'catalog');
  const [approved, setApproved] = useState<'here' | 'elsewhere'>();
  // Whoever saw a draft here and did not send it is told that it has been sent.
  const [draft, setDraft] = useState(false);
  if (!draft && campaign?.status === 'draft') setDraft(true);
  // Approved is approved, also when the campaign could not be loaded again after it.
  const isSent = campaign !== undefined && (campaign.status !== 'draft' || approved !== undefined);
  // Nobody presses anything there that loads it once more.
  const missing = isSent ? error : undefined;
  useEffect(() => {
    if (missing === undefined) return;
    const timer = setTimeout(() => void reload(), AGAIN);
    return () => clearTimeout(timer);
  }, [missing, reload]);
  if (!campaign)
    return error === undefined ? <LinearProgress aria-label="Kampanya yükleniyor" /> : <Failure error={error} />;
  return (
    <Stack spacing={5}>
      <title>{`${campaign.brief.slice(0, 60)} | Kampanyalar`}</title>
      <Failure error={error ?? noCatalog} />
      {isSent ? (
        <SentCampaign
          campaign={campaign}
          catalog={catalog}
          approved={approved ?? (draft ? 'meanwhile' : undefined)}
          onEnd={reload}
        />
      ) : (
        <DraftCampaign
          campaign={campaign}
          catalog={catalog}
          onChange={reload}
          onApproved={() => {
            setApproved('here');
            void reload();
          }}
          onElsewhere={() => {
            setApproved('elsewhere');
            void reload();
          }}
        />
      )}
    </Stack>
  );
}
