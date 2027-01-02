import { ThemeProvider } from '@mui/material/styles';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { expect, it, vi } from 'vitest';

import { theme } from '../theme';
import type { Audience, Catalog, Reach } from '../types/api';
import type { Edit } from '../types/page';
import { Conditions } from './Conditions';
import { Failure } from './Failure';
import { WholeNumber } from './WholeNumber';

const audience: Audience = {
  rule: '',
  conditions: { c1: 'yaşı en az 30 olanlar', c2: 'son 30 günde alışveriş yapmayanlar' },
  segment: {
    scope: 'filtered',
    rule: {
      match: 'all',
      conditions: [
        { id: 'c1', type: 'number', field: 'age', operator: 'at_least', value: 30 },
        { id: 'c2', type: 'event', event: 'purchase', operator: 'not_happened', within_days: 30, window_assumed: true },
      ],
    },
  },
  channels: ['sms', 'email'],
  criteria: [],
  offer: { discount: '%20', code: 'KIS20', ends: '' },
  warnings: [{ kind: 'assumed_window', condition_id: 'c2', text: 'Brief süre belirtmiyor, sistem 30 gün varsaydı' }],
};
const catalog = { values: {}, most: { age: 120, within_days: 365, min_count: 1000 } } as unknown as Catalog;
const reach: Reach = {
  version: 7,
  matched: 5,
  customers: 5000,
  everyone: false,
  channels: {},
  conditions: { c1: { people: 1200 }, c2: { people: 0, note: 'Bu koşul kimseyi elemiyor.' } },
};

const open = () => {
  const onSave = vi.fn<(edit: Edit) => void>();
  render(
    <Conditions
      audience={audience}
      reach={reach}
      catalog={catalog}
      typedIn={[]}
      outdated={false}
      focus={false}
      busy={false}
      onTyped={vi.fn()}
      onEdit={vi.fn()}
      onGivenUp={vi.fn()}
      onSave={onSave}
    />,
  );
  return { onSave, save: () => screen.getByRole('button', { name: 'Değişikliği kaydet' }) };
};

it('saves another window as one that a person chose', async () => {
  const { onSave, save } = open();
  expect(save()).toBeDisabled();
  const days = screen.getByRole('textbox', { name: 'Son kaç gün' });
  await userEvent.clear(days);
  expect(save()).toBeDisabled();
  expect(screen.getByText('Boş alan kalmamalı, gün ve adet en az 1 olmalı.')).toBeInTheDocument();
  // A field with a 0 is not empty, and is not right either.
  await userEvent.type(days, '0');
  expect(save()).toBeDisabled();
  expect(screen.getByText('Boş alan kalmamalı, gün ve adet en az 1 olmalı.')).toBeInTheDocument();
  await userEvent.clear(days);
  await userEvent.type(days, '14');
  expect(screen.queryByText('Boş alan kalmamalı, gün ve adet en az 1 olmalı.')).not.toBeInTheDocument();
  await userEvent.click(save());
  const sent = onSave.mock.calls[0]?.[0].segment.rule?.conditions[1];
  expect(sent).toMatchObject({ id: 'c2', within_days: 14 });
  expect(sent?.window_assumed).toBeUndefined();
});

it('takes no number that the rule language refuses', async () => {
  open();
  const age = screen.getByRole('textbox', { name: 'Yaş' });
  await userEvent.clear(age);
  await userEvent.type(age, '-1500');
  expect(age).toHaveValue('120');
});

it('takes a condition out, and never the last one', async () => {
  const { onSave, save } = open();
  const [first] = screen.getAllByRole('button', { name: 'Koşulu çıkar' });
  await userEvent.click(first as HTMLElement);
  expect(screen.queryByRole('button', { name: 'Koşulu çıkar' })).not.toBeInTheDocument();
  await userEvent.click(save());
  expect(onSave.mock.calls[0]?.[0].segment.rule?.conditions.map((c) => c.id)).toEqual(['c2']);
});

it('saves nothing without a channel', async () => {
  const { save } = open();
  await userEvent.click(screen.getByRole('checkbox', { name: 'SMS' }));
  expect(save()).toBeEnabled();
  await userEvent.click(screen.getByRole('checkbox', { name: 'E-posta' }));
  expect(save()).toBeDisabled();
});

it('says next to a condition what it does and what was assumed', () => {
  open();
  expect(screen.getByText('Bu koşul olmasa 1.200 müşteri daha eklenirdi.')).toBeInTheDocument();
  expect(screen.getByText('Bu koşul kimseyi elemiyor.')).toBeInTheDocument();
  expect(screen.getByText('Brief süre belirtmiyor, sistem 30 gün varsaydı')).toBeInTheDocument();
});

