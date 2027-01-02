import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Typography from '@mui/material/Typography';
import { useEffect, useRef, useState } from 'react';

import { api, CHANNELS } from '../api';
import type { Progress } from '../types/api';
import { time } from '../words';
import { ChannelTracking } from './ChannelTracking';

const EVERY = 1000;
const AFTER = 5000;
// A server that is there and does not answer is lost as well.
const LATE = 5000;

/** How far the sending has come, asked for every second until it has ended. */
export function Tracking({
  id,
  ended,
  focus,
  onEnd,
}: {
  id: number;
  /** The campaign had ended when it was loaded. What is asked for here is newer. */
  ended: boolean;
  focus: boolean;
  onEnd: () => Promise<void>;
}) {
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
        const done = next.status === 'completed';
        if (done && !told) void onEnd();
        told = done;
        // What was given up can be sent again by hand, and the page should
        // see that. Otherwise nothing comes after the end.
        if (done) wait = CHANNELS.some((c) => next.channels[c]?.states.dead) ? AFTER : 0;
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

  const over = progress ? progress.status === 'completed' : ended;
  return (
    <Box component="section" aria-labelledby="tracking">
      <Typography variant="h2" id="tracking" ref={heading} tabIndex={-1} sx={{ mb: 2, outline: 'none' }}>
        {over ? 'Gönderim bitti' : 'Gönderiliyor'}
      </Typography>
      {lost && (
        <Alert severity="warning" sx={{ mb: 2 }}>
          Sunucuya ulaşılamıyor, yeniden deneniyor.
          {!over && ' Gönderim bu sayfaya bağlı değil, sürüyor olabilir.'}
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
            <ChannelTracking key={channel} id={id} channel={channel} of={of} at={progress.at} />
          ))}
        </Box>
      )}
    </Box>
  );
}
