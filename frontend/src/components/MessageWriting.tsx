import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Typography from '@mui/material/Typography';

import type { Channel } from '../types/api';
import type { Draft } from '../types/page';
import { CHANNEL } from '../words';
import { Hidden } from './Hidden';

/** A text while it arrives: pale until the server says that it is whole. */
export function MessageWriting({ draft, channel }: { draft: Draft | undefined; channel: Channel }) {
  return (
    <Box aria-busy="true">
      {draft && draft.reasons.length > 0 && (
        <Alert severity="info" sx={{ mb: 1.5 }}>
          Yeniden yazılıyor. {draft.reasons.join(' ')}
        </Alert>
      )}
      {channel === 'email' && draft?.subject && (
        <Typography color="textSecondary" sx={{ fontWeight: 600, mb: 1 }}>
          {draft.subject}
        </Typography>
      )}
      <Typography color="textSecondary" sx={{ whiteSpace: 'pre-wrap', minHeight: '6em' }}>
        {draft?.body || 'Yazılıyor…'}
      </Typography>
      {/* Not the letters one by one, which nobody could listen to. */}
      <Hidden role="status">{CHANNEL[channel]} metni yazılıyor</Hidden>
    </Box>
  );
}
