import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Checkbox from '@mui/material/Checkbox';
import FormControlLabel from '@mui/material/FormControlLabel';
import LinearProgress from '@mui/material/LinearProgress';
import Paper from '@mui/material/Paper';
import Stack from '@mui/material/Stack';
import TextField from '@mui/material/TextField';
import Typography from '@mui/material/Typography';
import { useCallback, useEffect, useState } from 'react';
import { useLocation, useNavigate } from 'react-router';

import {
  api,
  type Audience,
  type Campaign,
  type Catalog,
  type Channel,
  CHANNELS,
  type Reach,
  readBrief,
  type Reading,
  readingOf,
  type Review,
} from '../api';
import { AnnotatedBrief } from '../components/AnnotatedBrief';
import { Conditions } from '../components/Conditions';
import { Failure } from '../components/Failure';
import { Hidden } from '../components/Hidden';
import { Messages, Preview } from '../components/Messages';
import { Phrases } from '../components/Phrases';
import { ReviewDialog } from '../components/ReviewDialog';
import { Tracking } from '../components/Tracking';
import { type Loaded, useLoaded } from '../useLoaded';
import { CHANNEL, count, messages } from '../words';

/** One campaign, from its brief to its last message. */
export function CampaignPage({ id }: { id: number }) {
  const { value: campaign, error, reload } = useLoaded((signal) => api.read(id, signal), String(id));
  const { value: catalog, error: noCatalog } = useLoaded(api.catalog, 'catalog');
  const [approved, setApproved] = useState(false);
  if (!campaign)
    return error === undefined ? <LinearProgress aria-label="Kampanya yükleniyor" /> : <Failure error={error} />;
  return (
    <Stack spacing={5}>
      <title>{`${campaign.brief.slice(0, 60)} | Kampanyalar`}</title>
      <Failure error={error ?? noCatalog} />
      {/* Approved is approved, also when the campaign could not be loaded again after it. */}
      {campaign.status === 'draft' && !approved ? (
        <DraftCampaign
          campaign={campaign}
          catalog={catalog}
          onChange={reload}
          onApproved={() => {
            setApproved(true);
            void reload();
          }}
        />
      ) : (
        <SentCampaign campaign={campaign} catalog={catalog} approved={approved} onEnd={reload} />
      )}
    </Stack>
  );
}

function SentCampaign({
  campaign,
  catalog,
  approved,
  onEnd,
}: {
  campaign: Campaign;
  catalog: Catalog | undefined;
  /** It was approved on this page, just now. */
  approved: boolean;
  onEnd: () => Promise<void>;
}) {
  return (
    <>
      <Hidden component="h1">Kampanya {campaign.id}</Hidden>
      <AnnotatedBrief brief={campaign.brief} phrases={campaign.audience?.criteria ?? []} />
      <Tracking id={campaign.id} focus={approved} onEnd={onEnd} />
      <Box component="section" aria-labelledby="who">
        <Typography variant="h2" id="who" sx={{ mb: 1 }}>
          Kitle
        </Typography>
        <Typography sx={{ whiteSpace: 'pre-line' }}>{campaign.rule}</Typography>
      </Box>
      <Box component="section" aria-labelledby="what">
        <Typography variant="h2" id="what" sx={{ mb: 1 }}>
          Mesajlar
        </Typography>
        <Stack spacing={2}>
          {CHANNELS.filter((c) => campaign.audience?.channels.includes(c)).map((c) => (
            <Box key={c}>
              <Typography variant="h3">{CHANNEL[c]}</Typography>
              {catalog ? (
                <Preview
                  channel={c}
                  subject={campaign.texts[c]?.current?.subject ?? ''}
                  body={campaign.texts[c]?.current?.body ?? ''}
                  text={catalog.text}
                />
              ) : (
                <Typography sx={{ whiteSpace: 'pre-wrap' }}>{campaign.texts[c]?.current?.body}</Typography>
              )}
            </Box>
          ))}
        </Stack>
      </Box>
    </>
  );
}

