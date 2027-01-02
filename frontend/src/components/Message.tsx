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
import { MessageCorrected } from './MessageCorrected';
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
  // The version somebody has saved over, and the one it became. The form begins
  // again with that one, and the keyboard goes back into it.
  const [saved, setSaved] = useState<{ over: number; as: number }>();
  // A text that failed is shown to be corrected, when there is no other one
  // or when it has just been written. One for another audience is over.
  const last = newest?.status === 'failed' && newest.stale ? null : newest;
  const failed =
    last?.status === 'failed' && last.body !== '' && (!current || last.version > current.version) ? last : null;
  const next = failed ?? current;

  // The text that somebody types into stays until they save it or give it up,
  // whatever the campaign would show by now. Otherwise what is typed is gone.
  const [typed, setTyped] = useState(false);
  const generating = draft !== undefined || (last?.status === 'generating' && !typed);
  const [held, setHeld] = useState<{ text: Text | null }>();
  const mine = held?.text?.version ?? 0;
  const theirs = next?.version ?? 0;
  const isSaved = saved?.over === mine && theirs >= saved.as;
  const outdated = held !== undefined && mine !== theirs && !isSaved;
  if (typed && !generating && !held) setHeld({ text: next });
  if (held && (generating || (!typed && !outdated))) setHeld(undefined);
  // Its field has had the keyboard, and comes back without it.
  if (saved && generating) setSaved(undefined);
  // As the campaign has it now, where it still names it: its warnings are about the offer of today.
  const shown = outdated ? ([newest, current].find((t) => t?.version === mine) ?? held.text) : next;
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
          <MessageTrouble result={result} last={outdated ? shown : last} />
          <MessageCorrected result={result} shown={version} />
          {failed && current && !outdated && (
            <Typography variant="body2" sx={{ mb: 1.5 }}>
              Bu metin düzelene kadar bir önceki metin gönderilir, önizlemede de o görünür.
            </Typography>
          )}
          {outdated && (
            <Alert severity="info" sx={{ mb: 1.5 }}>
              {next
                ? 'Kampanyanın bu arada başka bir metni var. Yazdığınız burada duruyor, kaydederseniz onun yerine geçer.'
                : 'Bu metin başka bir kitle ya da teklif için yazıldı. Yazdığınız burada duruyor.'}
            </Alert>
          )}
          {current?.stale && !failed && !outdated && (
            <Alert severity="warning" sx={{ mb: 1.5 }}>
              Bu metin başka bir kitle ya da teklif için yazıldı.
            </Alert>
          )}
          {!shown && !outdated && (
            <Typography color="textSecondary" sx={{ mb: 1.5 }}>
              Henüz metin yok. Yazdırabilir ya da kendiniz yazabilirsiniz.
            </Typography>
          )}
          <Editor
            // Begins again with another version, and keeps what is typed until then.
            key={version}
            focus={saved?.as === version}
            campaign={campaign}
            channel={channel}
            text={shown ?? EMPTY}
            catalog={catalog}
            onTyped={onEdited}
            outdated={outdated}
            onGivenUp={() => setHeld(undefined)}
            // What is typed after that was not saved with it.
            onEdit={() => setSaved(undefined)}
            onSaved={(as) => {
              setSaved({ over: version, as });
              return onSaved();
            }}
            onApproved={onSaved}
          />
        </>
      )}
    </Paper>
  );
}

/** What there is to edit before there is a text. */
const EMPTY: Pick<Text, 'subject' | 'body' | 'parts' | 'warnings'> = { subject: '', body: '', warnings: [] };
