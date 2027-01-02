import Box from '@mui/material/Box';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';

import { CHANNELS } from '../api';
import type { Campaign, Catalog } from '../types/api';
import { CHANNEL } from '../words';
import { Preview } from './Preview';

/** What a campaign sent, by channel, as one customer got it. */
export function SentMessages({ campaign, catalog }: { campaign: Campaign; catalog: Catalog | undefined }) {
  return (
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
              <>
                <Typography sx={{ fontWeight: 600 }}>{campaign.texts[c]?.current?.subject}</Typography>
                <Typography sx={{ whiteSpace: 'pre-wrap' }}>{campaign.texts[c]?.current?.body}</Typography>
              </>
            )}
          </Box>
        ))}
      </Stack>
    </Box>
  );
}
