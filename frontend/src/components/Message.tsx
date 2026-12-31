import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Paper from '@mui/material/Paper';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useState } from 'react';

import type { Catalog, Channel, Text } from '../api';
import type { Draft, Result } from '../useWriting';
import { CHANNEL } from '../words';
import { Editor } from './Editor';
import { Failure } from './Failure';
import { Hidden } from './Hidden';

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
  const shown = failed ?? current;
  const version = shown?.version ?? 0;
  const generating = draft !== undefined || last?.status === 'generating';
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
        <Writing draft={draft} channel={channel} />
      ) : (
        <>
          <Trouble result={result} last={last} />
          <Corrected result={result} shown={version} />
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
            onTyped={onTyped}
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

/** A text while it arrives: pale until the server says that it is whole. */
function Writing({ draft, channel }: { draft: Draft | undefined; channel: Channel }) {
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

/**
 * Why a text was written more than once. While it is written the reason stands
 * there too, but only for a moment. The result of a call outlives its text,
 * which another page can have saved over, so the note goes by the version.
 */
function Corrected({ result, shown }: { result: Result | undefined; shown: number }) {
  const { written, reasons = [] } = result ?? {};
  if (written?.outcome !== 'ready' || written.version !== shown || reasons.length === 0) return null;
  return (
    <Alert severity="info" sx={{ mb: 1.5 }}>
      Bu metin yeniden yazıldı. Nedeni: {reasons.join(' ')}
    </Alert>
  );
}

function Trouble({ result, last }: { result: Result | undefined; last: Text | null }) {
  if (result?.error !== undefined) return <Failure error={result.error} />;
  const written = result?.written;
  if (written?.outcome === 'refused') {
    return (
      <Alert severity="error" sx={{ mb: 1.5 }}>
        Claude bu metni yazmayı reddetti. Brief&apos;i değiştirin ya da metni kendiniz yazın.
      </Alert>
    );
  }
  // Also when the page was opened after that.
  if (written?.outcome === 'failed' || (!written && last?.status === 'failed' && last.body === '')) {
    return (
      <Alert severity="error" sx={{ mb: 1.5 }}>
        Metin yazılamadı. Yeniden deneyin ya da kendiniz yazın.
      </Alert>
    );
  }
  if (written?.outcome === 'ready' && !written.current) {
    return (
      <Alert severity="info" sx={{ mb: 1.5 }}>
        Bu arada kampanya değiştiği için yeni metin kullanılmadı.
      </Alert>
    );
  }
  const problems = written?.outcome === 'faulty' ? written.problems : last?.status === 'failed' ? last.problems : [];
  if (problems.length === 0) return null;
  return (
    <Alert severity="error" sx={{ mb: 1.5 }}>
      Bu metin bu hâliyle gönderilemez. Düzeltip kaydedin.
      <ul style={{ margin: '4px 0 0', paddingLeft: 20 }}>
        {problems.map((p) => (
          <li key={p.code}>{p.text}</li>
        ))}
      </ul>
    </Alert>
  );
}