it('says of a rule with "or" that one is enough, and what each condition adds', () => {
  const conditions = audience.segment.rule?.conditions ?? [];
  render(
    <Conditions
      audience={{ ...audience, segment: { scope: 'filtered', rule: { match: 'any', conditions } } }}
      reach={reach}
      catalog={catalog}
      typedIn={[]}
      outdated={false}
      focus={false}
      busy={false}
      onTyped={vi.fn()}
      onEdit={vi.fn()}
      onGivenUp={vi.fn()}
      onSave={vi.fn()}
    />,
  );
  expect(screen.getByText('Bu koşullardan biri yeter.')).toBeInTheDocument();
  expect(screen.getByText('Kitledeki 1.200 müşteri yalnızca bu koşulla giriyor.')).toBeInTheDocument();
});

it('lets a number of times be typed anew, and saves none that is empty', async () => {
  const often: Audience = {
    ...audience,
    segment: {
      scope: 'filtered',
      rule: {
        match: 'all',
        conditions: [
          { id: 'c1', type: 'event', event: 'purchase', operator: 'happened', within_days: 30, min_count: 3 },
        ],
      },
    },
  };
  render(
    <Conditions
      audience={often}
      reach={undefined}
      catalog={catalog}
      typedIn={[]}
      outdated={false}
      focus={false}
      busy={false}
      onTyped={vi.fn()}
      onEdit={vi.fn()}
      onGivenUp={vi.fn()}
      onSave={vi.fn()}
    />,
  );
  const times = screen.getByRole('textbox', { name: 'En az kaç kez' });
  await userEvent.type(times, '{Backspace}');
  expect(times).toHaveValue('');
  expect(screen.getByRole('button', { name: 'Değişikliği kaydet' })).toBeDisabled();
  await userEvent.type(times, '5');
  expect(times).toHaveValue('5');
  expect(screen.getByRole('button', { name: 'Değişikliği kaydet' })).toBeEnabled();
});

it('says nothing about a rule that was not counted', async () => {
  open();
  expect(screen.getByText('Bu koşul olmasa 1.200 müşteri daha eklenirdi.')).toBeInTheDocument();
  await userEvent.click(screen.getAllByRole('button', { name: 'Koşulu çıkar' })[1] as HTMLElement);
  expect(screen.queryByText(/1\.200 müşteri/)).not.toBeInTheDocument();
  await userEvent.click(screen.getByRole('button', { name: 'Vazgeç' }));
  expect(screen.getByText('Bu koşul olmasa 1.200 müşteri daha eklenirdi.')).toBeInTheDocument();
});

it('saves other values of a condition, and none only after there is one', async () => {
  const inCity: Audience = {
    ...audience,
    segment: {
      scope: 'filtered',
      rule: {
        match: 'all',
        conditions: [{ id: 'c1', type: 'attribute', field: 'city', operator: 'in', values: ['Bursa'] }],
      },
    },
  };
  const onSave = vi.fn<(edit: Edit) => void>();
  render(
    <Conditions
      audience={inCity}
      reach={undefined}
      catalog={{ ...catalog, values: { city: ['Bursa', 'Ankara'] } }}
      typedIn={[]}
      outdated={false}
      focus={false}
      busy={false}
      onTyped={vi.fn()}
      onEdit={vi.fn()}
      onGivenUp={vi.fn()}
      onSave={onSave}
    />,
  );
  const values = screen.getByRole('combobox', { name: 'Değerler' });
  expect(screen.queryByText(/Bu koşul/)).not.toBeInTheDocument();
  const save = screen.getByRole('button', { name: 'Değişikliği kaydet' });
  await userEvent.click(values);
  await userEvent.click(screen.getByRole('option', { name: 'Ankara' }));
  await userEvent.click(save);
  expect(onSave.mock.lastCall?.[0].segment.rule?.conditions).toEqual([
    { id: 'c1', type: 'attribute', field: 'city', operator: 'in', values: ['Bursa', 'Ankara'] },
  ]);
  await userEvent.type(values, '{Backspace}{Backspace}');
  expect(save).toBeDisabled();
});

it('saves what is offered, each part in its place', async () => {
  const { onSave, save } = open();
  for (const [name, value] of [
    ['İndirim', '50 TL'],
    ['Kod', 'YAZ50'],
    ['Son gün', '10 Ocak'],
  ] as const) {
    await userEvent.clear(screen.getByRole('textbox', { name }));
    await userEvent.type(screen.getByRole('textbox', { name }), value);
  }
  await userEvent.click(save());
  expect(onSave.mock.lastCall?.[0].offer).toEqual({ discount: '50 TL', code: 'YAZ50', ends: '10 Ocak' });
});

it('takes no number above the highest one, and says which that is', async () => {
  open();
  const days = screen.getByRole('textbox', { name: 'Son kaç gün' });
  expect(screen.queryByText(/^En çok/)).not.toBeInTheDocument();
  await userEvent.clear(days);
  await userEvent.type(days, '999');
  expect(days).toHaveValue('365');
  expect(screen.getByText('En çok 365')).toBeInTheDocument();
});