function DraftCampaign({
  campaign,
  catalog,
  onChange,
  onApproved,
}: {
  campaign: Campaign;
  catalog: Catalog | undefined;
  onChange: () => Promise<void>;
  onApproved: () => void;
}) {
  // The list opens this page and asks for the first reading. It is asked for
  // once, also when the page is loaded again. One that is under way, from an
  // earlier visit of this page, is waited for.
  const location = useLocation();
  const navigate = useNavigate();
  const wanted = (location.state as { read?: boolean } | null)?.read === true && !campaign.audience;
  const [reading, setReading] = useState<Reading>();
  const [asking, setAsking] = useState(() => wanted || readingOf(campaign.id) !== undefined);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();
  const audience = campaign.audience;
  // The numbers are those of one version of the rule. With no rule there is nobody to count.
  const reach = useLoaded(
    (signal) =>
      audience && ruled(audience) && !campaign.rule_problem
        ? api.reach(campaign.id, signal)
        : Promise.resolve(undefined),
    `${campaign.id}/${campaign.version ?? 0}`,
  );

  const finish = useCallback(
    (answer: Promise<Reading>) =>
      answer
        .then(
          (r) => setReading(r),
          (e: unknown) => setError(e),
        )
        .then(onChange)
        .then(() => setAsking(false)),
    [onChange],
  );
  const read = (fresh: boolean) => {
    setAsking(true);
    setError(undefined);
    setReading(undefined);
    return finish(readBrief(campaign.id, fresh));
  };

  useEffect(() => {
    const under = readingOf(campaign.id);
    if (!wanted && !under) return;
    if (wanted) void navigate('.', { replace: true, state: null });
    void finish(under ?? readBrief(campaign.id, false));
  }, [wanted, navigate, finish, campaign.id]);

  // What is changed on the page and not saved. A new reading would throw it
  // away, and an approval would send something else than what is seen here.
  const [typed, setTyped] = useState<Partial<Record<Channel | 'rule' | 'brief', boolean>>>({});
  const onTyped = useCallback((what: Channel | 'rule' | 'brief', is: boolean) => {
    setTyped((t) => ({ ...t, [what]: is }));
  }, []);
  const onRuleTyped = useCallback((is: boolean) => onTyped('rule', is), [onTyped]);
  const onBriefTyped = useCallback((is: boolean) => onTyped('brief', is), [onTyped]);
  const below = typed.rule === true || CHANNELS.some((c) => typed[c]);
  const unsaved = below || typed.brief === true;

  const change = async (what: () => Promise<unknown>) => {
    setBusy(true);
    setError(undefined);
    try {
      await what();
    } catch (e) {
      setError(e);
    }
    await onChange();
    setBusy(false);
  };

  return (
    <>
      <Box component="section" aria-label="Brief">
        <Brief
          campaign={campaign}
          disabled={asking || busy}
          unsaved={below}
          onTyped={onBriefTyped}
          onRead={() => void read(audience !== undefined)}
          onSave={async (brief) => {
            // From the first click on, so that a second one asks for nothing.
            setBusy(true);
            try {
              await api.setBrief(campaign.id, brief);
            } finally {
              setBusy(false);
            }
            await read(false);
          }}
        />
        {asking && (
          <Box sx={{ mt: 2 }} role="status">
            <Typography sx={{ mb: 1 }}>Brief okunuyor. Bu bir dakikayı bulabilir.</Typography>
            <LinearProgress aria-label="Brief okunuyor" />
          </Box>
        )}
        <Failure error={error} onClose={() => setError(undefined)} />
        {reading && !asking && <WhatCameOut reading={reading} />}
      </Box>
      {audience && !asking && (
        <>
          <Who
            campaign={campaign}
            audience={audience}
            reach={reach}
            catalog={catalog}
            busy={busy}
            typed={typed.rule === true}
            onTyped={onRuleTyped}
            onChange={(what) => void change(what)}
          />
          {ruled(audience) && (
            <>
              <Box component="section" aria-label="Mesajlar">
                <Messages
                  campaign={campaign}
                  channels={audience.channels}
                  waits={audience.criteria.some((p) => p.open)}
                  catalog={catalog}
                  onTyped={onTyped}
                  onChange={onChange}
                />
              </Box>
              <Approval
                campaign={campaign}
                audience={audience}
                unsaved={unsaved}
                everybody={audience.segment.scope === 'everyone' || reach.value?.everyone === true}
                onRefused={() => void reach.reload()}
                onApproved={onApproved}
              />
            </>
          )}
        </>
      )}
    </>
  );
}

