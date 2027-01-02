import Alert from '@mui/material/Alert';
import Button from '@mui/material/Button';
import Paper from '@mui/material/Paper';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useCallback, useState } from 'react';

import type { Catalog, Channel, Text } from '../types/api';
import type { Draft, Result } from '../types/page';
import { CHANNEL } from '../words';
import { Editor } from './Editor';
import { MessageTrouble } from './MessageTrouble';
import { MessageWriting } from './MessageWriting';

/** The text of one channel: as it is, while it is written, or what became of it. */
export function Message({
  campaign,
  channel,
  current,
  last: newest,
  draft,
  result,
  waits,
  catalog,
  onTyped,
  onRewrite,
  onSaved,
}: {
  campaign: number;
  channel: Channel;
  current: Text | null;
  last: Text | null;
  draft: Draft | undefined;
  result: Result | undefined;
  waits: boolean;
  catalog: Catalog | undefined;
  onTyped: (channel: Channel, is: boolean) => void;
  onRewrite: () => void;
  onSaved: () => Promise<void>;
}) {
  // The version somebody has saved over. The form begins again with the next
  // one, and the keyboard goes back into it.
  const [saved, setSaved] = useState<number>();
  // A text that failed is shown to be corrected, when there is no other one
  // or when it has just been written. One for another audience is over.
  const last = newest?.status === 'failed' && newest.stale ? null : newest;
  const failed =
    last?.status === 'failed' && last.body !== '' && (!current || last.version > current.version) ? last : null;
  const next = failed ?? current;
  const generating = draft !== undefined || last?.status === 'generating';

  // The text that somebody types into stays until they save it or give it up,
  // whatever the campaign would show by now. Otherwise what is typed is gone.
  const [typed, setTyped] = useState(false);
  const [held, setHeld] = useState<{ text: Text | null }>();
  const kept = held && (held.text?.version ?? 0) !== saved;
  const outdated = kept === true && held.text?.version !== next?.version;
  if (typed && !generating && !held) setHeld({ text: next });
  if (held && (generating || (!typed && !outdated))) setHeld(undefined);
  const shown = kept ? held.text : next;
  const version = shown?.version ?? 0;
  const onEdited = useCallback(
    (channel: Channel, is: boolean) => {
      setTyped(is);
      onTyped(channel, is);
    },
    [onTyped],
  );
  return (
    <Paper component="section" aria-label={CHANNEL[channel]} sx={{ p: 2.5 }}>
      <Stack direction="row" sx={{ alignItems: 'baseline', gap: 1, mb: 1.5 }}>
        <Typography variant="h3">{CHANNEL[channel]}</Typography>
        <Typography variant="body2" color="textSecondary">
          {!generating && shown && (shown.origin === 'human' ? 'sizin metniniz' : 'model yazdı')}
        </Typography>
        {current && !generating && (
          <Button
            size="small"
            disabled={waits}
            onClick={() => {
              setSaved(undefined);
              onRewrite();
            }}
            sx={{ ml: 'auto' }}
          >
            Yeniden yazdır
          </Button>
        )}
      </Stack>
      {generating ? (
        <MessageWriting draft={draft} channel={channel} />
      ) : (
        <>
          <MessageTrouble result={result} last={shown?.status === 'failed' ? shown : last} />
          {current?.stale && !failed && (
            <Alert severity="warning" sx={{ mb: 1.5 }}>
              Bu metin başka bir kitle ya da teklif için yazıldı.
            </Alert>
          )}
          {!shown && (
            <Typography color="textSecondary" sx={{ mb: 1.5 }}>
              Henüz metin yok. Yazdırabilir ya da kendiniz yazabilirsiniz.
            </Typography>
          )}
          <Editor
            // Begins again with another version, and keeps what is typed until then.
            key={version}
            focus={saved !== undefined && saved !== version}
            campaign={campaign}
            channel={channel}
            text={shown ?? EMPTY}
            catalog={catalog}
            onTyped={onEdited}
            outdated={outdated}
            onGivenUp={() => setHeld(undefined)}
            onSaved={() => {
              setSaved(version);
              return onSaved();
            }}
          />
        </>
      )}
    </Paper>
  );
}

/** What there is to edit before there is a text. */
const EMPTY: Pick<Text, 'subject' | 'body' | 'parts' | 'warnings'> = { subject: '', body: '', warnings: [] };