it('names no highest number where there is none', () => {
  render(<WholeNumber label="Tutar (TL)" value={undefined} most={undefined} onChange={vi.fn()} />);
  expect(screen.queryByText(/En çok/)).not.toBeInTheDocument();
});

it('says each condition in words', () => {
  open();
  expect(screen.getByText('Bu koşulların hepsi aranır.')).toBeInTheDocument();
  // Only what belongs to these two.
  expect(screen.queryByRole('textbox', { name: 'En az kaç kez' })).not.toBeInTheDocument();
  expect(screen.queryByText(/metnindeki değişikliği/)).not.toBeInTheDocument();
  expect(screen.getByText('yaşı en az 30 olanlar')).toBeInTheDocument();
  expect(screen.getByText('son 30 günde alışveriş yapmayanlar')).toBeInTheDocument();
});

it('tells of every change, of a channel, a condition and the offer', async () => {
  const onEdit = vi.fn();
  render(
    <Conditions
      audience={audience}
      reach={reach}
      catalog={catalog}
      typedIn={[]}
      outdated={false}
      focus={false}
      busy={false}
      onTyped={vi.fn()}
      onEdit={onEdit}
      onGivenUp={vi.fn()}
      onSave={vi.fn()}
    />,
  );
  await userEvent.click(screen.getByRole('checkbox', { name: 'SMS' }));
  expect(onEdit).toHaveBeenCalledTimes(1);
  await userEvent.type(screen.getByRole('textbox', { name: 'Yaş' }), '{Backspace}');
  expect(onEdit).toHaveBeenCalledTimes(2);
  await userEvent.type(screen.getByRole('textbox', { name: 'Kod' }), '1');
  expect(onEdit).toHaveBeenCalledTimes(3);
  await userEvent.click(screen.getAllByRole('button', { name: 'Koşulu çıkar' })[0] as HTMLElement);
  expect(onEdit).toHaveBeenCalledTimes(4);
});

it('takes nothing while the rule is saved', () => {
  render(
    <Conditions
      audience={audience}
      reach={reach}
      catalog={catalog}
      typedIn={[]}
      outdated={false}
      focus={false}
      busy
      onTyped={vi.fn()}
      onEdit={vi.fn()}
      onGivenUp={vi.fn()}
      onSave={vi.fn()}
    />,
  );
  // jsdom knows the word and does not act on it.
  expect(screen.getByRole('form', { name: 'Kural, kanallar ve teklif' })).toHaveAttribute('inert');
});

it('says what the two boxes are for', () => {
  open();
  expect(screen.getByRole('group', { name: 'Kanallar' })).toBeInTheDocument();
});

it('has Turkish names for what the library brings along', async () => {
  const inCity: Audience = {
    ...audience,
    segment: {
      scope: 'filtered',
      rule: {
        match: 'all',
        conditions: [{ id: 'c1', type: 'attribute', field: 'city', operator: 'in', values: ['Bursa'] }],
      },
    },
  };
  const onClose = vi.fn();
  render(
    <ThemeProvider theme={theme}>
      <Conditions
        audience={inCity}
        reach={undefined}
        catalog={{ ...catalog, values: { city: ['Bursa', 'Ankara'] } }}
        typedIn={[]}
        outdated={false}
        focus={false}
        busy={false}
        onTyped={vi.fn()}
        onEdit={vi.fn()}
        onGivenUp={vi.fn()}
        onSave={vi.fn()}
      />
    </ThemeProvider>,
  );
  expect(screen.getByRole('button', { name: 'Aç' })).toBeInTheDocument();
  await userEvent.click(screen.getByRole('combobox', { name: 'Değerler' }));
  expect(screen.getByRole('button', { name: 'Kapat' })).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Temizle' })).toBeInTheDocument();
  expect(screen.queryByRole('button', { name: /^(Open|Close|Clear)$/ })).not.toBeInTheDocument();
  await userEvent.keyboard('{Escape}');
  render(
    <ThemeProvider theme={theme}>
      <Failure error={new TypeError('x')} onClose={onClose} />
    </ThemeProvider>,
  );
  await userEvent.click(screen.getByRole('button', { name: 'Kapat' }));
  expect(onClose).toHaveBeenCalled();
});

it('says what is missing when no channel is left', async () => {
  const { save } = open();
  for (const name of ['SMS', 'E-posta']) {
    const box = screen.getByRole<HTMLInputElement>('checkbox', { name });
    if (box.checked) await userEvent.click(box);
  }
  expect(save()).toBeDisabled();
  expect(screen.getByText('En az bir kanal seçin.')).toBeInTheDocument();
});
