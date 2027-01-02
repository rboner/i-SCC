import Box from '@mui/material/Box';
import Typography from '@mui/material/Typography';

import type { Catalog, Channel } from '../types/api';

/** The message as one customer gets it: with a name, and with what is put under every message. */
export function Preview({
  channel,
  subject,
  body,
  text,
}: {
  channel: Channel;
  subject: string;
  body: string;
  text: Catalog['text'];
}) {
  if (body.trim() === '') return null;
  const named = (s: string) => s.replaceAll(text.first_name, 'Ayşe');
  return (
    <Box sx={{ mt: 1.5 }}>
      <Typography variant="body2" color="textSecondary">
        Ayşe adlı bir müşteri şunu alır:
      </Typography>
      <Box sx={{ overflowWrap: 'anywhere', borderLeft: 3, borderColor: 'divider', pl: 1.5, mt: 0.5 }}>
        {channel === 'email' && <Typography sx={{ fontWeight: 600 }}>{named(subject)}</Typography>}
        <Typography sx={{ whiteSpace: 'pre-wrap' }}>
          {named(body) + (channel === 'sms' ? text.opt_out : text.store)}
        </Typography>
      </Box>
    </Box>
  );
}
