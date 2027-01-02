import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Paper from '@mui/material/Paper';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useEffect, useRef, useState } from 'react';

import { api, CHANNELS } from '../api';
import type { Channel, ChannelProgress, Progress, State } from '../types/api';
import { CHANNEL, count, STATE, time } from '../words';

const EVERY = 1000;
const AFTER = 5000;
// A server that is there and does not answer is lost as well.
const LATE = 5000;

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

/** How far the sending has come, asked for every second until it has ended. */
export function Tracking({ id, focus, onEnd }: { id: number; focus: boolean; onEnd: () => Promise<void> }) {
  const [progress, setProgress] = useState<Progress>();
  const [lost, setLost] = useState(false);
  const heading = useRef<HTMLHeadingElement>(null);

  // The button that was pressed is gone with the dialog, and whoever works
  // with the keyboard goes on from here.
  useEffect(() => {
    if (focus) heading.current?.focus();
  }, [focus]);

  useEffect(() => {
    let gone = false;
    let question: AbortController | undefined;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let told = false;
    const ask = async () => {
      let wait = EVERY;
      const mine = new AbortController();
      question = mine;
      const late = setTimeout(() => mine.abort(), LATE);
      try {
        const next = await api.progress(id, mine.signal);
        if (gone) return;
        setProgress(next);
        setLost(false);
        const ended = next.status === 'completed';
        if (ended && !told) void onEnd();
        told = ended;
        // What was given up can be sent again by hand, and the page should
        // see that. Otherwise nothing comes after the end.
        if (ended) wait = CHANNELS.some((c) => next.channels[c]?.states.dead) ? AFTER : 0;
      } catch {
        if (gone) return;
        setLost(true);
      } finally {
        clearTimeout(late);
      }
      // The next question waits for the answer to this one, so a slow server
      // is not asked more and more.
      if (wait > 0) timer = setTimeout(() => void ask(), wait);
    };
    void ask();
    return () => {
      gone = true;
      question?.abort();
      clearTimeout(timer);
    };
  }, [id, onEnd]);

  // The API names both channels, and one that nothing goes out by has no messages.
  const used = CHANNELS.flatMap((channel) => {
    const of = progress?.channels[channel];
    return of && of.planned > 0 ? [{ channel, of }] : [];
  });

  return (
    <Box component="section" aria-labelledby="tracking">
      <Typography variant="h2" id="tracking" ref={heading} tabIndex={-1} sx={{ mb: 2, outline: 'none' }}>
        {progress?.status === 'completed' ? 'Gönderim bitti' : 'Gönderiliyor'}
      </Typography>
      {lost && (
        <Alert severity="warning" sx={{ mb: 2 }}>
          Sunucuya ulaşılamıyor, yeniden deneniyor. Gönderim bu sayfaya bağlı değil, sürüyor olabilir.
          {progress && ` Sayılar ${time(progress.at)} saatinden.`}
        </Alert>
      )}
      {progress && (
        <Box
          sx={{
            display: 'grid',
            gap: 3,
            gridTemplateColumns: { xs: '1fr', md: `repeat(${used.length}, 1fr)` },
          }}
        >
          {used.map(({ channel, of }) => (
            <OneChannel key={channel} id={id} channel={channel} of={of} at={progress.at} />
          ))}
        </Box>
      )}
    </Box>
  );
}

const ended: State[] = ['sent', 'skipped', 'failed', 'dead'];

function OneChannel({ id, channel, of, at }: { id: number; channel: Channel; of: ChannelProgress; at: string }) {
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
        {waits > 0 && (
          <Typography variant="body2">
            Sağlayıcı ara verilmesini istedi, {count(waits)} saniye sonra sürecek.
          </Typography>
        )}
        {of.failing > 0 && (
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