const ruled = (audience: Audience) => audience.segment.scope === 'everyone' || !!audience.segment.rule;

/** What has to be done before the page may begin again or send. */
const UNSAVED = 'Önce değişikliği kaydedin ya da vazgeçin.';

function Brief({
  campaign,
  disabled,
  unsaved,
  onTyped,
  onRead,
  onSave,
}: {
  campaign: Campaign;
  disabled: boolean;
  /** Something below the brief is changed and not saved. */
  unsaved: boolean;
  /** Says whether another brief is written here and not read yet. */
  onTyped: (is: boolean) => void;
  onRead: () => void;
  onSave: (brief: string) => Promise<void>;
}) {
  const [editing, setEditing] = useState<string>();
  const [error, setError] = useState<unknown>();
  const changed = editing !== undefined && editing.trim() !== campaign.brief;
  useEffect(() => {
    onTyped(changed);
    return () => onTyped(false);
  }, [onTyped, changed]);
  if (editing === undefined) {
    return (
      <>
        <Hidden component="h1">Kampanya {campaign.id}</Hidden>
        <AnnotatedBrief brief={campaign.brief} phrases={campaign.audience?.criteria ?? []} />
        <Stack direction="row" spacing={1} sx={{ mt: 1.5, alignItems: 'center' }}>
          <Button size="small" disabled={disabled || unsaved} onClick={() => setEditing(campaign.brief)}>
            Brief&apos;i değiştir
          </Button>
          <Button
            size="small"
            variant={campaign.audience ? 'text' : 'contained'}
            disabled={disabled || unsaved}
            onClick={onRead}
          >
            {campaign.audience ? 'Yeniden okut' : 'Kitleyi bul'}
          </Button>
          {unsaved && (
            <Typography variant="body2" color="textSecondary">
              {UNSAVED}
            </Typography>
          )}
        </Stack>
      </>
    );
  }
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        setError(undefined);
        onSave(editing).then(
          () => setEditing(undefined),
          (e: unknown) => setError(e),
        );
      }}
    >
      <TextField
        label="Brief"
        value={editing}
        onChange={(e) => setEditing(e.target.value)}
        multiline
        minRows={2}
        fullWidth
        autoFocus
        sx={{ bgcolor: 'background.paper' }}
        helperText="Başka bir brief, kitleyi ve metinleri baştan başlatır."
        slotProps={{ input: { sx: { fontSize: '1.25rem', lineHeight: 1.6 } } }}
      />
      <Failure error={error} />
      <Stack direction="row" spacing={1} sx={{ mt: 1.5, alignItems: 'center' }}>
        <Button type="submit" variant="contained" disabled={disabled || unsaved || editing.trim() === '' || !changed}>
          Kitleyi bul
        </Button>
        <Button disabled={disabled} onClick={() => setEditing(undefined)}>
          Vazgeç
        </Button>
        {unsaved && (
          <Typography variant="body2" color="textSecondary">
            {UNSAVED}
          </Typography>
        )}
      </Stack>
    </form>
  );
}

