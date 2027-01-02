import Typography from '@mui/material/Typography';

import type { Catalog, Channel } from '../types/api';

/** How many letters a text has as a customer without a first name gets it. */
export function letters(channel: Channel, subject: string, body: string, text: Catalog['text']): number {
  const measured = (channel === 'sms' ? body + text.opt_out : subject).normalize('NFC');
  // Letters and not the halves of which JavaScript makes some of them.
  return Array.from(measured.replaceAll(text.first_name, text.neutral)).length;
}

/**
 * Counts along while a text is written. The server counts again for the name
 * of every recipient, and what it says is what counts.
 */
export function Counter({
  channel,
  subject,
  body,
  text,
}: {
  channel: Channel;
  subject: string;
  body: string;
  text: Catalog['text'] | undefined;
}) {
  if (!text) return null;
  const n = letters(channel, subject, body, text);
  const limit = channel === 'sms' ? text.sms : text.subject;
  return (
    <Typography
      variant="body2"
      color={n > limit ? 'error' : 'textSecondary'}
      sx={{ fontVariantNumeric: 'tabular-nums' }}
    >
      {channel === 'sms' ? 'SMS' : 'Konu'} {n} / {limit} karakter
      {n > limit && ', çok uzun'}
    </Typography>
  );
}
