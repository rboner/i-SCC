import Button from '@mui/material/Button';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import { useEffect, useState } from 'react';

import type { Audience, Catalog, Channel, Condition, Reach } from '../types/api';
import type { Edit } from '../types/page';
import { useKeyboard } from '../useKeyboard';
import { CHANNEL } from '../words';
import { ChannelChoice } from './ChannelChoice';
import { OfferFields } from './OfferFields';
import { OneCondition } from './OneCondition';

/**
 * The rule, its channels and the offer, to be corrected by hand. What can be
 * changed is the value of a condition; a condition can be taken out and none
 * can be added. Another audience is another brief.
 */
export function Conditions({
  audience,
  reach,
  catalog,
  typedIn,
  outdated,
  focus,
  busy,
  onTyped,
  onEdit,
  onGivenUp,
  onSave,
}: {
  audience: Audience;
  reach: Reach | undefined;
  catalog: Catalog | undefined;
  /** The channels whose text is typed and not saved. Without the channel it cannot be. */
  typedIn: Channel[];
  /** The campaign has another rule by now. This one can take its place as it is, or be given up. */
  outdated: boolean;
  /** Takes the keyboard when it appears: it was on the button of the form before this one. */
  focus: boolean;
  busy: boolean;
  /** Says whether something is changed and not saved. */
  onTyped: (is: boolean) => void;
  /** Something was changed, or changed back. */
  onEdit: () => void;
  /** What was changed is thrown away. */
  onGivenUp: () => void;
  onSave: (edit: Edit) => void;
}) {
  // Begins again with another audience: the page gives it the version as its key.
  const [conditions, setConditions] = useState(audience.segment.rule?.conditions ?? []);
  const [channels, setChannels] = useState(audience.channels);
  const [offer, setOffer] = useState(audience.offer);

  const edited =
    <T,>(set: (value: T) => void) =>
    (value: T) => {
      set(value);
      onEdit();
    };
  const changeConditions = edited(setConditions);

  const rule = audience.segment.rule;
  const edit: Edit = {
    segment: rule ? { ...audience.segment, rule: { ...rule, conditions } } : audience.segment,
    channels,
    offer,
  };
  const before: Edit = { segment: audience.segment, channels: audience.channels, offer: audience.offer };
  const changed = JSON.stringify(edit) !== JSON.stringify(before);
  const same = JSON.stringify(edit.segment) === JSON.stringify(before.segment);
  // One that was taken out before is not lost by this change.
  const losing = typedIn.filter((c) => audience.channels.includes(c) && !channels.includes(c)).map((c) => CHANNEL[c]);
  const wrong = channels.length === 0 || conditions.some((c) => !complete(c));

  useEffect(() => {
    onTyped(changed || outdated);
    return () => onTyped(false);
  }, [onTyped, changed, outdated]);
  const form = useKeyboard<HTMLFormElement>(focus);

  return (
    <form
      ref={form}
      // What is typed while the rule is on its way would be gone with the form.
      inert={busy}
      tabIndex={-1}
      aria-label="Kural, kanallar ve teklif"
      style={{ outline: 'none' }}
      onSubmit={(e) => {
        e.preventDefault();
        onSave(edit);
      }}
    >
      {conditions.length > 1 && (
        <Typography variant="body2" color="textSecondary" sx={{ mb: 1 }}>
          {rule?.match === 'any' ? 'Bu koşullardan biri yeter.' : 'Bu koşulların hepsi aranır.'}
        </Typography>
      )}
      <Stack spacing={2.5}>
        {conditions.map((condition) => (
          <OneCondition
            key={condition.id}
            condition={condition}
            audience={audience}
            // The number is one of the rule that is saved, and says nothing about another one.
            effect={same ? reach?.conditions[condition.id] : undefined}
            any={rule?.match === 'any' && conditions.length > 1}
            only={conditions.length === 1}
            catalog={catalog}
            onChange={(next) => changeConditions(conditions.map((c) => (c.id === next.id ? next : c)))}
            onRemove={() => changeConditions(conditions.filter((c) => c.id !== condition.id))}
          />
        ))}
        <ChannelChoice channels={channels} onChange={edited(setChannels)} />
        <OfferFields offer={offer} onChange={edited(setOffer)} />
        <Stack direction="row" spacing={1}>
          <Button
            type="submit"
            variant="outlined"
            disabled={!(changed || outdated) || wrong || losing.length > 0 || busy}
          >
            Değişikliği kaydet
          </Button>
          {(changed || outdated) && (
            <Button
              onClick={() => {
                setConditions(audience.segment.rule?.conditions ?? []);
                setChannels(audience.channels);
                setOffer(audience.offer);
                onGivenUp();
              }}
            >
              Vazgeç
            </Button>
          )}
          {changed && wrong && (
            <Typography color="textSecondary" sx={{ alignSelf: 'center' }}>
              {channels.length === 0 ? 'En az bir kanal seçin.' : 'Boş alan kalmamalı, gün ve adet en az 1 olmalı.'}
            </Typography>
          )}
          {losing.length > 0 && (
            <Typography color="textSecondary" sx={{ alignSelf: 'center' }}>
              Önce {losing.join(' ve ')} metnindeki değişikliği kaydedin ya da vazgeçin.
            </Typography>
          )}
        </Stack>
      </Stack>
    </form>
  );
}

function complete(c: Condition): boolean {
  if (c.type === 'attribute') return (c.values?.length ?? 0) > 0;
  if (c.type === 'number') return c.value !== undefined;
  // A condition that counts goes on counting: its field is not empty.
  if ('min_count' in c && !c.min_count) return false;
  return c.within_days !== undefined && c.within_days > 0;
}
