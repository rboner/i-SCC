import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Paper from '@mui/material/Paper';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useState } from 'react';

import { api } from '../api';
import type { Audience, Campaign, Catalog, Channel, Reach } from '../types/api';
import type { Loaded } from '../types/page';
import { useHeld } from '../useHeld';
import { count, messages, ruled } from '../words';
import { Conditions } from './Conditions';
import { Failure } from './Failure';
import { Phrases } from './Phrases';
import { Unreachable } from './Unreachable';

/** Who gets the campaign: the phrases of the brief next to the rule. */
export function Who({
  campaign,
  audience,
  reach: { value: reach, error },
  catalog,
  busy,
  typed,
  typedIn,
  onTyped,
  onGivenUp,
  onChange,
}: {
  campaign: Campaign;
  audience: Audience;
  reach: Loaded<Reach | undefined>;
  catalog: Catalog | undefined;
  busy: boolean;
  /** The rule is changed and not saved. */
  typed: boolean;
  /** The channels whose text is typed and not saved. */
  typedIn: Channel[];
  onTyped: (is: boolean) => void;
  onGivenUp: () => void;
  onChange: (what: () => Promise<unknown>) => void;
}) {
  const version = campaign.version ?? 0;
  // The version that was saved here. Its form takes the keyboard, and no later one.
  const [mine, setMine] = useState<number>();
  const { held, outdated, onEdit, onSaved, giveUp } = useHeld({ version, value: audience }, typed);
  const form = held ?? { version, value: audience };
  const hasRule = ruled(audience);
  const sending = messages({ sms: reach?.channels.sms?.sending, email: reach?.channels.email?.sending });
  const waiting = audience.criteria.filter((p) => p.open);
  const open = waiting.length;
  // Those about a condition stand next to it.
  const conditions = form.value.segment.rule?.conditions ?? [];
  const warnings = form.value.warnings.filter((w) => !conditions.some((c) => c.id === w.condition_id));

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
              : `${count(reach.matched)} müşteri. ${sending ? `${sending} gidebilir.` : 'Hiçbirine mesaj gidemez.'}`}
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
          {/* With the words, so that it is read out again when another phrase waits in the place of one. */}
          {open === 1 ? 'Bir ifade' : `${count(open)} ifade`} sizden karar bekliyor:{' '}
          {waiting.map((p) => `“${p.source_phrase}”`).join(', ')}. Brief&apos;i değiştirin ya da o ifade olmadan devam
          edin.
          {/* Another version of the audience begins the form again, and what is in it would be gone. */}
          {typed && ' Önce kuraldaki değişikliği kaydedin ya da vazgeçin.'}
        </Alert>
      )}
      {warnings.length > 0 && (
        // Not an announcement: it stands here from the beginning, and says what the review asks to accept.
        <Alert severity="warning" role="note" sx={{ mb: 2 }}>
          <Box component="ul" sx={{ m: 0, pl: 2 }} aria-label="Dikkat edilecekler">
            {warnings.map((w, i) => (
              <li key={i}>{w.text}</li>
            ))}
          </Box>
        </Alert>
      )}
      {reach && <Unreachable reach={reach} />}
      <Box sx={{ display: 'grid', gap: 4, gridTemplateColumns: { xs: '1fr', md: '1fr 1fr' }, alignItems: 'start' }}>
        <Phrases
          audience={audience}
          busy={busy || typed}
          onDrop={(index) => {
            onChange(() => api.dropPhrase(campaign.id, index, version));
          }}
        />
        <Paper sx={{ p: 2.5 }}>
          {form.value.segment.scope === 'everyone' && <Typography sx={{ mb: 2 }}>{form.value.rule}</Typography>}
          {held && (
            <Alert severity="info" sx={{ mb: 2 }}>
              Kaydedilen kural bu arada değişti. Yazdığınız burada duruyor, kaydederseniz onun yerine geçer.
            </Alert>
          )}
          {hasRule || held ? (
            <Conditions
              // Begins again with every version of the audience.
              key={form.version}
              audience={form.value}
              // The numbers are those of the rule that is saved.
              reach={held ? undefined : reach}
              catalog={catalog}
              typedIn={typedIn}
              outdated={outdated}
              focus={mine === form.version}
              busy={busy}
              onTyped={onTyped}
              onEdit={onEdit}
              onGivenUp={() => {
                giveUp();
                onGivenUp();
              }}
              onSave={(edit) => {
                onChange(async () => {
                  const answer = await api.setSegment(campaign.id, edit.segment, edit.channels, edit.offer);
                  setMine(answer.version);
                  onSaved(answer.version);
                });
              }}
            />
          ) : (
            <Typography>Henüz kural yok.</Typography>
          )}
        </Paper>
      </Box>
    </Box>
  );
}
