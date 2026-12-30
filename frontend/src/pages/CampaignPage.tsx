import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import LinearProgress from '@mui/material/LinearProgress';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useState } from 'react';

import { api, type Campaign, type Catalog, CHANNELS } from '../api';
import { AnnotatedBrief } from '../components/AnnotatedBrief';
import { Failure } from '../components/Failure';
import { Hidden } from '../components/Hidden';
import { Preview } from '../components/Preview';
import { Tracking } from '../components/Tracking';
import { useLoaded } from '../useLoaded';
import { CHANNEL } from '../words';
import { DraftCampaign } from './DraftCampaign';

/** One campaign, from its brief to its last message. */
export function CampaignPage({ id }: { id: number }) {
  const { value: campaign, error, reload } = useLoaded((signal) => api.read(id, signal), String(id));
  const { value: catalog, error: noCatalog } = useLoaded(api.catalog, 'catalog');
  const [approved, setApproved] = useState<'here' | 'elsewhere'>();
  // Whoever saw a draft here and did not send it is told that it has been sent.
  const [draft, setDraft] = useState(false);
  if (!draft && campaign?.status === 'draft') setDraft(true);
  if (!campaign)
    return error === undefined ? <LinearProgress aria-label="Kampanya yükleniyor" /> : <Failure error={error} />;
  return (
    <Stack spacing={5}>
      <title>{`${campaign.brief.slice(0, 60)} | Kampanyalar`}</title>
      <Failure error={error ?? noCatalog} />
      {/* Approved is approved, also when the campaign could not be loaded again after it. */}
      {campaign.status === 'draft' && approved !== 'here' ? (
        <DraftCampaign
          campaign={campaign}
          catalog={catalog}
          onChange={reload}
          onApproved={() => {
            setApproved('here');
            void reload();
          }}
          // What this page shows is not what went out, so it says nothing before that is here.
          onElsewhere={() => {
            setApproved('elsewhere');
            void reload();
          }}
        />
      ) : (
        <SentCampaign
          campaign={campaign}
          catalog={catalog}
          approved={approved ?? (draft ? 'meanwhile' : undefined)}
          onEnd={reload}
        />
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
  /** It was approved while this page was open: from its own preview, from another one, or nobody knows. */
  approved: 'here' | 'elsewhere' | 'meanwhile' | undefined;
  onEnd: () => Promise<void>;
}) {
  return (
    <>
      <Hidden component="h1">Kampanya {campaign.id}</Hidden>
      <AnnotatedBrief brief={campaign.brief} phrases={campaign.audience?.criteria ?? []} />
      {approved === 'elsewhere' && (
        <Alert severity="warning">
          Bu kampanya başka bir önizlemeden onaylandı. Giden mesajlar sizin gördüğünüzden farklı olabilir.
        </Alert>
      )}
      {approved === 'meanwhile' && (
        <Alert severity="warning">
          Bu kampanya bu arada onaylandı. Kaydetmediğiniz değişiklikler gönderilmedi. Giden kural ve metinler aşağıda.
        </Alert>
      )}
      <Tracking id={campaign.id} focus={approved !== undefined} onEnd={onEnd} />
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
