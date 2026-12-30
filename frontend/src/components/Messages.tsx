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
import { useCallback, useEffect, useRef, useState } from 'react';

import { api, ApiError, type Campaign, type Catalog, type Channel, generate, type Text, type Written } from '../api';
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

/** What the last call for a text ended with. */
interface Result {
  written?: Written;
  error?: unknown;
  /** The newest version there was before it. */
  before: number;
  /** The version of the audience it was made for. */
  audience: number | undefined;
}

/**
 * Whether the campaign, as it is loaded now, says more about a text than the
 * call did: the audience is another one, the server is writing the text, or a
 * call that lost its connection has become a text after all.
 */
function over({ written, error, before, audience }: Result, campaign: Campaign, last: Text | null): boolean {
  if (last?.status === 'generating') return true;
  // That a text came too late for a change is said after the change.
  if (audience !== campaign.version) return !(written?.outcome === 'ready' && !written.current);
  const lost = error !== undefined && !(error instanceof ApiError && error.code !== 'cut_off');
  return lost && (last?.version ?? 0) > before;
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
  onTyped: tell,
  onChange,
}: {
  campaign: Campaign;
  channels: Channel[];
  /** A phrase of the brief waits for a decision, and a text for it. */
  waits: boolean;
  catalog: Catalog | undefined;
  /** Says whether something is typed into a text and not saved. */
  onTyped: (channel: Channel, is: boolean) => void;
  /** Loads the campaign again, and is over when it is here. */
  onChange: () => Promise<void>;
}) {
  const [drafts, setDrafts] = useState<Partial<Record<Channel, Draft>>>({});
  const [results, setResults] = useState<Partial<Record<Channel, Result>>>({});
  const [asking, setAsking] = useState<Channel[]>();
  // Where somebody has typed something and not saved it.
  const typed = useRef<Partial<Record<Channel, boolean>>>({});
  const onTyped = useCallback(
    (channel: Channel, is: boolean) => {
      typed.current[channel] = is;
      tell(channel, is);
    },
    [tell],
  );
  // The server writes on when the page is closed; only the listening stops.
  const stop = useRef(new AbortController());
  useEffect(() => {
    const listening = new AbortController();
    stop.current = listening;
    return () => listening.abort();
  }, []);

  const current = (channel: Channel) => campaign.texts[channel]?.current ?? null;
  const last = (channel: Channel) => campaign.texts[channel]?.last ?? null;
  // Written by another page, or by this one before it was loaded again.
  const elsewhere = channels.some((c) => !drafts[c] && last(c)?.status === 'generating');
  useEffect(() => {
    if (!elsewhere) return;
    let gone = false;
    let timer: ReturnType<typeof setTimeout>;
    // The next question waits for the answer: a new one takes the place of
    // one that is under way, and with a slow server none would ever come.
    const wait = () => {
      timer = setTimeout(() => {
        void onChange().then(() => {
          if (!gone) wait();
        });
      }, 2000);
    };
    wait();
    return () => {
      gone = true;
      clearTimeout(timer);
    };
  }, [elsewhere, onChange]);
  const outdated = channels.filter((c) => {
    const result = results[c];
    return !drafts[c] && result && over(result, campaign, last(c));
  });
  if (outdated.length > 0) setResults((r) => ({ ...r, ...Object.fromEntries(outdated.map((c) => [c, undefined])) }));

  const needed = channels.filter((c) => {
    const text = current(c);
    return !text || text.stale;
  });

  const write = async (channel: Channel) => {
    const signal = stop.current.signal;
    const about = { before: last(channel)?.version ?? 0, audience: campaign.version };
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
            setResults((r) => ({ ...r, [channel]: { written: event.written, ...about } }));
          }
        },
        signal,
      );
    } catch (error) {
      if (!signal.aborted) setResults((r) => ({ ...r, [channel]: { error, ...about } }));
    }
    if (signal.aborted) return;
    // What arrived stays until the text of the server is here.
    await onChange();
    setDrafts((d) => ({ ...d, [channel]: undefined }));
  };

  const ask = (some: Channel[]) => {
    // What a person wrote is not written over without a word, saved or not.
    if (some.some((c) => current(c)?.origin === 'human' || typed.current[c])) setAsking(some);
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
          <Typography color="textSecondary">Önce karar bekleyen ifadeye karar verin.</Typography>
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
            waits={waits}
            catalog={catalog}
            onTyped={onTyped}
            onRewrite={() => ask([channel])}
            onSaved={() => {
              setResults((r) => ({ ...r, [channel]: undefined }));
              return onChange();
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

/** The message as one customer gets it: with a name, and with what is put under every message. */
export function Preview({
  channel,
  subject,
  body,
  text,
}: {
  channel: Channel;
  subject: string;
  body: string;
  text: Catalog['text'];
}) {
  if (body.trim() === '') return null;
  const named = (s: string) => s.replaceAll(text.first_name, 'Ayşe');
  return (
    <Box sx={{ mt: 1.5 }}>
      <Typography variant="body2" color="textSecondary">
        Ayşe adlı bir müşteri şunu alır:
      </Typography>
      <Box sx={{ overflowWrap: 'anywhere', borderLeft: 3, borderColor: 'divider', pl: 1.5, mt: 0.5 }}>
        {channel === 'email' && <Typography sx={{ fontWeight: 600 }}>{named(subject)}</Typography>}
        <Typography sx={{ whiteSpace: 'pre-wrap' }}>
          {named(body) + (channel === 'sms' ? text.opt_out : text.store)}
        </Typography>
      </Box>
    </Box>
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

function Editor({
  campaign,
  channel,
  text,
  focus,
  catalog,
  onTyped,
  onSaved,
}: {
  campaign: number;
  channel: Channel;
  text: typeof EMPTY;
  /** Takes the keyboard when it appears. */
  focus: boolean;
  catalog: Catalog | undefined;
  onTyped: (channel: Channel, is: boolean) => void;
  /** Loads the new version, and is over when it is here. */
  onSaved: () => Promise<void>;
}) {
  const [subject, setSubject] = useState(text.subject);
  const [body, setBody] = useState(text.body);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<unknown>();
  const changed = subject !== text.subject || body !== text.body;
  useEffect(() => {
    onTyped(channel, changed);
    return () => onTyped(channel, false);
  }, [onTyped, channel, changed]);

  const save = async () => {
    setSaving(true);
    setError(undefined);
    try {
      await api.setText(campaign, channel, subject, body);
      await onSaved();
    } catch (e) {
      setError(e);
    }
    setSaving(false);
  };

  // Until the new version is here: it takes the place of this form, and what
  // is typed in the meantime would be gone.
  const slotProps = { htmlInput: { readOnly: saving } };

  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        // Enter sends a form without a button as well, and a text that is
        // saved is one that a person wrote, for the audience as it is now.
        if (changed && !saving) void save();
      }}
    >
      {/* They are about the text that is saved, and say nothing about one that is being typed. */}
      {text.warnings.length > 0 && !changed && (
        <Alert severity="warning" role="note" sx={{ mb: 2 }}>
          <Box component="ul" sx={{ m: 0, pl: 2 }} aria-label={`${CHANNEL[channel]}: dikkat edilecekler`}>
            {text.warnings.map((w) => (
              <li key={w.code + w.value}>{w.text}</li>
            ))}
          </Box>
        </Alert>
      )}
      {channel === 'email' && (
        <TextField
          label="Konu"
          value={subject}
          onChange={(e) => setSubject(e.target.value)}
          fullWidth
          size="small"
          slotProps={slotProps}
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
        autoFocus={focus}
        slotProps={slotProps}
      />
      <Stack direction="row" sx={{ mt: 1, alignItems: 'center', gap: 2, flexWrap: 'wrap' }}>
        <Counter channel={channel} subject={subject} body={body} text={catalog?.text} />
        {text.parts !== undefined && !changed && (
          <Typography variant="body2" color="textSecondary">
            {text.parts} SMS olarak ücretlenir
          </Typography>
        )}
        {changed && (
          <Stack direction="row" spacing={1} sx={{ ml: 'auto' }}>
            <Button
              size="small"
              disabled={saving}
              onClick={() => {
                setSubject(text.subject);
                setBody(text.body);
              }}
            >
              Vazgeç
            </Button>
            <Button type="submit" variant="outlined" size="small" disabled={saving}>
              Metni kaydet
            </Button>
          </Stack>
        )}
      </Stack>
      {catalog && <Preview channel={channel} subject={subject} body={body} text={catalog.text} />}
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
