import Box from '@mui/material/Box';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';

import type { Channel, Sample } from '../types/api';
import { CHANNEL, count } from '../words';

/** Two messages of a channel as they would go out: one of middle length, and the longest. */
export function ReviewSamples({
  channel,
  typical,
  longest,
}: {
  channel: Channel;
  typical: Sample | null | undefined;
  longest: Sample | null | undefined;
}) {
  const all = [
    { what: 'Orta uzunlukta', sample: typical },
    ...(longest && (longest.body !== typical?.body || longest.subject !== typical.subject)
      ? [{ what: 'En uzunu', sample: longest }]
      : []),
  ];
  return (
    <Stack spacing={2}>
      {all.map(
        ({ what, sample }) =>
          sample && (
            <Box key={what}>
              <Typography variant="body2" color="textSecondary">
                {CHANNEL[channel]}, {what.toLocaleLowerCase('tr-TR')}
                {sample.parts !== undefined && `: ${count(sample.letters)} karakter, ${count(sample.parts)} SMS`}
              </Typography>
              {sample.subject && <Typography sx={{ fontWeight: 600 }}>{sample.subject}</Typography>}
              <Typography sx={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>{sample.body}</Typography>
            </Box>
          ),
      )}
    </Stack>
  );
}
