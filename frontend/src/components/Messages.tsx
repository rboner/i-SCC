import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Dialog from '@mui/material/Dialog';
import DialogActions from '@mui/material/DialogActions';
import DialogContent from '@mui/material/DialogContent';
import DialogContentText from '@mui/material/DialogContentText';
import DialogTitle from '@mui/material/DialogTitle';
import Paper from '@mui/material/Paper';
import Stack from '@mui/material/Stack';
import TextField from '@mui/material/TextField';
import Typography from '@mui/material/Typography';
import { useEffect, useRef, useState } from 'react';

import { api, type Campaign, type Catalog, type Channel, generate, type Text, type Written } from '../api';
import { CHANNEL, explain } from '../words';
import { Counter } from './Counter';
import { Failure } from './Failure';
import { Hidden } from './Hidden';

/** What a text is made of while it is written. */
interface Draft {
  subject: string;
  body: string;
  /** Why the text is written again. */
  reasons: string[];
}

/**
 * The texts of a campaign, side by side. One button has every text written
 * that is missing, failed, or was written for another audience.
 */
export function Messages({
  campaign,
  channels,
  waits,
  catalog,
  onChange,
}: {
  campaign: Campaign;
  channels: Channel[];
  /** A phrase of the brief waits for a decision, and a text for it. */
  waits: boolean;
  catalog: Catalog | undefined;
  /** Loads the campaign again, and is over when it is here. */
  onChange: () => Promise<void>;
}) {
  const [drafts, setDrafts] = useState<Partial<Record<Channel, Draft>>>({});
  const [results, setResults] = useState<Partial<Record<Channel, { written?: Written; error?: unknown }>>>({});
  const [asking, setAsking] = useState<Channel[]>();
  // The server writes on when the page is closed; only the listening stops.
  const stop = useRef(new AbortController());
  useEffect(() => {
    const listening = new AbortController();
    stop.current = listening;
    return () => listening.abort();
  }, []);

  const current = (channel: Channel) => campaign.texts[channel]?.current ?? null;
  const last = (channel: Channel) => campaign.texts[channel]?.last ?? null;
  const elsewhere = channels.some((c) => !drafts[c] && last(c)?.status === 'generating');
  // Written by another page, or by this one before it was loaded again.
  useEffect(() => {
    if (!elsewhere) return;
    const timer = setInterval(() => void onChange(), 2000);
    return () => clearInterval(timer);
  }, [elsewhere, onChange]);

  const needed = channels.filter((c) => {
    const text = current(c);
    return !text || text.stale;
  });

  const write = async (channel: Channel) => {
    const signal = stop.current.signal;
    setResults((r) => ({ ...r, [channel]: undefined }));
    setDrafts((d) => ({ ...d, [channel]: { subject: '', body: '', reasons: [] } }));
    try {
      await generate(
        campaign.id,
        channel,
        (event) => {
          if (signal.aborted) return;
          if (event.kind === 'delta') {
            setDrafts((d) => {
              const draft = d[channel];
              return draft ? { ...d, [channel]: { ...draft, [event.field]: draft[event.field] + event.text } } : d;
            });
          } else if (event.kind === 'repair') {
            setDrafts((d) => ({ ...d, [channel]: { subject: '', body: '', reasons: event.reasons } }));
          } else {
            setResults((r) => ({ ...r, [channel]: { written: event.written } }));
          }
        },
        signal,
      );
    } catch (error) {
      if (!signal.aborted) setResults((r) => ({ ...r, [channel]: { error } }));
    }
    if (signal.aborted) return;
    // What arrived stays until the text of the server is here.
    await onChange();
    setDrafts((d) => ({ ...d, [channel]: undefined }));
  };

  const ask = (some: Channel[]) => {
    // What a person wrote is not written over without a word.
    if (some.some((c) => current(c)?.origin === 'human')) setAsking(some);
    else some.forEach((c) => void write(c));
  };
  const busy = channels.some((c) => drafts[c] !== undefined) || elsewhere;

  return (
    <>
      <Stack direction="row" sx={{ alignItems: 'center', gap: 2, mb: 2, flexWrap: 'wrap' }}>
        <Typography variant="h2">Mesajlar</Typography>
        {needed.length > 0 && (
          <Button variant="contained" disabled={busy || waits} onClick={() => ask(needed)}>
            {needed.some((c) => current(c) ?? last(c)) ? 'Eksik ve eski metinleri yazdır' : 'Metinleri yazdır'}
          </Button>
        )}
        {needed.length > 0 && waits && (
          <Typography color="text.secondary">Önce karar bekleyen ifadeye karar verin.</Typography>
        )}
      </Stack>
      <Box sx={{ display: 'grid', gap: 3, gridTemplateColumns: { xs: '1fr', md: `repeat(${channels.length}, 1fr)` } }}>
        {channels.map((channel) => (
          <Message
            key={channel}
            campaign={campaign.id}
            channel={channel}
            current={current(channel)}
            last={last(channel)}
            draft={drafts[channel]}
            result={results[channel]}
            catalog={catalog}
            onRewrite={() => ask([channel])}
            onSaved={() => {
              setResults((r) => ({ ...r, [channel]: undefined }));
              void onChange();
            }}
          />
        ))}
      </Box>
      <Dialog open={asking !== undefined} onClose={() => setAsking(undefined)}>
        <DialogTitle>Kendi yazdığınız metnin yerine yenisi yazılsın mı?</DialogTitle>
        <DialogContent>
          <DialogContentText>{asking?.map((c) => CHANNEL[c]).join(' ve ')} metni baştan yazılacak.</DialogContentText>
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setAsking(undefined)}>Benimki kalsın</Button>
          <Button
            variant="contained"
            onClick={() => {
              asking?.forEach((c) => void write(c));
              setAsking(undefined);
            }}
          >
            Yenisini yazdır
          </Button>
        </DialogActions>
      </Dialog>
    </>
  );
}