/** What to do when a reading gave no audience that can be used as it is. */
function WhatCameOut({ reading }: { reading: Reading }) {
  if (!reading.current && (reading.outcome === 'ready' || reading.outcome === 'needs_decision')) {
    return (
      <Alert severity="info" sx={{ mt: 2 }}>
        Bu arada kampanya değiştiği için okunan kitle kullanılmadı.
      </Alert>
    );
  }
  const said = {
    ready: undefined,
    needs_decision: undefined,
    no_audience: undefined, // the part about the audience says it, also when the page is opened later
    refused: "Claude bu brief'i okumayı reddetti. Brief'i başka sözlerle yazın.",
    unusable: "Bu brief'ten geçerli bir kural çıkmadı. Yeniden okutun ya da brief'i daha açık yazın.",
    failed: 'Cevap yarıda kaldı. Yeniden okutun.',
  }[reading.outcome];
  if (!said) return null;
  return (
    <Alert severity="error" sx={{ mt: 2 }}>
      {said}
    </Alert>
  );
}

function Who({
  campaign,
  audience,
  reach: { value: reach, error },
  catalog,
  busy,
  typed,
  onTyped,
  onChange,
}: {
  campaign: Campaign;
  audience: Audience;
  reach: Loaded<Reach | undefined>;
  catalog: Catalog | undefined;
  busy: boolean;
  /** The rule is changed and not saved. */
  typed: boolean;
  onTyped: (is: boolean) => void;
  onChange: (what: () => Promise<unknown>) => void;
}) {
  const version = campaign.version ?? 0;
  // The version somebody has saved over.
  const [saved, setSaved] = useState<number>();
  const hasRule = ruled(audience);
  const open = audience.criteria.filter((p) => p.open).length;
  // Those about a condition stand next to it.
  const conditions = audience.segment.rule?.conditions ?? [];
  const warnings = audience.warnings.filter((w) => !conditions.some((c) => c.id === w.condition_id));

  return (
    <Box component="section" aria-labelledby="audience">
      <Stack direction="row" sx={{ alignItems: 'baseline', gap: 2, mb: 2, flexWrap: 'wrap' }}>
        <Typography variant="h2" id="audience">
          Kitle
        </Typography>
        {reach && (
          <Typography>
            {reach.matched === 0
              ? 'Bu kurala uyan müşteri yok.'
              : `${count(reach.matched)} müşteri. ${messages({ sms: reach.channels.sms?.sending, email: reach.channels.email?.sending }) || 'Hiç mesaj'} gidebilir.`}
          </Typography>
        )}
      </Stack>
      <Failure error={error} />
      {campaign.rule_problem && (
        <Alert severity="error" sx={{ mb: 2 }}>
          Bu kampanyanın kuralı artık geçerli değil. Brief&apos;i yeniden okutun.
        </Alert>
      )}
      {!hasRule && open === 0 && (
        <Alert severity="warning" sx={{ mb: 2 }}>
          Brief kime gönderileceğini söylemiyor. Brief&apos;e kitleyi ekleyin, örneğin bir şehir ya da üyelik seviyesi.
        </Alert>
      )}
      {open > 0 && (
        <Alert severity="error" sx={{ mb: 2 }}>
          {open === 1 ? 'Bir ifade' : `${count(open)} ifade`} sizden karar bekliyor. Brief&apos;i değiştirin ya da o
          ifade olmadan devam edin.
          {/* Another version of the audience begins the form again, and what is in it would be gone. */}
          {typed && ' Önce kuraldaki değişikliği kaydedin ya da vazgeçin.'}
        </Alert>
      )}
      {reach && <Unreachable reach={reach} />}
      <Box sx={{ display: 'grid', gap: 4, gridTemplateColumns: { xs: '1fr', md: '1fr 1fr' }, alignItems: 'start' }}>
        <Phrases
          audience={audience}
          busy={busy || typed}
          onDrop={(index) => {
            setSaved(undefined);
            onChange(() => api.dropPhrase(campaign.id, index, version));
          }}
        />
        <Paper sx={{ p: 2.5 }}>
          {audience.segment.scope === 'everyone' && <Typography sx={{ mb: 2 }}>{audience.rule}</Typography>}
          {hasRule ? (
            <Conditions
              // Begins again with every version of the audience.
              key={version}
              audience={audience}
              reach={reach}
              catalog={catalog}
              focus={saved !== undefined && saved !== version}
              busy={busy}
              onTyped={onTyped}
              onSave={(edit) => {
                setSaved(version);
                onChange(() => api.setSegment(campaign.id, edit.segment, edit.channels, edit.offer));
              }}
            />
          ) : (
            <Typography>Henüz kural yok.</Typography>
          )}
          {warnings.length > 0 && (
            <Box component="ul" sx={{ mb: 0, pl: 2.5 }} aria-label="Dikkat edilecekler">
              {warnings.map((w, i) => (
                <li key={i}>{w.text}</li>
              ))}
            </Box>
          )}
        </Paper>
      </Box>
    </Box>
  );
}

