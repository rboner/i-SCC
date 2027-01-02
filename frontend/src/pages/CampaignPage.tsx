import Box from '@mui/material/Box';
import LinearProgress from '@mui/material/LinearProgress';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useState } from 'react';

import { api, CHANNELS } from '../api';
import { AnnotatedBrief } from '../components/AnnotatedBrief';
import { Failure } from '../components/Failure';
import { Hidden } from '../components/Hidden';
import { Preview } from '../components/Preview';
import { Tracking } from '../components/Tracking';
import type { Campaign, Catalog } from '../types/api';
import { useLoaded } from '../useLoaded';
import { CHANNEL } from '../words';
import { DraftCampaign } from './DraftCampaign';

/** One campaign, from its brief to its last message. */
export function CampaignPage({ id }: { id: number }) {
  const { value: campaign, error, reload } = useLoaded((signal) => api.read(id, signal), String(id));
  const { value: catalog, error: noCatalog } = useLoaded(api.catalog, 'catalog');
  const [approved, setApproved] = useState(false);
  if (!campaign)
    return error === undefined ? <LinearProgress aria-label="Kampanya yükleniyor" /> : <Failure error={error} />;
  return (
    <Stack spacing={5}>
      <title>{`${campaign.brief.slice(0, 60)} | Kampanyalar`}</title>
      <Failure error={error ?? noCatalog} />
      {/* Approved is approved, also when the campaign could not be loaded again after it. */}
      {campaign.status === 'draft' && !approved ? (
        <DraftCampaign
          campaign={campaign}
          catalog={catalog}
          onChange={reload}
          onApproved={() => {
            setApproved(true);
            void reload();
          }}
        />
      ) : (
        <SentCampaign campaign={campaign} catalog={catalog} approved={approved} onEnd={reload} />
      )}
    </Stack>
  );
}

function SentCampaign({
  campaign,
  catalog,
  approved,
  onEnd,
}: {
  campaign: Campaign;
  catalog: Catalog | undefined;
  /** It was approved on this page, just now. */
  approved: boolean;
  onEnd: () => Promise<void>;
}) {
  return (
    <>
      <Hidden component="h1">Kampanya {campaign.id}</Hidden>
      <AnnotatedBrief brief={campaign.brief} phrases={campaign.audience?.criteria ?? []} />
      <Tracking id={campaign.id} focus={approved} onEnd={onEnd} />
      <Box component="section" aria-labelledby="who">
        <Typography variant="h2" id="who" sx={{ mb: 1 }}>
          Kitle
        </Typography>
        <Typography sx={{ whiteSpace: 'pre-line' }}>{campaign.rule}</Typography>
      </Box>
      <Box component="section" aria-labelledby="what">
        <Typography variant="h2" id="what" sx={{ mb: 1 }}>
          Mesajlar
        </Typography>
        <Stack spacing={2}>
          {CHANNELS.filter((c) => campaign.audience?.channels.includes(c)).map((c) => (
            <Box key={c}>
              <Typography variant="h3">{CHANNEL[c]}</Typography>
              {catalog ? (
                <Preview
                  channel={c}
                  subject={campaign.texts[c]?.current?.subject ?? ''}
                  body={campaign.texts[c]?.current?.body ?? ''}
                  text={catalog.text}
                />
              ) : (
                <Typography sx={{ whiteSpace: 'pre-wrap' }}>{campaign.texts[c]?.current?.body}</Typography>
              )}
            </Box>
          ))}
        </Stack>
      </Box>
    </>
  );
}