function Message({
  campaign,
  channel,
  current,
  last,
  draft,
  result,
  catalog,
  onRewrite,
  onSaved,
}: {
  campaign: number;
  channel: Channel;
  current: Text | null;
  last: Text | null;
  draft: Draft | undefined;
  result: { written?: Written; error?: unknown } | undefined;
  catalog: Catalog | undefined;
  onRewrite: () => void;
  onSaved: () => void;
}) {
  // A text that failed is shown to be corrected, when there is no other one
  // or when it has just been written.
  const failed =
    last?.status === 'failed' && last.body !== '' && (!current || last.version > current.version) ? last : null;
  const shown = failed ?? current;
  const generating = draft !== undefined || last?.status === 'generating';
  return (
    <Paper component="section" aria-label={CHANNEL[channel]} sx={{ p: 2.5 }}>
      <Stack direction="row" sx={{ alignItems: 'baseline', gap: 1, mb: 1.5 }}>
        <Typography variant="h3">{CHANNEL[channel]}</Typography>
        <Typography variant="body2" color="text.secondary">
          {!generating && shown && (shown.origin === 'human' ? 'sizin metniniz' : 'model yazdı')}
        </Typography>
        {current && !generating && (
          <Button size="small" onClick={onRewrite} sx={{ ml: 'auto' }}>
            Yeniden yazdır
          </Button>
        )}
      </Stack>
      {generating ? (
        <Writing draft={draft} channel={channel} />
      ) : (
        <>
          <Trouble result={result} last={last} />
          {current?.stale && !failed && (
            <Alert severity="warning" sx={{ mb: 1.5 }}>
              Bu metin başka bir kitle ya da teklif için yazıldı.
            </Alert>
          )}
          {shown ? (
            // Begins again with another version, and keeps what is typed until then.
            <Editor
              key={shown.version}
              campaign={campaign}
              channel={channel}
              text={shown}
              catalog={catalog}
              onSaved={onSaved}
            />
          ) : (
            <Typography color="text.secondary">Henüz metin yok.</Typography>
          )}
        </>
      )}
    </Paper>
  );
}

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
        <Typography color="text.secondary" sx={{ fontWeight: 600, mb: 1 }}>
          {draft.subject}
        </Typography>
      )}
      <Typography color="text.secondary" sx={{ whiteSpace: 'pre-wrap', minHeight: '6em' }}>
        {draft?.body || 'Yazılıyor…'}
      </Typography>
      {/* Not the letters one by one, which nobody could listen to. */}
      <Hidden role="status">{CHANNEL[channel]} metni yazılıyor</Hidden>
    </Box>
  );
}

