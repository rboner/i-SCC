import Alert from '@mui/material/Alert';
import Autocomplete from '@mui/material/Autocomplete';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Checkbox from '@mui/material/Checkbox';
import FormControlLabel from '@mui/material/FormControlLabel';
import FormGroup from '@mui/material/FormGroup';
import Stack from '@mui/material/Stack';
import TextField from '@mui/material/TextField';
import Typography from '@mui/material/Typography';
import { useEffect, useRef, useState } from 'react';

import {
  type Audience,
  type Catalog,
  type Channel,
  CHANNELS,
  type Condition,
  type Offer,
  type Reach,
  type Segment,
} from '../api';
import { CHANNEL, count } from '../words';

export interface Edit {
  segment: Segment;
  channels: Channel[];
  offer: Offer;
}

/**
 * The rule, its channels and the offer, to be corrected by hand. What can be
 * changed is the value of a condition; a condition can be taken out and none
 * can be added. Another audience is another brief.
 */
export function Conditions({
  audience,
  reach,
  catalog,
  focus,
  busy,
  onTyped,
  onSave,
}: {
  audience: Audience;
  reach: Reach | undefined;
  catalog: Catalog | undefined;
  /** Takes the keyboard when it appears: it was on the button of the form before this one. */
  focus: boolean;
  busy: boolean;
  /** Says whether something is changed and not saved. */
  onTyped: (is: boolean) => void;
  onSave: (edit: Edit) => void;
}) {
  // Begins again with another audience: the page gives it the version as its key.
  const [conditions, setConditions] = useState(audience.segment.rule?.conditions ?? []);
  const [channels, setChannels] = useState(audience.channels);
  const [offer, setOffer] = useState(audience.offer);

  const rule = audience.segment.rule;
  const edit: Edit = {
    segment: rule ? { ...audience.segment, rule: { ...rule, conditions } } : audience.segment,
    channels,
    offer,
  };
  const before: Edit = { segment: audience.segment, channels: audience.channels, offer: audience.offer };
  const changed = JSON.stringify(edit) !== JSON.stringify(before);
  const same = JSON.stringify(edit.segment) === JSON.stringify(before.segment);
  const wrong = channels.length === 0 || conditions.some((c) => !complete(c));

  useEffect(() => {
    onTyped(changed);
    return () => onTyped(false);
  }, [onTyped, changed]);
  const form = useRef<HTMLFormElement>(null);
  useEffect(() => {
    if (focus) form.current?.focus();
  }, [focus]);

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
          <Box key={condition.id}>
            <Typography sx={{ mb: 1 }}>{audience.conditions[condition.id]}</Typography>
            <Stack direction="row" sx={{ gap: 1.5, flexWrap: 'wrap', alignItems: 'center' }}>
              <Values
                condition={condition}
                catalog={catalog}
                onChange={(next) => setConditions(conditions.map((c) => (c.id === next.id ? next : c)))}
              />
              {conditions.length > 1 && (
                <Button
                  size="small"
                  color="error"
                  onClick={() => setConditions(conditions.filter((c) => c.id !== condition.id))}
                >
                  Koşulu çıkar
                </Button>
              )}
            </Stack>
            <Effect
              // The number is one of the rule that is saved, and says nothing about another one.
              of={same ? reach?.conditions[condition.id] : undefined}
              any={rule?.match === 'any' && conditions.length > 1}
              only={conditions.length === 1}
            />
            {audience.warnings
              .filter((w) => w.condition_id === condition.id)
              .map((w) => (
                <Alert key={w.kind} severity="warning" role="note" icon={false} sx={{ mt: 0.5, py: 0 }}>
                  {w.text}
                </Alert>
              ))}
          </Box>
        ))}
        <Box>
          <Typography variant="h3" component="h4" id="channels">
            Kanallar
          </Typography>
          <FormGroup row role="group" aria-labelledby="channels">
            {CHANNELS.map((channel) => (
              <FormControlLabel
                key={channel}
                label={CHANNEL[channel]}
                control={
                  <Checkbox
                    checked={channels.includes(channel)}
                    onChange={(e) =>
                      setChannels(CHANNELS.filter((c) => (c === channel ? e.target.checked : channels.includes(c))))
                    }
                  />
                }
              />
            ))}
          </FormGroup>
        </Box>
        <Box>
          <Typography variant="h3" component="h4" sx={{ mb: 1 }}>
            Teklif
          </Typography>
          <Box sx={{ display: 'grid', gap: 1.5, gridTemplateColumns: { xs: '1fr', sm: '2fr 1fr 1fr' } }}>
            <TextField
              size="small"
              label="İndirim"
              value={offer.discount}
              onChange={(e) => setOffer({ ...offer, discount: e.target.value })}
            />
            <TextField
              size="small"
              label="Kod"
              value={offer.code}
              onChange={(e) => setOffer({ ...offer, code: e.target.value })}
            />
            <TextField
              size="small"
              label="Son gün"
              value={offer.ends}
              onChange={(e) => setOffer({ ...offer, ends: e.target.value })}
            />
          </Box>
        </Box>
        <Stack direction="row" spacing={1}>
          <Button type="submit" variant="outlined" disabled={!changed || wrong || busy}>
            Değişikliği kaydet
          </Button>
          {changed && (
            <Button
              onClick={() => {
                setConditions(audience.segment.rule?.conditions ?? []);
                setChannels(audience.channels);
                setOffer(audience.offer);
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

function Values({
  condition,
  catalog,
  onChange,
}: {
  condition: Condition;
  catalog: Catalog | undefined;
  onChange: (c: Condition) => void;
}) {
  if (condition.type === 'attribute') {
    return (
      <Autocomplete
        multiple
        size="small"
        options={catalog?.values[condition.field ?? ''] ?? []}
        value={condition.values ?? []}
        onChange={(_, values) => onChange({ ...condition, values })}
        renderInput={(params) => <TextField {...params} label="Değerler" />}
        noOptionsText="Başka değer yok"
        sx={{ minWidth: 280, flexGrow: 1, maxWidth: 480 }}
      />
    );
  }
  if (condition.type === 'number') {
    return (
      <Whole
        label={condition.field === 'age' ? 'Yaş' : 'Tutar (TL)'}
        value={condition.value}
        most={condition.field === 'age' ? catalog?.most.age : undefined}
        onChange={(value) => onChange({ ...condition, value })}
      />
    );
  }
  return (
    <>
      <Whole
        label="Son kaç gün"
        value={condition.within_days}
        most={catalog?.most.within_days}
        onChange={(within_days) => onChange({ ...condition, within_days, window_assumed: undefined })}
      />
      {'min_count' in condition && (
        <Whole
          label="En az kaç kez"
          value={condition.min_count}
          most={catalog?.most.min_count}
          onChange={(min_count) => onChange({ ...condition, min_count })}
        />
      )}
    </>
  );
}

/** A whole number up to a highest one, and undefined while the field is empty. */
function Whole({
  label,
  value,
  most,
  onChange,
}: {
  label: string;
  value: number | undefined;
  most: number | undefined;
  onChange: (n: number | undefined) => void;
}) {
  return (
    <TextField
      size="small"
      label={label}
      value={value ?? ''}
      onChange={(e) => {
        const digits = e.target.value.replace(/\D/g, '');
        onChange(digits === '' ? undefined : Math.min(Number(digits), most ?? Number.MAX_SAFE_INTEGER));
      }}
      helperText={most !== undefined && value === most ? `En çok ${count(most)}` : undefined}
      slotProps={{ htmlInput: { inputMode: 'numeric', maxLength: 9 } }}
      sx={{ width: 150 }}
    />
  );
}

/** How many people one condition makes a difference to. */
function Effect({ of, any, only }: { of: Reach['conditions'][string] | undefined; any: boolean; only: boolean }) {
  if (!of) return null;
  const people = `${count(of.people)} müşteri`;
  return (
    <Typography variant="body2" color="textSecondary" sx={{ mt: 0.75 }}>
      {of.note ??
        (any
          ? `Kitledeki ${people} yalnızca bu koşulla giriyor.`
          : only
            ? `${people} bu koşulun dışında kalıyor.`
            : `Bu koşul olmasa ${people} daha eklenirdi.`)}
    </Typography>
  );
}
