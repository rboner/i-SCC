import type { Catalog, Channel } from './types/api';

/** How many letters a text has as a customer without a first name gets it. */
export function letters(channel: Channel, subject: string, body: string, text: Catalog['text']): number {
  const measured = (channel === 'sms' ? body + text.opt_out : subject).normalize('NFC');
  // Letters and not the halves of which JavaScript makes some of them.
  return Array.from(measured.replaceAll(text.first_name, text.neutral)).length;
}