/** The message as one customer gets it: with a name, and with what is put under every message. */
export function Preview({ channel, body, text }: { channel: Channel; body: string; text: Catalog['text'] }) {
  if (body.trim() === '') return null;
  return (
    <Box sx={{ mt: 1.5 }}>
      <Typography variant="body2" color="text.secondary">
        Ayşe adlı bir müşteri şunu alır:
      </Typography>
      <Typography
        sx={{
          whiteSpace: 'pre-wrap',
          overflowWrap: 'anywhere',
          borderLeft: 3,
          borderColor: 'divider',
          pl: 1.5,
          mt: 0.5,
        }}
      >
        {body.replaceAll(text.first_name, 'Ayşe') + (channel === 'sms' ? text.opt_out : text.store)}
      </Typography>
    </Box>
  );
}

function Trouble({ result, last }: { result: { written?: Written; error?: unknown } | undefined; last: Text | null }) {
  if (result?.error !== undefined) return <Failure error={result.error} />;
  const written = result?.written;
  if (written?.outcome === 'refused') {
    return (
      <Alert severity="error" sx={{ mb: 1.5 }}>
        Claude bu metni yazmayı reddetti. Brief&apos;i değiştirin ya da metni kendiniz yazın.
      </Alert>
    );
  }
  if (written?.outcome === 'failed') {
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

function Editor({
  campaign,
  channel,
  text,
  catalog,
  onSaved,
}: {
  campaign: number;
  channel: Channel;
  text: Text;
  catalog: Catalog | undefined;
  onSaved: () => void;
}) {
  const [subject, setSubject] = useState(text.subject);
  const [body, setBody] = useState(text.body);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<unknown>();
  const changed = subject !== text.subject || body !== text.body;

  const save = async () => {
    setSaving(true);
    setError(undefined);
    try {
      await api.setText(campaign, channel, subject, body);
      onSaved();
    } catch (e) {
      setError(e);
    }
    setSaving(false);
  };

  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        void save();
      }}
    >
      {channel === 'email' && (
        <TextField
          label="Konu"
          value={subject}
          onChange={(e) => setSubject(e.target.value)}
          fullWidth
          size="small"
          sx={{ mb: 2 }}
        />
      )}
      <TextField
        label={channel === 'sms' ? 'SMS metni' : 'E-posta metni'}
        value={body}
        onChange={(e) => setBody(e.target.value)}
        fullWidth
        multiline
        minRows={4}
      />
      <Stack direction="row" sx={{ mt: 1, alignItems: 'center', gap: 2, flexWrap: 'wrap' }}>
        <Counter channel={channel} subject={subject} body={body} text={catalog?.text} />
        {text.parts !== undefined && !changed && (
          <Typography variant="body2" color="text.secondary">
            {text.parts} SMS olarak ücretlenir
          </Typography>
        )}
        {changed && (
          <Button type="submit" variant="outlined" size="small" disabled={saving} sx={{ ml: 'auto' }}>
            Metni kaydet
          </Button>
        )}
      </Stack>
      {catalog && <Preview channel={channel} body={body} text={catalog.text} />}
      {text.warnings.map((w) => (
        <Typography key={w.code + w.value} variant="body2" sx={{ mt: 1 }}>
          {w.text}
        </Typography>
      ))}
      {error !== undefined && (
        <Alert severity="error" sx={{ mt: 1.5 }}>
          {explain(error).title}
          {explain(error).details.map((d) => (
            <Box key={d}>{d}</Box>
          ))}
        </Alert>
      )}
    </form>
  );
}
