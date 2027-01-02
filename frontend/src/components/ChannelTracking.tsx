import Box from '@mui/material/Box';
import Paper from '@mui/material/Paper';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';

import type { Channel, ChannelProgress, State } from '../types/api';
import { CHANNEL, count, STATE } from '../words';

// From what has ended well to what has not begun, the way the bar is filled.
const ORDER: State[] = ['sent', 'skipped', 'failed', 'dead', 'sending', 'retry_wait', 'queued'];
const INK: Record<State, string> = {
  sent: '#0b5c6b',
  skipped: '#8794a3',
  failed: '#8c1d0e',
  dead: '#c2412d',
  sending: '#6fb3bf',
  retry_wait: '#e0b13a',
  queued: '#dde1e6',
};

const ended: State[] = ['sent', 'skipped', 'failed', 'dead'];

/** How far one channel has come: a bar, and the same in numbers. */
export function ChannelTracking({
  id,
  channel,
  of,
  at,
}: {
  id: number;
  channel: Channel;
  of: ChannelProgress;
  at: string;
}) {
  const states = ORDER.filter((s) => (of.states[s] ?? 0) > 0);
  const done = ended.reduce((sum, s) => sum + (of.states[s] ?? 0), 0);
  const waits = of.paused_until ? Math.ceil((Date.parse(of.paused_until) - Date.parse(at)) / 1000) : 0;
  return (
    <Paper sx={{ p: 2.5 }}>
      <Stack direction="row" sx={{ alignItems: 'baseline', justifyContent: 'space-between', mb: 1 }}>
        <Typography variant="h3">{CHANNEL[channel]}</Typography>
        <Typography sx={{ fontVariantNumeric: 'tabular-nums' }}>
          {count(done)} / {count(of.planned)}
        </Typography>
      </Stack>
      <Box
        role="progressbar"
        aria-label={`${CHANNEL[channel]} gönderimi`}
        aria-valuemin={0}
        aria-valuemax={of.planned}
        aria-valuenow={done}
        sx={{ display: 'flex', height: 14, borderRadius: 1, overflow: 'hidden', bgcolor: INK.queued }}
      >
        {states.map((s) => (
          <Box key={s} sx={{ width: `${(100 * (of.states[s] ?? 0)) / of.planned}%`, bgcolor: INK[s] }} />
        ))}
      </Box>
      <Box component="ul" sx={{ listStyle: 'none', p: 0, m: 0, mt: 1.5, display: 'grid', gap: 0.5 }}>
        {states.map((s) => (
          <Box component="li" key={s} sx={{ display: 'flex', alignItems: 'center', gap: 1 }}>
            <Box aria-hidden sx={{ width: 12, height: 12, borderRadius: 0.5, bgcolor: INK[s], flexShrink: 0 }} />
            <Typography sx={{ fontVariantNumeric: 'tabular-nums' }}>
              {count(of.states[s] ?? 0)} {STATE[s]}
            </Typography>
          </Box>
        ))}
      </Box>
      <Stack spacing={0.5} sx={{ mt: 1.5 }}>
        {done < of.planned && (
          <Typography variant="body2" color="textSecondary">
            Saniyede {of.per_second.toLocaleString('tr-TR', { maximumFractionDigits: 1 })} mesaj
          </Typography>
        )}
        {done < of.planned && waits > 0 && (
          <Typography variant="body2">
            Sağlayıcı ara verilmesini istedi, {count(waits)} saniye sonra sürecek.
          </Typography>
        )}
        {done < of.planned && of.failing > 0 && (
          <Typography variant="body2">
            Sağlayıcı son on saniyede {count(of.failing)} mesaja hata verdi. Bir mesaj en çok altı kez denenir.
          </Typography>
        )}
        {done < of.planned && of.oldest_due_seconds > 120 && (
          <Typography variant="body2" color="error">
            En eski mesaj {count(Math.floor(of.oldest_due_seconds / 60))} dakikadır bekliyor. Kuyruktan kaybolduysa
            `make republish-overdue CAMPAIGN={id}` onu yeniden koyar.
          </Typography>
        )}
        {(of.states.dead ?? 0) > 0 && (
          <Typography variant="body2">
            Gitmeyenler saklandı. `make dlq-redrive CAMPAIGN={id}` onları yeniden gönderir.
          </Typography>
        )}
        {of.maybe_delivered > 0 && (
          <Typography variant="body2" color="textSecondary">
            {count(of.maybe_delivered)} mesajda sağlayıcının cevabı kayboldu, müşteriye ulaşmış olabilir.
          </Typography>
        )}
      </Stack>
    </Paper>
  );
}
