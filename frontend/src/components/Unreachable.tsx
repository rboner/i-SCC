import Box from '@mui/material/Box';
import Typography from '@mui/material/Typography';

import { CHANNELS } from '../api';
import type { Reach } from '../types/api';
import { CHANNEL, count } from '../words';

/** Why some of the audience get no message. */
export function Unreachable({ reach }: { reach: Reach }) {
  const lines = CHANNELS.flatMap((channel) => {
    const n = reach.channels[channel];
    if (!n || n.matched === n.sending) return [];
    const why = [
      n.no_consent > 0 && `${count(n.no_consent)} kişinin izni yok`,
      n.no_address > 0 && `${count(n.no_address)} kişinin adresi yok`,
      n.duplicate > 0 && `${count(n.duplicate)} kişi adresini başka biriyle paylaşıyor`,
    ].filter(Boolean);
    return [`${CHANNEL[channel]}: ${why.join(', ')}.`];
  });
  return lines.length === 0 ? null : (
    <Box sx={{ mb: 2 }}>
      {lines.map((l) => (
        <Typography key={l} variant="body2" color="textSecondary">
          {l}
        </Typography>
      ))}
    </Box>
  );
}
