import LinearProgress from '@mui/material/LinearProgress';
import Stack from '@mui/material/Stack';
import { useState } from 'react';

import { api } from '../api';
import { Failure } from '../components/Failure';
import { useAgain } from '../useAgain';
import { useLoaded } from '../useLoaded';
import { DraftCampaign } from './DraftCampaign';
import { SentCampaign } from './SentCampaign';

/** One campaign, from its brief to its last message. */
export function CampaignPage({ id }: { id: number }) {
  const { value: campaign, error, reload } = useLoaded((signal) => api.read(id, signal), String(id));
  const { value: catalog, error: noCatalog, reload: reloadCatalog } = useLoaded(api.catalog, 'catalog');
  const [approved, setApproved] = useState<'here' | 'elsewhere'>();
  // Whoever saw a draft here and did not send it is told that it has been sent.
  const [draft, setDraft] = useState(false);
  if (!draft && campaign?.status === 'draft') setDraft(true);
  // Approved is approved, also when the campaign could not be loaded again after it.
  const isSent = campaign !== undefined && (campaign.status !== 'draft' || approved !== undefined);
  useAgain(isSent ? error : undefined, reload);
  useAgain(noCatalog, reloadCatalog);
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
