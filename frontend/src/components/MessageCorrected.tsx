import Alert from '@mui/material/Alert';

import type { Result } from '../types/page';

/**
 * Why a text was written more than once. While it is written the reason stands
 * there too, but only for a moment. The result of a call outlives its text,
 * which another page can have saved over, so the note goes by the version.
 */
export function MessageCorrected({ result, shown }: { result: Result | undefined; shown: number }) {
  const { written, reasons = [] } = result ?? {};
  if (written?.outcome !== 'ready' || written.version !== shown || reasons.length === 0) return null;
  return (
    <Alert severity="info" sx={{ mb: 1.5 }}>
      Bu metin yeniden yazıldı. Nedeni: {reasons.join(' ')}
    </Alert>
  );
}