/** Why some of the audience get no message. */
function Unreachable({ reach }: { reach: NonNullable<Awaited<ReturnType<typeof api.reach>>> }) {
  const lines = CHANNELS.flatMap((channel) => {
    const n = reach.channels[channel];
    if (!n || n.matched === n.sending) return [];
    const why = [
      n.no_consent > 0 && `${count(n.no_consent)} kişinin izni yok`,
      n.no_address > 0 && `${count(n.no_address)} kişinin adresi yok`,
      n.duplicate > 0 && `${count(n.duplicate)} kişi adresini başka biriyle paylaşıyor`,
    ].filter(Boolean);
    return [`${CHANNEL[channel]}: ${why.join(', ')}.`];
  });
  return lines.length === 0 ? null : (
    <Box sx={{ mb: 2 }}>
      {lines.map((l) => (
        <Typography key={l} variant="body2" color="textSecondary">
          {l}
        </Typography>
      ))}
    </Box>
  );
}

function Approval({
  campaign,
  audience,
  unsaved,
  everybody,
  onRefused,
  onApproved,
}: {
  campaign: Campaign;
  audience: Audience;
  unsaved: boolean;
  /** The audience is every customer: by its scope, or because the rule leaves nobody out. */
  everybody: boolean;
  /** The customers can be others than when they were counted, and then everybody needs the word. */
  onRefused: () => void;
  onApproved: () => void;
}) {
  const [review, setReview] = useState<Review>();
  const [everyone, setEveryone] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>();

  const missing = audience.channels.filter((c) => !campaign.texts[c]?.current).map((c) => CHANNEL[c]);
  const why = audience.criteria.some((p) => p.open)
    ? 'Önce karar bekleyen ifadeye karar verin.'
    : missing.length > 0
      ? `Önce ${missing.join(' ve ')} metnini yazdırın.`
      : unsaved
        ? UNSAVED
        : undefined;

  const open = async () => {
    setBusy(true);
    setError(undefined);
    try {
      setReview(await api.review(campaign.id, everybody && everyone));
    } catch (e) {
      setReview(undefined);
      setError(e);
      onRefused();
    }
    setBusy(false);
  };

  return (
    <Box component="section" aria-labelledby="approval">
      <Typography variant="h2" id="approval" sx={{ mb: 1 }}>
        Gönderim
      </Typography>
      <Typography sx={{ mb: 1.5 }}>
        Önce kimin hangi mesajı alacağını görürsünüz. Siz onaylamadan hiçbir şey gönderilmez.
      </Typography>
      {everybody && (
        <Box>
          <FormControlLabel
            control={<Checkbox checked={everyone} onChange={(e) => setEveryone(e.target.checked)} />}
            label="Kitle bütün müşteriler, bunu istiyorum"
          />
        </Box>
      )}
      <Stack direction="row" sx={{ gap: 2, alignItems: 'center', flexWrap: 'wrap' }}>
        <Button
          variant="contained"
          disabled={busy || why !== undefined || (everybody && !everyone)}
          onClick={() => void open()}
        >
          Önizle ve onayla
        </Button>
        {why && <Typography color="textSecondary">{why}</Typography>}
      </Stack>
      <Failure error={error} onClose={() => setError(undefined)} />
      {review && (
        <ReviewDialog
          // Another review is another decision: nothing stays ticked.
          key={review.id}
          campaign={campaign.id}
          review={review}
          onAgain={() => void open()}
          onClose={() => setReview(undefined)}
          onApproved={onApproved}
        />
      )}
    </Box>
  );
}
