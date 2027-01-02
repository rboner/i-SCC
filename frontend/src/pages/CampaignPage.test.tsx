import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { StrictMode } from 'react';
import { MemoryRouter } from 'react-router';
import { beforeEach, describe, expect, it, vi } from 'vitest';

import type { Audience, Campaign, Catalog, Phrase, Reach, Reading, Review, Text } from '../types/api';
import { CampaignPage } from './CampaignPage';

const catalog: Catalog = {
  values: { city: ['Bursa', 'Ankara'] },
  brief: 2000,
  most: { age: 120, within_days: 365, min_count: 1000 },
  text: {
    sms: 160,
    subject: 80,
    first_name: '{{first_name}}',
    neutral: 'Değerli müşterimiz',
    opt_out: ' SMS iptal: RET yaz 0000',
    store: 'Mağaza',
  },
};
const audience: Audience = {
  rule: 'Aşağıdaki koşulların hepsini sağlayan müşteriler:\n- şehri Bursa olanlar',
  conditions: { c1: 'şehri Bursa olanlar' },
  segment: {
    scope: 'filtered',
    rule: {
      match: 'all',
      conditions: [{ id: 'c1', type: 'attribute', field: 'city', operator: 'in', values: ['Bursa'] }],
    },
  },
  channels: ['sms'],
  criteria: [
    { source_phrase: "Bursa'daki", role: 'audience', note: '', condition_ids: ['c1'], verdict: 'mapped', open: false },
    {
      source_phrase: 'podcast dinleyen',
      role: 'audience',
      note: 'Dinleme bilgisi yok.',
      condition_ids: [],
      verdict: 'unsupported',
      open: true,
    },
  ],
  offer: { discount: '%20', code: 'BURSA20', ends: '' },
  warnings: [],
};
const text: Text = {
  channel: 'sms',
  version: 3,
  status: 'ready',
  origin: 'model',
  subject: '',
  body: 'Merhaba {{first_name}}',
  stale: false,
  problems: [],
  warnings: [],
  parts: 1,
};
const reach: Reach = {
  version: 7,
  matched: 12,
  customers: 400,
  everyone: false,
  channels: { sms: { matched: 12, no_address: 1, no_consent: 2, duplicate: 0, sending: 9 } },
  conditions: { c1: { people: 400 } },
};
const review: Review = {
  id: 5,
  as_of: '2026-12-30T10:00:00Z',
  expires_at: '2026-12-30T10:30:00Z',
  audience,
  channels: {
    sms: {
      counts: { matched: 12, no_address: 1, no_consent: 2, duplicate: 0, sending: 9 },
      typical: { name: 'Ayşe', subject: '', body: 'Merhaba Ayşe', letters: 40, parts: 1 },
      longest: null,
    },
  },
  to_accept: [{ kind: 'unused_text', text: "Brief'in bu parçası kullanılmadı: “acele”" }],
};

/** The API of the page: what each call answers, and what was asked. */
let answers: Record<string, () => Response>;
let asked: { call: string; body: unknown }[];
let campaign: Campaign;

beforeEach(() => {
  const decided = { ...audience, criteria: audience.criteria.slice(0, 1) };
  campaign = {
    id: 1,
    brief: "Bursa'daki podcast dinleyen üyelere %20",
    status: 'draft',
    rule: decided.rule,
    version: 7,
    audience: decided,
    texts: { sms: { current: text, last: null } },
  };
  asked = [];
  answers = {
    'GET /api/campaigns/1': () => Response.json(campaign),
    'GET /api/catalog': () => Response.json(catalog),
    'GET /api/campaigns/1/reach': () => counted(),
    'POST /api/campaigns/1/review': () => Response.json(review, { status: 201 }),
  };
  vi.stubGlobal('fetch', (path: string, init?: RequestInit) => {
    const call = `${init?.method ?? 'GET'} ${path}`;
    asked.push({ call, body: typeof init?.body === 'string' ? (JSON.parse(init.body) as unknown) : undefined });
    const answer = answers[call];
    return answer ? Promise.resolve(answer()) : Promise.reject(new TypeError(`nobody answers ${call}`));
  });
});

const open = (state: unknown = null) =>
  render(
    <StrictMode>
      <MemoryRouter initialEntries={[{ pathname: '/kampanya/1', state }]}>
        <CampaignPage id={1} />
      </MemoryRouter>
    </StrictMode>,
  );
/** The numbers of the rule as it is. */
const counted = (rest: Partial<Reach> = {}) => Response.json({ ...reach, version: campaign.version ?? 0, ...rest });
/** What came out of the reading of the brief as it is. */
const readAs = (outcome: Reading['outcome'], current: boolean, of: Partial<Reading> = {}) =>
  Response.json({ ...audience, ...of, outcome, current, brief: campaign.brief });
const times = (call: string) => asked.filter((a) => a.call === call).length;
const bodyOf = (call: string) => asked.findLast((a) => a.call === call)?.body;

describe('the brief', () => {
  const nothing: Audience = {
    ...audience,
    rule: '',
    conditions: {},
    criteria: [],
    segment: { scope: 'filtered', rule: null },
  };

  it('is read anew when somebody asks for that, and an answer that is kept will do the first time', async () => {
    answers['POST /api/campaigns/1/audience'] = () => readAs('ready', true);
    open();
    await userEvent.click(await screen.findByRole('button', { name: 'Yeniden okut' }));
    expect(bodyOf('POST /api/campaigns/1/audience')).toEqual({ fresh: true });
    campaign = { ...campaign, audience: undefined, version: undefined };
    cleanup();
    open();
    await userEvent.click(await screen.findByRole('button', { name: 'Kitleyi bul' }));
    expect(bodyOf('POST /api/campaigns/1/audience')).toEqual({ fresh: false });
  });

  it('that is being read is waited for by who comes back, and not read again', async () => {
    let answer: (response: Response) => void = () => undefined;
    const slow = new Promise<Response>((done) => (answer = done));
    const others = fetch;
    vi.stubGlobal('fetch', (path: string, init?: RequestInit) => {
      const response = others(path, init);
      return path.endsWith('/audience') ? slow : response;
    });
    answers['POST /api/campaigns/1/audience'] = () => Response.json({});
    campaign = { ...campaign, audience: undefined, version: undefined };
    const first = open({ read: true });
    expect(await screen.findByRole('progressbar', { name: 'Brief okunuyor' })).toBeInTheDocument();
    first.unmount();
    open();
    expect(await screen.findByRole('progressbar', { name: 'Brief okunuyor' })).toBeInTheDocument();
    campaign = { ...campaign, audience: { ...audience, criteria: [] }, version: 7 };
    answer(readAs('ready', true));
    expect(await screen.findByText('12 müşteri. 9 SMS gidebilir.')).toBeInTheDocument();
    expect(times('POST /api/campaigns/1/audience')).toBe(1);
  });

  it('that has just been read when the page opens is not waited for', async () => {
    let answer: (response: Response) => void = () => undefined;
    const slow = new Promise<Response>((done) => (answer = done));
    const others = fetch;
    vi.stubGlobal('fetch', (path: string, init?: RequestInit) => {
      const response = others(path, init);
      return path.endsWith('/audience') ? slow : response;
    });
    answers['POST /api/campaigns/1/audience'] = () => Response.json({});
    campaign = { ...campaign, audience: undefined, version: undefined };
    const first = open({ read: true });
    expect(await screen.findByRole('progressbar', { name: 'Brief okunuyor' })).toBeInTheDocument();
    first.unmount();
    // The answer is here as soon as the page is drawn, before React runs its effects.
    const drawn = new MutationObserver(() => {
      if (!screen.queryByRole('progressbar', { name: 'Brief okunuyor' })) return;
      drawn.disconnect();
      campaign = { ...campaign, audience: { ...audience, criteria: [] }, version: 7 };
      answer(readAs('ready', true));
    });
    drawn.observe(document.body, { childList: true, subtree: true });
    open();
    expect(await screen.findByText('12 müşteri. 9 SMS gidebilir.')).toBeInTheDocument();
    expect(times('POST /api/campaigns/1/audience')).toBe(1);
  });

  it('is read once when the list opens the page, and the page says what came out', async () => {
    campaign = { ...campaign, audience: undefined, version: undefined, rule: '' };
    answers['POST /api/campaigns/1/audience'] = () => readAs('refused', true, nothing);
    open({ read: true });
    expect(await screen.findByText(/Claude bu brief'i okumayı reddetti/)).toBeInTheDocument();
    expect(times('POST /api/campaigns/1/audience')).toBe(1);
  });

  it.each([
    ['cut_off', /Cevap yarıda kaldı/],
    ['schema_failed', /Cevap beklenen biçimde gelmedi/],
  ])('says why there was no whole answer: %s', async (cause, says) => {
    campaign = { ...campaign, audience: undefined, version: undefined, rule: '' };
    answers['POST /api/campaigns/1/audience'] = () => readAs('failed', true, { ...nothing, cause });
    open({ read: true });
    expect(await screen.findByText(says)).toBeInTheDocument();
  });

  it('is not saved when it is too long', async () => {
    open();
    await userEvent.click(await screen.findByRole('button', { name: "Brief'i değiştir" }));
    fireEvent.change(screen.getByRole('textbox', { name: 'Brief' }), { target: { value: 'ş'.repeat(2001) } });
    expect(await screen.findByText(/en fazla 2\.000 karakter olabilir/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Kitleyi bul' })).toBeDisabled();
  });

  it('that was read for a campaign that has changed meanwhile says so', async () => {
    answers['POST /api/campaigns/1/audience'] = () => readAs('ready', false);
    open();
    await userEvent.click(await screen.findByRole('button', { name: 'Yeniden okut' }));
    expect(await screen.findByText(/okunan kitle kullanılmadı/)).toBeInTheDocument();
  });

  it('is not read when somebody only looks', async () => {
    open();
    expect(await screen.findByText('12 müşteri. 9 SMS gidebilir.')).toBeInTheDocument();
    expect(times('POST /api/campaigns/1/audience')).toBe(0);
  });

  it('says that Claude does not answer', async () => {
    campaign = { ...campaign, audience: undefined, version: undefined, rule: '' };
    answers['POST /api/campaigns/1/audience'] = () => Response.json({ error: 'x', code: 'no_answer' }, { status: 502 });
    open();
    await userEvent.click(await screen.findByRole('button', { name: 'Kitleyi bul' }));
    expect(await screen.findByText(/Claude cevap vermedi/)).toBeInTheDocument();
  });

  it('is written first and then read when it is changed', async () => {
    answers['PUT /api/campaigns/1/brief'] = () => {
      campaign = { ...campaign, brief: 'Ankara', audience: undefined, version: undefined };
      return Response.json({ id: 1 });
    };
    answers['POST /api/campaigns/1/audience'] = () => {
      campaign = { ...campaign, audience: nothing, version: 9 };
      return readAs('no_audience', true, nothing);
    };
    open();
    await userEvent.click(await screen.findByRole('button', { name: "Brief'i değiştir" }));
    const box = screen.getByRole('textbox', { name: 'Brief' });
    await userEvent.clear(box);
    await userEvent.type(box, 'Ankara');
    await userEvent.click(screen.getByRole('button', { name: 'Kitleyi bul' }));
    expect(await screen.findByText(/kime gönderileceğini söylemiyor/)).toBeInTheDocument();
    const calls = asked.map((a) => a.call).filter((c) => !c.startsWith('GET'));
    expect(calls).toEqual(['PUT /api/campaigns/1/brief', 'POST /api/campaigns/1/audience']);
    expect(bodyOf('PUT /api/campaigns/1/brief')).toEqual({ brief: 'Ankara' });
  });
});

describe('the audience', () => {
  it('calls out another phrase that waits in the place of one', async () => {
    const offer: Audience['criteria'][number] = {
      source_phrase: 'gold üyelere %20',
      role: 'offer',
      note: '',
      condition_ids: [],
      verdict: 'mapped',
      open: false,
    };
    campaign = { ...campaign, audience: { ...audience, criteria: [...audience.criteria, offer] } };
    answers['POST /api/campaigns/1/phrases/1/drop'] = () => {
      const dropped = audience.criteria.map((p, i) => (i === 1 ? { ...p, open: false, resolution: 'dropped' } : p));
      const waiting = { ...offer, verdict: 'unclear' as const, note: 'Kime gideceğini söylüyor.', open: true };
      campaign = { ...campaign, version: 8, audience: { ...audience, criteria: [...dropped, waiting] } };
      return Response.json({ version: 8 });
    };
    open();
    // A screen reader reads the box out when its words change.
    const box = (await screen.findByText(/sizden karar bekliyor/)).closest('[role=alert]');
    expect(box).toHaveTextContent('Bir ifade sizden karar bekliyor: “podcast dinleyen”.');
    await userEvent.click(screen.getByRole('button', { name: 'Bu ifade olmadan devam et' }));
    await waitFor(() => expect(box).toHaveTextContent('Bir ifade sizden karar bekliyor: “gold üyelere %20”.'));
  });

  it('lists the phrases of the brief with what each of them is', async () => {
    const offer: Phrase = {
      source_phrase: '%20',
      role: 'offer',
      note: '',
      condition_ids: [],
      verdict: '',
      open: false,
    };
    campaign.audience = { ...audience, criteria: [...audience.criteria.slice(0, 1), offer] };
    open();
    const phrases = await screen.findByRole('list', { name: "Brief'teki ifadeler" });
    expect(
      within(phrases)
        .getAllByRole('listitem')
        .map((l) => l.textContent),
    ).toEqual(["Bursa'dakişehri Bursa olanlar", '%20Teklif']);
    // The conditions say the rule, there is nothing to look out for, and nothing is read.
    const part = within(screen.getByRole('region', { name: 'Kitle' }));
    expect(part.queryByText(/Aşağıdaki koşulların/)).not.toBeInTheDocument();
    expect(part.queryByRole('list', { name: 'Dikkat edilecekler' })).not.toBeInTheDocument();
    expect(screen.queryByRole('progressbar')).not.toBeInTheDocument();
  });

  it('says of a phrase whose condition was taken out only that, and not what it was read as', async () => {
    const gone: Phrase = {
      source_phrase: "Bursa'daki",
      role: 'audience',
      note: 'Şehir olarak okundu.',
      condition_ids: ['c1'],
      verdict: 'mapped',
      open: true,
    };
    campaign.audience = { ...audience, criteria: [gone] };
    open();
    expect(await screen.findByText(/Bu ifadenin koşulu artık kuralda yok/)).toBeInTheDocument();
    expect(screen.queryByText(/Şehir olarak okundu/)).not.toBeInTheDocument();
  });

  it('asks about a phrase it cannot use, and goes on without it', async () => {
    campaign.audience = audience;
    answers['POST /api/campaigns/1/phrases/1/drop'] = () => {
      campaign = {
        ...campaign,
        version: 8,
        audience: {
          ...audience,
          criteria: audience.criteria.map((p, i) => (i === 1 ? { ...p, open: false, resolution: 'dropped' } : p)),
        },
      };
      return Response.json({ version: 8 });
    };
    open();
    expect(await screen.findByText(/Kural bunu ifade edemiyor/)).toHaveTextContent('Dinleme bilgisi yok.');
    expect(screen.queryByText(/Önce kuraldaki değişikliği/)).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Önizle ve onayla' })).toBeDisabled();
    await userEvent.click(screen.getByRole('button', { name: 'Bu ifade olmadan devam et' }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Önizle ve onayla' })).toBeEnabled());
    // The version it was seen in, so that a decision about an older one is refused.
    expect(bodyOf('POST /api/campaigns/1/phrases/1/drop')).toEqual({ version: 7 });
  });

  it('says why a decision was not taken, also when the campaign has another brief by now', async () => {
    campaign.audience = audience;
    answers['POST /api/campaigns/1/phrases/1/drop'] = () => {
      campaign = { ...campaign, brief: 'Öbür brief', rule: '', version: undefined, audience: undefined, texts: {} };
      return Response.json({ error: 'x', code: 'moved' }, { status: 409 });
    };
    open();
    await userEvent.click(await screen.findByRole('button', { name: 'Bu ifade olmadan devam et' }));
    expect(await screen.findByText('Öbür brief')).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole('button', { name: 'Kitleyi bul' })).toBeEnabled());
    expect(screen.getByText(/Kampanya bu arada değişti/)).toBeInTheDocument();
    // The next reading is another matter.
    answers['POST /api/campaigns/1/audience'] = () => Response.json({ error: 'x', code: 'no_answer' }, { status: 502 });
    await userEvent.click(screen.getByRole('button', { name: 'Kitleyi bul' }));
    expect(await screen.findByText(/Claude cevap vermedi/)).toBeInTheDocument();
    expect(screen.queryByText(/Kampanya bu arada değişti/)).not.toBeInTheDocument();
    await userEvent.click(within(screen.getByRole('alert')).getByRole('button'));
    expect(screen.queryByText(/Claude cevap vermedi/)).not.toBeInTheDocument();
  });

  it('says no longer what went wrong once something else is done', async () => {
    campaign.audience = audience;
    answers['POST /api/campaigns/1/audience'] = () => Response.json({ error: 'x', code: 'no_answer' }, { status: 502 });
    answers['POST /api/campaigns/1/phrases/1/drop'] = () =>
      Response.json({ error: 'x', code: 'moved' }, { status: 409 });
    answers['PUT /api/campaigns/1/brief'] = () => {
      campaign = {
        ...campaign,
        brief: 'Başka bir brief',
        rule: '',
        version: undefined,
        audience: undefined,
        texts: {},
      };
      return Response.json({});
    };
    open();
    await userEvent.click(await screen.findByRole('button', { name: 'Yeniden okut' }));
    expect(await screen.findByText(/Claude cevap vermedi/)).toBeInTheDocument();
    await userEvent.click(await screen.findByRole('button', { name: 'Bu ifade olmadan devam et' }));
    expect(await screen.findByText(/Kampanya bu arada değişti/)).toBeInTheDocument();
    expect(screen.queryByText(/Claude cevap vermedi/)).not.toBeInTheDocument();
    const other = screen.getByRole('button', { name: "Brief'i değiştir" });
    await waitFor(() => expect(other).toBeEnabled());
    await userEvent.click(other);
    await userEvent.clear(screen.getByRole('textbox', { name: 'Brief' }));
    await userEvent.type(screen.getByRole('textbox', { name: 'Brief' }), 'Başka bir brief');
    await userEvent.click(screen.getByRole('button', { name: 'Kitleyi bul' }));
    expect(await screen.findByText(/Claude cevap vermedi/)).toBeInTheDocument();
    expect(screen.queryByText(/Kampanya bu arada değişti/)).not.toBeInTheDocument();
  });

  it('is not decided over a change of the rule that is not saved', async () => {
    campaign = { ...campaign, audience };
    open();
    const drop = await screen.findByRole('button', { name: 'Bu ifade olmadan devam et' });
    expect(drop).toBeEnabled();
    await userEvent.type(screen.getByRole('textbox', { name: 'Kod' }), '1');
    expect(drop).toBeDisabled();
    expect(screen.getByText(/Önce kuraldaki değişikliği kaydedin ya da vazgeçin/)).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'Vazgeç' }));
    expect(drop).toBeEnabled();
  });

  it('lets no text be written for a phrase that waits', async () => {
    campaign = { ...campaign, audience, texts: {} };
    open();
    expect(await screen.findByRole('button', { name: 'Metinleri yazdır' })).toBeDisabled();
    expect(screen.getAllByText('Önce karar bekleyen ifadeye karar verin.')).toHaveLength(2);
  });

  it('that is not there leaves nothing to write or to send', async () => {
    campaign = {
      ...campaign,
      texts: {},
      audience: { ...audience, conditions: {}, criteria: [], segment: { scope: 'filtered', rule: null } },
    };
    open();
    expect(await screen.findByText(/kime gönderileceğini söylemiyor/)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Metinleri yazdır' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Önizle ve onayla' })).not.toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Mesajlar' })).not.toBeInTheDocument();
  });

  it('asks about every phrase that waits, whatever it is called', async () => {
    campaign.audience = {
      ...audience,
      criteria: [
        {
          source_phrase: 'VIP üyelere',
          role: 'offer',
          note: 'Böyle bir seviye yok.',
          condition_ids: [],
          verdict: 'unclear',
          open: true,
        },
      ],
    };
    open();
    expect(await screen.findByText(/Birden çok şey anlamına gelebilir/)).toHaveTextContent('Böyle bir seviye yok.');
    expect(screen.getByRole('button', { name: 'Bu ifade olmadan devam et' })).toBeInTheDocument();
  });

  it('is saved as it was changed, and the keyboard stays with the rule', async () => {
    answers['PUT /api/campaigns/1/segment'] = () => {
      campaign = {
        ...campaign,
        version: 8,
        audience: { ...audience, criteria: [], offer: { ...audience.offer, code: 'YAZ' } },
      };
      return Response.json({ version: 8 });
    };
    open();
    const code = await screen.findByRole('textbox', { name: 'Kod' });
    await userEvent.clear(code);
    await userEvent.type(code, 'YAZ');
    await userEvent.click(screen.getByRole('checkbox', { name: 'E-posta' }));
    await userEvent.click(screen.getByRole('button', { name: 'Değişikliği kaydet' }));
    expect(bodyOf('PUT /api/campaigns/1/segment')).toEqual({
      ...audience.segment,
      channels: ['sms', 'email'],
      offer: { ...audience.offer, code: 'YAZ' },
    });
    await waitFor(() => expect(screen.getByRole('form', { name: 'Kural, kanallar ve teklif' })).toHaveFocus());
  });

  it('has its warnings above the rule, and the one of a condition next to it', async () => {
    campaign.audience = {
      ...audience,
      criteria: [],
      warnings: [
        { kind: 'unused_text', text: "Brief'in bu parçası kullanılmadı: “acele”" },
        { kind: 'assumed_window', condition_id: 'c1', text: 'sistem 30 gün varsaydı' },
      ],
    };
    open();
    const list = await screen.findByRole('list', { name: 'Dikkat edilecekler' });
    const form = screen.getByRole('form', { name: 'Kural, kanallar ve teklif' });
    expect(within(list).getByText(/acele/)).toBeInTheDocument();
    expect(within(list).queryByText(/30 gün/)).not.toBeInTheDocument();
    expect(within(form).getByText('sistem 30 gün varsaydı')).toBeInTheDocument();
    expect(list.compareDocumentPosition(form)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
    // They stand there from the beginning, and are not called out.
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('keeps a channel whose text is typed and not saved', async () => {
    const mail: Text = { ...text, channel: 'email', subject: 'Yeni sezon', body: 'Bir e-posta' };
    campaign.audience = { ...audience, criteria: [], channels: ['sms', 'email'] };
    campaign.texts.email = { current: mail, last: null };
    open();
    const save = () => screen.getByRole('button', { name: 'Değişikliği kaydet' });
    await userEvent.type(await screen.findByRole('textbox', { name: 'E-posta metni' }), '!');
    await userEvent.type(screen.getByRole('textbox', { name: 'Kod' }), '1');
    expect(save()).toBeEnabled();
    await userEvent.click(screen.getByRole('checkbox', { name: 'E-posta' }));
    expect(save()).toBeDisabled();
    expect(screen.getByText(/Önce E-posta metnindeki değişikliği/)).toBeInTheDocument();
    const part = within(screen.getByRole('region', { name: 'E-posta' }));
    await userEvent.click(part.getByRole('button', { name: 'Vazgeç' }));
    expect(save()).toBeEnabled();
    expect(screen.queryByText(/Önce E-posta metnindeki değişikliği/)).not.toBeInTheDocument();
  });

  it('that another tab saves while the people are counted comes with its numbers, and they stand under no other', async () => {
    answers['GET /api/campaigns/1/reach'] = () => {
      campaign = {
        ...campaign,
        version: 8,
        audience: { ...audience, criteria: [], offer: { ...audience.offer, code: 'ANKARA30' } },
      };
      delete answers['GET /api/campaigns/1'];
      return counted({ matched: 400, everyone: true });
    };
    open();
    expect(await screen.findByRole('textbox', { name: 'Kod' })).toHaveValue('BURSA20');
    // It is asked for again at once, and not there yet.
    expect(await screen.findByText(/Sunucuya ulaşılamıyor/)).toBeInTheDocument();
    expect(screen.queryByText(/400 müşteri/)).not.toBeInTheDocument();
    expect(screen.queryByRole('checkbox', { name: /Kitle bütün müşteriler/ })).not.toBeInTheDocument();
    answers['GET /api/campaigns/1'] = () => Response.json(campaign);
    await waitFor(() => expect(screen.getByRole('textbox', { name: 'Kod' })).toHaveValue('ANKARA30'), {
      timeout: 4000,
    });
    expect(await screen.findByText('400 müşteri. 9 SMS gidebilir.')).toBeInTheDocument();
  });

  it('whose numbers cannot be loaded says so', async () => {
    delete answers['GET /api/campaigns/1/reach'];
    open();
    const audience = within(await screen.findByRole('region', { name: 'Kitle' }));
    expect(await audience.findByText(/Sunucuya ulaşılamıyor/)).toBeInTheDocument();
  });

  it('that matches nobody says so', async () => {
    answers['GET /api/campaigns/1/reach'] = () => counted({ matched: 0, channels: {} });
    open();
    expect(await screen.findByText('Bu kurala uyan müşteri yok.')).toBeInTheDocument();
  });

  it('of people who share an address says how many', async () => {
    const sms = { matched: 12, no_address: 0, no_consent: 0, duplicate: 3, sending: 9 };
    answers['GET /api/campaigns/1/reach'] = () => counted({ channels: { sms } });
    open();
    expect(await screen.findByText('SMS: 3 kişi adresini başka biriyle paylaşıyor.')).toBeInTheDocument();
  });

  it('that nobody can be reached by says so', async () => {
    const sms = { matched: 12, no_address: 4, no_consent: 8, duplicate: 0, sending: 0 };
    answers['GET /api/campaigns/1/reach'] = () => counted({ channels: { sms } });
    open();
    expect(await screen.findByText('12 müşteri. Hiçbirine mesaj gidemez.')).toBeInTheDocument();
  });

  describe('that takes a channel out', () => {
    const mail: Text = { ...text, channel: 'email', subject: 'Yeni sezon', body: 'Bir e-posta' };
    const box = () => screen.getByRole('textbox', { name: 'E-posta metni' });
    const part = () => within(screen.getByRole('region', { name: 'E-posta' }));
    beforeEach(() => {
      campaign.audience = { ...audience, criteria: [], channels: ['sms', 'email'] };
      campaign.texts.email = { current: mail, last: null };
    });
    const without = () => {
      campaign = { ...campaign, version: 8, audience: { ...audience, criteria: [], channels: ['sms'] } };
      return Response.json({ version: 8 });
    };

    it('leaves what was typed into its text while it was saved, until it is given up', async () => {
      let answer: (response: Response) => void = () => undefined;
      const slow = new Promise<Response>((done) => (answer = done));
      const others = fetch;
      vi.stubGlobal('fetch', (path: string, init?: RequestInit) =>
        path.endsWith('/segment') ? slow : others(path, init),
      );
      open();
      await userEvent.click(await screen.findByRole('checkbox', { name: 'E-posta' }));
      await userEvent.click(screen.getByRole('button', { name: 'Değişikliği kaydet' }));
      await userEvent.type(box(), '!');
      answer(without());
      expect(await part().findByText(/Kampanya artık bu kanaldan gönderilmiyor/)).toBeInTheDocument();
      expect(box()).toHaveValue('Bir e-posta!');
      // The server takes no text for it, and Claude writes none.
      expect(part().getByRole('button', { name: 'Metni kaydet' })).toBeDisabled();
      expect(part().queryByRole('button', { name: 'Yeniden yazdır' })).not.toBeInTheDocument();
      await userEvent.type(part().getByRole('textbox', { name: 'Konu' }), '{Enter}');
      expect(times('PUT /api/campaigns/1/content/email')).toBe(0);
      expect(screen.getByRole('button', { name: 'Önizle ve onayla' })).toBeDisabled();
      await userEvent.click(part().getByRole('button', { name: 'Vazgeç' }));
      expect(screen.queryByRole('region', { name: 'E-posta' })).not.toBeInTheDocument();
      expect(screen.getByRole('button', { name: 'Önizle ve onayla' })).toBeEnabled();
    });

    it.each([
      ['no rule', { version: 8, audience: { ...audience, criteria: [], segment: { scope: 'filtered', rule: null } } }],
      ['another brief', { brief: 'Öbür brief', version: undefined, audience: undefined, rule: '', texts: {} }],
    ] as [string, Partial<Campaign>][])('leaves what was typed also when the other tab leaves %s', async (_, next) => {
      answers['PUT /api/campaigns/1/content/sms'] = () => {
        const saved: Text = { ...text, version: 4, origin: 'human', body: `${text.body}!` };
        campaign = { ...campaign, texts: { sms: { current: saved, last: null } }, ...next };
        return Response.json({ version: 4 });
      };
      open();
      await userEvent.type(await screen.findByRole('textbox', { name: 'E-posta metni' }), '!');
      await userEvent.type(screen.getByRole('textbox', { name: 'SMS metni' }), '!');
      const sms = within(screen.getByRole('region', { name: 'SMS' }));
      await userEvent.click(sms.getByRole('button', { name: 'Metni kaydet' }));
      await waitFor(() => expect(screen.queryByRole('region', { name: 'Gönderim' })).not.toBeInTheDocument());
      expect(box()).toHaveValue('Bir e-posta!');
      expect(part().getByText(/Kampanyanın şu an bir kitlesi yok/)).toBeInTheDocument();
      expect(part().getByRole('button', { name: 'Metni kaydet' })).toBeDisabled();
      await userEvent.click(part().getByRole('button', { name: 'Vazgeç' }));
      expect(screen.queryByRole('region', { name: 'E-posta' })).not.toBeInTheDocument();
      // The one that was saved is not waited for.
      expect(screen.queryByRole('region', { name: 'Mesajlar' })).not.toBeInTheDocument();
    });

    it('leaves the first text of a channel that was typed on after it was saved, when there is another brief', async () => {
      campaign.texts = {};
      answers['PUT /api/campaigns/1/content/email'] = () => {
        delete answers['GET /api/campaigns/1'];
        return Response.json({ version: 1 });
      };
      open();
      await userEvent.type(await screen.findByRole('textbox', { name: 'E-posta metni' }), 'Merhaba');
      await userEvent.click(part().getByRole('button', { name: 'Metni kaydet' }));
      expect(await screen.findByText(/Sunucuya ulaşılamıyor/)).toBeInTheDocument();
      await waitFor(() => expect(part().getByRole('button', { name: 'Metni kaydet' })).toBeEnabled());
      await userEvent.type(box(), '!');
      campaign = { ...campaign, brief: 'Öbür brief', version: undefined, audience: undefined, rule: '', texts: {} };
      answers['GET /api/campaigns/1'] = () => Response.json(campaign);
      expect(await screen.findByText('Öbür brief', {}, { timeout: 4000 })).toBeInTheDocument();
      expect(box()).toHaveValue('Merhaba!');
    });

    it('leaves what was typed also when the other tab did it, and it can be saved when the channel is back', async () => {
      answers['PUT /api/campaigns/1/content/sms'] = () => {
        without();
        campaign.texts = { sms: campaign.texts.sms };
        return Response.json({ version: 4 });
      };
      open();
      await userEvent.type(await screen.findByRole('textbox', { name: 'E-posta metni' }), '!');
      await userEvent.type(screen.getByRole('textbox', { name: 'SMS metni' }), '!');
      const sms = within(screen.getByRole('region', { name: 'SMS' }));
      await userEvent.click(sms.getByRole('button', { name: 'Metni kaydet' }));
      expect(await part().findByText(/Kampanya artık bu kanaldan gönderilmiyor/)).toBeInTheDocument();
      expect(box()).toHaveValue('Bir e-posta!');
      // One reason is enough, and it is this one.
      expect(part().getAllByRole('alert')).toHaveLength(1);
      expect(screen.queryByRole('button', { name: /metinleri yazdır/i })).not.toBeInTheDocument();
      // It does not hold up another change of the rule.
      await userEvent.type(screen.getByRole('textbox', { name: 'Kod' }), '1');
      expect(screen.getByRole('button', { name: 'Değişikliği kaydet' })).toBeEnabled();
      answers['PUT /api/campaigns/1/segment'] = () => {
        campaign = { ...campaign, version: 9, audience: { ...audience, criteria: [], channels: ['sms', 'email'] } };
        return Response.json({ version: 9 });
      };
      await userEvent.click(screen.getByRole('checkbox', { name: 'E-posta' }));
      await userEvent.click(screen.getByRole('button', { name: 'Değişikliği kaydet' }));
      await waitFor(() => expect(part().getByRole('button', { name: 'Metni kaydet' })).toBeEnabled());
      expect(part().queryByText(/Kampanya artık bu kanaldan/)).not.toBeInTheDocument();
      expect(box()).toHaveValue('Bir e-posta!');
    });
  });

  it('that the server refuses says why until somebody has read it', async () => {
    answers['PUT /api/campaigns/1/segment'] = () => Response.json({ error: 'x', code: 'invalid' }, { status: 422 });
    open();
    await userEvent.type(await screen.findByRole('textbox', { name: 'Kod' }), '1');
    await userEvent.click(screen.getByRole('button', { name: 'Değişikliği kaydet' }));
    const why = await screen.findByText(/kabul etmedi/);
    await userEvent.click(within(screen.getByRole('alert')).getByRole('button'));
    expect(why).not.toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: 'Kod' })).toHaveValue('BURSA201');
  });

  it('that the server refuses goes with what is said about it', async () => {
    answers['PUT /api/campaigns/1/segment'] = () => Response.json({ error: 'x', code: 'invalid' }, { status: 422 });
    open();
    await userEvent.type(await screen.findByRole('textbox', { name: 'Kod' }), '1');
    await userEvent.click(screen.getByRole('button', { name: 'Değişikliği kaydet' }));
    expect(await screen.findByText(/kabul etmedi/)).toBeInTheDocument();
    const form = within(screen.getByRole('form', { name: 'Kural, kanallar ve teklif' }));
    await waitFor(() => expect(form.getByRole('button', { name: 'Değişikliği kaydet' })).toBeEnabled());
    await userEvent.click(form.getByRole('button', { name: 'Vazgeç' }));
    expect(screen.getByRole('textbox', { name: 'Kod' })).toHaveValue('BURSA20');
    expect(screen.queryByText(/kabul etmedi/)).not.toBeInTheDocument();
  });

  describe('that somebody changes while another tab saves one', () => {
    const elsewhere = { ...audience, criteria: [], offer: { ...audience.offer, code: 'ANKARA30' } };
    const code = () => screen.getByRole('textbox', { name: 'Kod' });
    const save = () => userEvent.click(screen.getByRole('button', { name: 'Değişikliği kaydet' }));
    /** A change that is not saved here, and then the rule of the other tab, which comes with a text. */
    const both = async (other: Partial<Campaign> = { audience: elsewhere }) => {
      answers['PUT /api/campaigns/1/content/sms'] = () => {
        const saved: Text = { ...text, version: 4, origin: 'human', body: `${text.body}!` };
        campaign = { ...campaign, version: 8, texts: { sms: { current: saved, last: null } }, ...other };
        return Response.json({ version: 4 });
      };
      open();
      await userEvent.type(await screen.findByRole('textbox', { name: 'Kod' }), '1');
      await userEvent.type(screen.getByRole('textbox', { name: 'SMS metni' }), '!');
      await userEvent.click(screen.getByRole('button', { name: 'Metni kaydet' }));
      expect(await screen.findByText(/Kaydedilen kural bu arada değişti/)).toBeInTheDocument();
    };

    it('stays as it was changed, and says so, until it is given up', async () => {
      await both();
      expect(code()).toHaveValue('BURSA201');
      expect(screen.getByRole('button', { name: 'Önizle ve onayla' })).toBeDisabled();
      // The numbers are those of the other rule.
      expect(await screen.findByText('12 müşteri. 9 SMS gidebilir.')).toBeInTheDocument();
      expect(screen.queryByText(/bu koşulun dışında kalıyor/)).not.toBeInTheDocument();
      // Also when the letter is taken back.
      await userEvent.type(code(), '{Backspace}');
      expect(code()).toHaveValue('BURSA20');
      expect(screen.getByRole('button', { name: 'Önizle ve onayla' })).toBeDisabled();
      await userEvent.click(within(screen.getByRole('form')).getByRole('button', { name: 'Vazgeç' }));
      expect(code()).toHaveValue('ANKARA30');
      expect(screen.queryByText(/Kaydedilen kural bu arada/)).not.toBeInTheDocument();
      expect(screen.getByText(/bu koşulun dışında kalıyor/)).toBeInTheDocument();
      await waitFor(() => expect(screen.getByRole('button', { name: 'Önizle ve onayla' })).toBeEnabled());
    });

    it('takes the place of the other one when it is saved', async () => {
      await both();
      answers['PUT /api/campaigns/1/segment'] = () => {
        campaign = {
          ...campaign,
          version: 9,
          audience: { ...elsewhere, offer: { ...audience.offer, code: 'BURSA201' } },
        };
        return Response.json({ version: 9 });
      };
      await save();
      await waitFor(() => expect(screen.queryByText(/Kaydedilen kural bu arada/)).not.toBeInTheDocument());
      expect(bodyOf('PUT /api/campaigns/1/segment')).toMatchObject({ offer: { code: 'BURSA201' } });
      expect(code()).toHaveValue('BURSA201');
      expect(screen.getByRole('form', { name: 'Kural, kanallar ve teklif' })).toHaveFocus();
    });

    it('stays also when the other one has no rule at all', async () => {
      await both({ audience: { ...elsewhere, segment: { scope: 'filtered', rule: null } } });
      expect(code()).toHaveValue('BURSA201');
    });

    it('goes with its sentence and its warnings', async () => {
      const warnings = [{ kind: 'unused_text', text: 'Kullanılmadı: “acele”' }];
      const all: Audience = { ...audience, criteria: [], rule: 'Bütün müşteriler.', segment: { scope: 'everyone' } };
      campaign.audience = { ...all, warnings };
      await both({ audience: { ...elsewhere, warnings: [{ kind: 'unused_text', text: 'Kullanılmadı: “hemen”' }] } });
      expect(screen.getByText('Bütün müşteriler.')).toBeInTheDocument();
      expect(screen.getByText(/acele/)).toBeInTheDocument();
      expect(screen.queryByText(/hemen/)).not.toBeInTheDocument();
      await userEvent.click(within(screen.getByRole('form')).getByRole('button', { name: 'Vazgeç' }));
      expect(screen.queryByText('Bütün müşteriler.')).not.toBeInTheDocument();
      expect(screen.getByText(/hemen/)).toBeInTheDocument();
    });

    it('is gone when it was given up, also before the campaign could be loaded after a save', async () => {
      answers['PUT /api/campaigns/1/segment'] = () => {
        delete answers['GET /api/campaigns/1'];
        return Response.json({ version: 8 });
      };
      open();
      await userEvent.type(await screen.findByRole('textbox', { name: 'Kod' }), '1');
      await save();
      expect(await screen.findByText(/Sunucuya ulaşılamıyor/)).toBeInTheDocument();
      await waitFor(() => expect(screen.getByRole('button', { name: 'Değişikliği kaydet' })).toBeEnabled());
      await userEvent.type(code(), '2');
      await userEvent.click(within(screen.getByRole('form')).getByRole('button', { name: 'Vazgeç' }));
      campaign = {
        ...campaign,
        version: 8,
        audience: { ...elsewhere, offer: { ...audience.offer, code: 'BURSA201' } },
      };
      answers['GET /api/campaigns/1'] = () => Response.json(campaign);
      answers['PUT /api/campaigns/1/content/sms'] = () => Response.json({ version: 4 });
      await userEvent.type(screen.getByRole('textbox', { name: 'SMS metni' }), '!');
      await userEvent.click(screen.getByRole('button', { name: 'Metni kaydet' }));
      await waitFor(() => expect(code()).toHaveValue('BURSA201'));
      expect(screen.queryByText(/Kaydedilen kural bu arada/)).not.toBeInTheDocument();
    });

    it.each([
      ['a letter more', '2', 'BURSA2012'],
      ['a letter taken back', '{Backspace}', 'BURSA20'],
    ])('keeps what is changed after a save that could not be loaded: %s', async (_, typed, want) => {
      answers['PUT /api/campaigns/1/segment'] = () => {
        delete answers['GET /api/campaigns/1'];
        return Response.json({ version: 8 });
      };
      open();
      await userEvent.type(await screen.findByRole('textbox', { name: 'Kod' }), '1');
      await save();
      expect(await screen.findByText(/Sunucuya ulaşılamıyor/)).toBeInTheDocument();
      await waitFor(() => expect(screen.getByRole('button', { name: 'Değişikliği kaydet' })).toBeEnabled());
      await userEvent.type(code(), typed);
      expect(screen.getByRole('button', { name: 'Önizle ve onayla' })).toBeDisabled();
      campaign = {
        ...campaign,
        version: 8,
        audience: { ...elsewhere, offer: { ...audience.offer, code: 'BURSA201' } },
      };
      answers['GET /api/campaigns/1'] = () => Response.json(campaign);
      answers['PUT /api/campaigns/1/content/sms'] = () => Response.json({ version: 4 });
      await userEvent.type(screen.getByRole('textbox', { name: 'SMS metni' }), '!');
      await userEvent.click(screen.getByRole('button', { name: 'Metni kaydet' }));
      await waitFor(() => expect(screen.queryByText(/Sunucuya ulaşılamıyor/)).not.toBeInTheDocument());
      expect(code()).toHaveValue(want);
      expect(screen.getByRole('button', { name: 'Değişikliği kaydet' })).toBeEnabled();
      expect(screen.getByRole('button', { name: 'Önizle ve onayla' })).toBeDisabled();
      await userEvent.click(within(screen.getByRole('form')).getByRole('button', { name: 'Vazgeç' }));
      expect(code()).toHaveValue('BURSA201');
    });
  });

  it('that no rule language knows any more is not counted', async () => {
    campaign.rule_problem = 'x';
    open();
    expect(await screen.findByText(/kuralı artık geçerli değil/)).toBeInTheDocument();
    expect(times('GET /api/campaigns/1/reach')).toBe(0);
  });

  it('that the server refuses is told about in the words of the page', async () => {
    answers['PUT /api/campaigns/1/segment'] = () =>
      Response.json({ error: 'x', code: 'invalid', problems: ['an English sentence'] }, { status: 422 });
    open();
    await userEvent.type(await screen.findByRole('textbox', { name: 'Kod' }), '1');
    await userEvent.click(screen.getByRole('button', { name: 'Değişikliği kaydet' }));
    expect(await screen.findByText(/Sunucu bunu bu hâliyle kabul etmedi/)).toBeInTheDocument();
    expect(screen.queryByText('an English sentence')).not.toBeInTheDocument();
  });

  it('shows the condition of a phrase, and who can be reached', async () => {
    open();
    const phrases = await screen.findByRole('list', { name: "Brief'teki ifadeler" });
    expect(within(phrases).getByText('şehri Bursa olanlar')).toBeInTheDocument();
    expect(await screen.findByText('12 müşteri. 9 SMS gidebilir.')).toBeInTheDocument();
    expect(screen.getByText('SMS: 2 kişinin izni yok, 1 kişinin adresi yok.')).toBeInTheDocument();
  });
});

describe('what is changed and not saved', () => {
  it.each([
    ['a text', 'SMS metni'],
    ['the rule', 'Kod'],
  ])('%s holds up a new reading and the approval', async (_, name) => {
    open();
    const again = await screen.findByRole('button', { name: 'Yeniden okut' });
    const send = screen.getByRole('button', { name: 'Önizle ve onayla' });
    expect(send).toBeEnabled();
    await userEvent.type(screen.getByRole('textbox', { name }), '1');
    expect(again).toBeDisabled();
    expect(screen.getByRole('button', { name: "Brief'i değiştir" })).toBeDisabled();
    expect(send).toBeDisabled();
    expect(screen.getAllByText('Önce değişikliği kaydedin ya da vazgeçin.')).toHaveLength(2);
    await userEvent.click(screen.getByRole('button', { name: 'Vazgeç' }));
    expect(again).toBeEnabled();
    expect(send).toBeEnabled();
  });
});

describe('another brief', () => {
  const write = async () => {
    open();
    await userEvent.click(await screen.findByRole('button', { name: "Brief'i değiştir" }));
    await userEvent.type(screen.getByRole('textbox', { name: 'Brief' }), ' yazalım');
  };

  it('that is written and not read holds up the approval of the one before', async () => {
    await write();
    const brief = within(screen.getByRole('region', { name: 'Brief' }));
    expect(brief.queryByText(/Önce değişikliği kaydedin/)).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Önizle ve onayla' })).toBeDisabled();
    await userEvent.click(screen.getByRole('button', { name: 'Vazgeç' }));
    expect(brief.queryByText(/Önce değişikliği kaydedin/)).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Önizle ve onayla' })).toBeEnabled();
  });

  it('is not read over a rule that is changed and not saved', async () => {
    await write();
    expect(screen.getByRole('button', { name: 'Kitleyi bul' })).toBeEnabled();
    await userEvent.type(screen.getByRole('textbox', { name: 'Kod' }), '1');
    expect(screen.getByRole('button', { name: 'Kitleyi bul' })).toBeDisabled();
    const brief = within(screen.getByRole('region', { name: 'Brief' }));
    expect(brief.getByText('Önce değişikliği kaydedin ya da vazgeçin.')).toBeInTheDocument();
  });

  it('that says the same is not sent, and one that the server refuses says why', async () => {
    answers['PUT /api/campaigns/1/brief'] = () => Response.json({ error: 'x', code: 'invalid' }, { status: 422 });
    await write();
    const box = screen.getByRole('textbox', { name: 'Brief' });
    const button = screen.getByRole('button', { name: 'Kitleyi bul' });
    await userEvent.click(button);
    expect(await screen.findByText(/kabul etmedi/)).toBeInTheDocument();
    expect(box).toHaveValue(`${campaign.brief} yazalım`);
    await userEvent.clear(box);
    await userEvent.type(box, campaign.brief);
    expect(button).toBeDisabled();
    // What is said about it goes with it.
    await userEvent.click(screen.getByRole('button', { name: 'Vazgeç' }));
    await userEvent.click(screen.getByRole('button', { name: "Brief'i değiştir" }));
    expect(screen.queryByText(/kabul etmedi/)).not.toBeInTheDocument();
  });

  it('takes no letters while it is read, which would be gone after that', async () => {
    let answer: (response: Response) => void = () => undefined;
    const slow = new Promise<Response>((done) => (answer = done));
    const others = fetch;
    vi.stubGlobal('fetch', (path: string, init?: RequestInit) => {
      const response = others(path, init);
      return path.endsWith('/audience') ? slow : response;
    });
    answers['PUT /api/campaigns/1/brief'] = () => Response.json({});
    answers['POST /api/campaigns/1/audience'] = () => Response.json({});
    await write();
    await userEvent.click(screen.getByRole('button', { name: 'Kitleyi bul' }));
    expect(await screen.findByRole('progressbar', { name: 'Brief okunuyor' })).toBeInTheDocument();
    const box = screen.getByRole('textbox', { name: 'Brief' });
    await userEvent.type(box, ' ek');
    expect(box).toHaveValue(`${campaign.brief} yazalım`);
    expect(screen.getByRole('button', { name: 'Vazgeç' })).toBeDisabled();
    answer(readAs('ready', true));
    await waitFor(() => expect(box).not.toBeInTheDocument());
  });

  it('lets nobody type into the texts that go with it, and into those that stay when only the rule is saved', async () => {
    const others = fetch;
    const never = new Promise<Response>(() => undefined);
    vi.stubGlobal('fetch', (path: string, init?: RequestInit) => (init?.method === 'PUT' ? never : others(path, init)));
    await write();
    const texts = screen.getByRole('region', { name: 'Mesajlar' });
    expect(texts).not.toHaveAttribute('inert');
    await userEvent.click(screen.getByRole('button', { name: 'Kitleyi bul' }));
    expect(texts).toHaveAttribute('inert');
    cleanup();
    open();
    await userEvent.type(await screen.findByRole('textbox', { name: 'Kod' }), '1');
    await userEvent.click(screen.getByRole('button', { name: 'Değişikliği kaydet' }));
    expect(screen.getByRole('button', { name: 'Değişikliği kaydet' })).toBeDisabled();
    expect(screen.getByRole('region', { name: 'Mesajlar' })).not.toHaveAttribute('inert');
  });

  it('is sent once, however often the button is pressed', async () => {
    let answer: (response: Response) => void = () => undefined;
    const slow = new Promise<Response>((done) => (answer = done));
    const others = fetch;
    vi.stubGlobal('fetch', (path: string, init?: RequestInit) => {
      const response = others(path, init);
      return path.endsWith('/brief') ? slow : response;
    });
    answers['PUT /api/campaigns/1/brief'] = () => Response.json({});
    answers['POST /api/campaigns/1/audience'] = () => readAs('ready', true);
    await write();
    const button = screen.getByRole('button', { name: 'Kitleyi bul' });
    await userEvent.click(button);
    expect(button).toBeDisabled();
    answer(Response.json({}));
    await waitFor(() => expect(times('POST /api/campaigns/1/audience')).toBe(1));
    expect(times('PUT /api/campaigns/1/brief')).toBe(1);
  });
});

describe('the approval', () => {
  const change = async () => {
    open();
    await userEvent.click(await screen.findByRole('button', { name: 'Önizle ve onayla' }));
    return screen.findByRole('dialog');
  };

  it('of every customer needs a word of its own', async () => {
    campaign.audience = { ...audience, criteria: [], rule: 'Bütün müşteriler.', segment: { scope: 'everyone' } };
    open();
    const button = await screen.findByRole('button', { name: 'Önizle ve onayla' });
    expect(button).toBeDisabled();
    await userEvent.click(screen.getByRole('checkbox', { name: /Kitle bütün müşteriler/ }));
    await userEvent.click(button);
    expect(await screen.findByRole('dialog')).toBeInTheDocument();
    expect(bodyOf('POST /api/campaigns/1/review')).toEqual({ version: 7, everyone: true });
  });

  it('of a rule that leaves nobody out needs it too', async () => {
    answers['GET /api/campaigns/1/reach'] = () => counted({ matched: 400, everyone: true });
    open();
    const word = await screen.findByRole('checkbox', { name: 'Kitle bütün müşteriler, bunu istiyorum' });
    expect(screen.getByRole('button', { name: 'Önizle ve onayla' })).toBeDisabled();
    await userEvent.click(word);
    await userEvent.click(screen.getByRole('button', { name: 'Önizle ve onayla' }));
    expect(await screen.findByRole('dialog')).toBeInTheDocument();
    expect(bodyOf('POST /api/campaigns/1/review')).toEqual({ version: 7, everyone: true });
  });

  it('of a rule that leaves nobody out any more asks for the word after the refusal', async () => {
    answers['POST /api/campaigns/1/review'] = () => {
      answers['GET /api/campaigns/1/reach'] = () => counted({ matched: 4815, customers: 5000, everyone: true });
      return Response.json({ error: 'x', code: 'everyone' }, { status: 422 });
    };
    open();
    await screen.findByText('12 müşteri. 9 SMS gidebilir.');
    expect(screen.queryByRole('checkbox', { name: /Kitle bütün müşteriler/ })).not.toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'Önizle ve onayla' }));
    // The customers are counted again, so that the box says how many it is about.
    expect(
      await screen.findByRole('checkbox', { name: /^Kitle neredeyse herkes: 5\.000 müşteriden 4\.815/ }),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Önizle ve onayla' })).toBeDisabled();
    expect(screen.getByText('Önce yukarıdaki kutuyu işaretleyin.')).toBeInTheDocument();
  });

  it('of nearly every customer says how many they are, and asks again for another audience', async () => {
    answers['GET /api/campaigns/1/reach'] = () => counted({ matched: 4815, customers: 5000, everyone: true });
    answers['PUT /api/campaigns/1/segment'] = () => {
      campaign = { ...campaign, version: 8 };
      return Response.json({});
    };
    open();
    const name = 'Kitle neredeyse herkes: 5.000 müşteriden 4.815 müşteri. Bunu istiyorum';
    const word = await screen.findByRole('checkbox', { name });
    await userEvent.click(word);
    expect(screen.getByRole('button', { name: 'Önizle ve onayla' })).toBeEnabled();
    await userEvent.type(screen.getByRole('textbox', { name: 'Kod' }), '1');
    await userEvent.click(screen.getByRole('button', { name: 'Değişikliği kaydet' }));
    await waitFor(() => expect(screen.getByRole('checkbox', { name })).not.toBeChecked());
    expect(screen.getByRole('button', { name: 'Önizle ve onayla' })).toBeDisabled();
  });

  it('of nearly everyone can be meant also when the numbers cannot be loaded', async () => {
    answers['POST /api/campaigns/1/review'] = () => {
      delete answers['GET /api/campaigns/1/reach'];
      return Response.json({ error: 'x', code: 'everyone' }, { status: 422 });
    };
    open();
    await screen.findByText('12 müşteri. 9 SMS gidebilir.');
    await userEvent.click(screen.getByRole('button', { name: 'Önizle ve onayla' }));
    const word = await screen.findByRole('checkbox', { name: 'Kitle neredeyse herkes, bunu istiyorum' });
    await userEvent.click(word);
    // The box stays when what the server said is closed.
    await userEvent.click(
      within(screen.getByText(/ya da neredeyse hepsi/).closest('[role=alert]') as HTMLElement).getByRole('button'),
    );
    expect(word).toBeChecked();
    answers['POST /api/campaigns/1/review'] = () => Response.json(review, { status: 201 });
    await userEvent.click(screen.getByRole('button', { name: 'Önizle ve onayla' }));
    expect(await screen.findByRole('dialog')).toBeInTheDocument();
    expect(bodyOf('POST /api/campaigns/1/review')).toEqual({ version: 7, everyone: true });
  });

  it('of an audience that was saved elsewhere is not opened: the new one is shown, and the word is asked for again', async () => {
    answers['GET /api/campaigns/1/reach'] = () => counted({ matched: 4815, customers: 5000, everyone: true });
    answers['POST /api/campaigns/1/review'] = () => {
      campaign = {
        ...campaign,
        version: 8,
        audience: { ...audience, criteria: [], offer: { ...audience.offer, code: 'ANKARA30' } },
      };
      return Response.json({ error: 'x', code: 'moved' }, { status: 409 });
    };
    open();
    await userEvent.click(await screen.findByRole('checkbox', { name: /^Kitle neredeyse herkes/ }));
    await userEvent.click(screen.getByRole('button', { name: 'Önizle ve onayla' }));
    await waitFor(() => expect(screen.getByRole('textbox', { name: 'Kod' })).toHaveValue('ANKARA30'));
    // Once, in the place that asked.
    expect(screen.getByText(/Kampanya bu arada değişti/)).toBeInTheDocument();
    expect(await screen.findByRole('checkbox', { name: /^Kitle neredeyse herkes/ })).not.toBeChecked();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    // It is not said once more about something that the person does here later.
    answers['PUT /api/campaigns/1/segment'] = () => {
      const none = { ...audience, criteria: [], segment: { scope: 'filtered' as const, rule: null } };
      campaign = { ...campaign, version: 9, audience: none };
      return Response.json({});
    };
    await userEvent.type(screen.getByRole('textbox', { name: 'Kod' }), '1');
    await userEvent.click(screen.getByRole('button', { name: 'Değişikliği kaydet' }));
    await waitFor(() => expect(screen.queryByRole('heading', { name: 'Gönderim' })).not.toBeInTheDocument());
    expect(screen.queryByText(/Kampanya bu arada değişti/)).not.toBeInTheDocument();
  });

  it('of an audience that was saved elsewhere is told of once, and not of what the person saves after that', async () => {
    answers['POST /api/campaigns/1/review'] = () => {
      campaign = {
        ...campaign,
        version: 8,
        audience: { ...audience, criteria: [], offer: { ...audience.offer, code: 'ANKARA30' } },
      };
      return Response.json({ error: 'x', code: 'moved' }, { status: 409 });
    };
    open();
    await userEvent.click(await screen.findByRole('button', { name: 'Önizle ve onayla' }));
    expect(await screen.findByText(/Kampanya bu arada değişti/)).toBeInTheDocument();
    answers['PUT /api/campaigns/1/segment'] = () => {
      const mine = { ...audience, criteria: [], offer: { ...audience.offer, code: 'ANKARA301' } };
      campaign = { ...campaign, version: 9, audience: mine };
      return Response.json({});
    };
    await userEvent.type(screen.getByRole('textbox', { name: 'Kod' }), '1');
    await userEvent.click(screen.getByRole('button', { name: 'Değişikliği kaydet' }));
    await waitFor(() => expect(screen.queryByText(/Kampanya bu arada değişti/)).not.toBeInTheDocument());
    expect(screen.getByRole('heading', { name: 'Gönderim' })).toBeInTheDocument();
  });

  it('that is refused twice because the audience moved is told about both times', async () => {
    answers['POST /api/campaigns/1/review'] = () => {
      const version = (campaign.version ?? 0) + 1;
      const moved = { ...audience, criteria: [], offer: { ...audience.offer, code: `V${version}` } };
      campaign = { ...campaign, version, audience: moved };
      return Response.json({ error: 'x', code: 'moved' }, { status: 409 });
    };
    open();
    for (const code of ['V8', 'V9']) {
      const button = await screen.findByRole('button', { name: 'Önizle ve onayla' });
      await waitFor(() => expect(button).toBeEnabled());
      await userEvent.click(button);
      await waitFor(() => expect(screen.getByRole('textbox', { name: 'Kod' })).toHaveValue(code));
      expect(screen.getByText(/Kampanya bu arada değişti/)).toBeInTheDocument();
    }
  });

  it('that comes before a change is saved is told, and that the change is not in it', async () => {
    answers['PUT /api/campaigns/1/segment'] = () => {
      campaign = { ...campaign, status: 'sending' };
      return Response.json({ error: 'x', code: 'approved' }, { status: 409 });
    };
    open();
    await userEvent.type(await screen.findByRole('textbox', { name: 'Kod' }), '1');
    await userEvent.click(screen.getByRole('button', { name: 'Değişikliği kaydet' }));
    expect(await screen.findByText(/Kaydetmediğiniz değişiklikler gönderilmedi/)).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Gönderiliyor' })).toBeInTheDocument();
    // Whoever opens a campaign that has been sent hears nothing of the kind.
    cleanup();
    open();
    expect(await screen.findByRole('heading', { name: 'Gönderiliyor' })).toBeInTheDocument();
    expect(screen.queryByText(/bu arada onaylandı/)).not.toBeInTheDocument();
  });

  it('that somebody else gave from another preview is told, over what really went out', async () => {
    let arrive: (response: Response) => void = () => undefined;
    answers['POST /api/campaigns/1/approve'] = () => {
      const others = fetch;
      vi.stubGlobal('fetch', (path: string, init?: RequestInit) =>
        path === '/api/campaigns/1' ? new Promise<Response>((r) => (arrive = r)) : others(path, init),
      );
      return Response.json({ error: 'x', code: 'approved_other' }, { status: 409 });
    };
    const dialog = await change();
    await userEvent.click(within(dialog).getByRole('checkbox'));
    await userEvent.click(within(dialog).getByRole('button', { name: '9 SMS gönder' }));
    expect(await screen.findByText(/Giden mesajlar sizin gördüğünüzden farklı olabilir/)).toBeInTheDocument();
    // What this page had did not go out.
    expect(screen.queryByText(/şehri Bursa olanlar/)).not.toBeInTheDocument();
    arrive(Response.json({ ...campaign, status: 'sending', rule: 'şehri Ankara olanlar' }));
    expect(await screen.findByText('şehri Ankara olanlar')).toBeInTheDocument();
    expect(screen.queryByText(/bu arada onaylandı/)).not.toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Gönderiliyor' })).toHaveFocus();
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
  });

  it('says what the dearest SMS costs, also when the longest one costs less', async () => {
    const sms = review.channels.sms;
    answers['POST /api/campaigns/1/review'] = () =>
      Response.json({ ...review, channels: { sms: { ...sms, most_parts: 2 } } }, { status: 201 });
    expect(within(await change()).getByText('Bir SMS en fazla 2 SMS olarak ücretlenir.')).toBeInTheDocument();
    cleanup();
    answers['POST /api/campaigns/1/review'] = () =>
      Response.json({ ...review, channels: { sms: { ...sms, most_parts: 1 } } }, { status: 201 });
    expect(within(await change()).queryByText(/olarak ücretlenir/)).not.toBeInTheDocument();
  });

  it('of everybody is meant for one audience, and asked for again when another one is everybody too', async () => {
    const everybody = (is: boolean) => {
      answers['GET /api/campaigns/1/reach'] = () => counted(is ? { matched: 400, everyone: true } : {});
    };
    let everyone = true;
    answers['PUT /api/campaigns/1/segment'] = () => {
      everyone = !everyone;
      everybody(everyone);
      campaign = { ...campaign, version: (campaign.version ?? 0) + 1 };
      return Response.json({ version: campaign.version });
    };
    everybody(true);
    open();
    const name = 'Kitle bütün müşteriler, bunu istiyorum';
    await userEvent.click(await screen.findByRole('checkbox', { name }));
    await userEvent.type(screen.getByRole('textbox', { name: 'Kod' }), '1');
    await userEvent.click(screen.getByRole('button', { name: 'Değişikliği kaydet' }));
    await waitFor(() => expect(screen.queryByRole('checkbox', { name })).not.toBeInTheDocument());
    await userEvent.type(screen.getByRole('textbox', { name: 'Kod' }), '1');
    await userEvent.click(screen.getByRole('button', { name: 'Değişikliği kaydet' }));
    expect(await screen.findByRole('checkbox', { name })).not.toBeChecked();
    expect(screen.getByRole('button', { name: 'Önizle ve onayla' })).toBeDisabled();
  });

  it('of every customer waits again when the word is taken back', async () => {
    campaign.audience = { ...audience, criteria: [], rule: 'Bütün müşteriler.', segment: { scope: 'everyone' } };
    open();
    const word = await screen.findByRole('checkbox', { name: /Kitle bütün müşteriler/ });
    await userEvent.click(word);
    expect(screen.getByRole('button', { name: 'Önizle ve onayla' })).toBeEnabled();
    await userEvent.click(word);
    expect(screen.getByRole('button', { name: 'Önizle ve onayla' })).toBeDisabled();
  });

  it('that was given here is not told as the one of somebody else', async () => {
    answers['POST /api/campaigns/1/approve'] = () => {
      campaign = { ...campaign, status: 'sending' };
      return Response.json({});
    };
    const dialog = await change();
    await userEvent.click(within(dialog).getByRole('checkbox'));
    await userEvent.click(within(dialog).getByRole('button', { name: '9 SMS gönder' }));
    expect(await screen.findByRole('heading', { name: 'Gönderiliyor' })).toBeInTheDocument();
    expect(screen.queryByText(/bu arada onaylandı/)).not.toBeInTheDocument();
  });

  it('that was given in another tab is seen here, and how far the sending has come', async () => {
    answers['POST /api/campaigns/1/review'] = () => {
      campaign = { ...campaign, status: 'sending' };
      return Response.json({ error: 'x', code: 'approved' }, { status: 409 });
    };
    open();
    await userEvent.click(await screen.findByRole('button', { name: 'Önizle ve onayla' }));
    expect(await screen.findByRole('heading', { name: 'Gönderiliyor' })).toHaveFocus();
    expect(screen.getByText(/Bu kampanya bu arada onaylandı/)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Önizle ve onayla' })).not.toBeInTheDocument();
  });

  it('that comes before a text or another brief is saved is told too', async () => {
    const approved = () => {
      campaign = { ...campaign, status: 'sending' };
      return Response.json({ error: 'x', code: 'approved' }, { status: 409 });
    };
    answers['PUT /api/campaigns/1/content/sms'] = approved;
    answers['PUT /api/campaigns/1/brief'] = approved;
    open();
    await userEvent.type(await screen.findByRole('textbox', { name: 'SMS metni' }), ', selam');
    await userEvent.click(screen.getByRole('button', { name: 'Metni kaydet' }));
    expect(await screen.findByRole('heading', { name: 'Gönderiliyor' })).toBeInTheDocument();
    expect(screen.getByText(/Kaydetmediğiniz değişiklikler gönderilmedi/)).toBeInTheDocument();
    cleanup();
    campaign = { ...campaign, status: 'draft' };
    open();
    await userEvent.click(await screen.findByRole('button', { name: "Brief'i değiştir" }));
    await userEvent.type(screen.getByRole('textbox', { name: 'Brief' }), ' yazalım');
    await userEvent.click(screen.getByRole('button', { name: 'Kitleyi bul' }));
    expect(await screen.findByRole('heading', { name: 'Gönderiliyor' })).toBeInTheDocument();
    expect(times('POST /api/campaigns/1/audience')).toBe(0);
  });

  it('whose answer was lost is the one of this page when the button is pressed again', async () => {
    // The server knows the review, sends nothing for the second time, and does not call it a mistake.
    answers['POST /api/campaigns/1/approve'] = () => {
      campaign = { ...campaign, status: 'sending' };
      return Response.json({ already: true, channels: {} });
    };
    const dialog = await change();
    await userEvent.click(within(dialog).getByRole('checkbox'));
    await userEvent.click(within(dialog).getByRole('button', { name: '9 SMS gönder' }));
    expect(await screen.findByRole('heading', { name: 'Gönderiliyor' })).toHaveFocus();
    expect(screen.queryByText(/onaylandı/)).not.toBeInTheDocument();
  });

  it('that somebody else gave is loaded again until what went out is here', async () => {
    answers['POST /api/campaigns/1/approve'] = () => {
      delete answers['GET /api/campaigns/1'];
      return Response.json({ error: 'x', code: 'approved_other' }, { status: 409 });
    };
    const dialog = await change();
    await userEvent.click(within(dialog).getByRole('checkbox'));
    await userEvent.click(within(dialog).getByRole('button', { name: '9 SMS gönder' }));
    expect(await screen.findByText(/başka bir önizlemeden onaylandı/)).toBeInTheDocument();
    const heading = screen.getByRole('heading', { name: 'Gönderiliyor' });
    expect(heading).toHaveFocus();
    for (const name of ['Kitle', 'Mesajlar']) expect(screen.queryByRole('region', { name })).not.toBeInTheDocument();
    expect(screen.queryByText(/podcast dinleyen/)).not.toBeInTheDocument();
    // It is asked for again, as the page does with the numbers.
    campaign = { ...campaign, status: 'sending', brief: 'Öbür brief', rule: 'Öbür sekmenin kuralı' };
    answers['GET /api/campaigns/1'] = () => Response.json(campaign);
    expect(await screen.findByText('Öbür sekmenin kuralı', {}, { timeout: 4000 })).toBeInTheDocument();
    expect(screen.getByText('Öbür brief')).toBeInTheDocument();
    expect(heading).toHaveFocus();
  });

  it('that is refused because the rule is another one by now shows that rule', async () => {
    answers['POST /api/campaigns/1/review'] = () => {
      answers['GET /api/campaigns/1/reach'] = () => counted({ matched: 400, everyone: true });
      const all: Audience = { ...audience, criteria: [], rule: 'Bütün müşteriler.', segment: { scope: 'everyone' } };
      campaign = { ...campaign, version: 8, rule: all.rule, audience: all };
      return Response.json({ error: 'x', code: 'moved' }, { status: 409 });
    };
    open();
    await userEvent.click(await screen.findByRole('button', { name: 'Önizle ve onayla' }));
    expect(await screen.findByText('Bütün müşteriler.')).toBeInTheDocument();
    expect(await screen.findByRole('checkbox', { name: /Kitle bütün müşteriler/ })).not.toBeChecked();
    // Why nothing was opened stays, next to the button.
    expect(screen.getByText(/Kampanya bu arada değişti/)).toBeInTheDocument();
  });

  it('that is refused leaves the keyboard where it is, also after the rule was saved here', async () => {
    answers['PUT /api/campaigns/1/segment'] = () => {
      campaign = { ...campaign, version: 8 };
      return Response.json({ version: 8 });
    };
    open();
    await userEvent.type(await screen.findByRole('textbox', { name: 'Kod' }), '1');
    await userEvent.click(screen.getByRole('button', { name: 'Değişikliği kaydet' }));
    const form = () => screen.getByRole('form', { name: 'Kural, kanallar ve teklif' });
    await waitFor(() => expect(form()).toHaveFocus());
    const button = screen.getByRole('button', { name: 'Önizle ve onayla' });
    await waitFor(() => expect(button).toBeEnabled());
    answers['POST /api/campaigns/1/review'] = () => {
      answers['GET /api/campaigns/1/reach'] = () => counted({ matched: 400, everyone: true });
      const all: Audience = { ...audience, criteria: [], rule: 'Bütün müşteriler.', segment: { scope: 'everyone' } };
      campaign = { ...campaign, version: 9, rule: all.rule, audience: all };
      return Response.json({ error: 'x', code: 'everyone' }, { status: 422 });
    };
    await userEvent.click(button);
    // The numbers of version 9 are asked for when its form is there.
    expect(await screen.findByText('400 müşteri. 9 SMS gidebilir.')).toBeInTheDocument();
    expect(form()).not.toHaveFocus();
  });

  it('that is refused because somebody edited shows what there is now behind the dialog', async () => {
    answers['POST /api/campaigns/1/approve'] = () => {
      const other = { ...audience, criteria: [], offer: { ...audience.offer, code: 'ANKARA30' } };
      campaign = { ...campaign, version: 8, audience: other };
      const changed = { left: [], left_count: 0, joined: [], joined_count: 0, texts: 0, edited: true, everyone: false };
      return Response.json({ error: 'x', code: 'changed', changed }, { status: 409 });
    };
    const dialog = await change();
    await userEvent.click(within(dialog).getByRole('checkbox'));
    await userEvent.click(within(dialog).getByRole('button', { name: '9 SMS gönder' }));
    await waitFor(() => expect(screen.getByRole('textbox', { name: 'Kod', hidden: true })).toHaveValue('ANKARA30'));
    expect(within(dialog).getByText(/ya da metni düzenlendi/)).toBeInTheDocument();
  });

  it('of a campaign that has another brief by now still says that nothing was sent', async () => {
    const anotherBrief = { brief: 'Başka bir brief', rule: '', version: undefined, audience: undefined, texts: {} };
    answers['POST /api/campaigns/1/approve'] = () => {
      campaign = { ...campaign, ...anotherBrief };
      const changed = { left: [], left_count: 0, joined: [], joined_count: 0, texts: 0, edited: true, everyone: false };
      return Response.json({ error: 'x', code: 'changed', changed }, { status: 409 });
    };
    const dialog = await change();
    await userEvent.click(within(dialog).getByRole('checkbox'));
    await userEvent.click(within(dialog).getByRole('button', { name: '9 SMS gönder' }));
    // This button is there once the campaign without an audience is loaded.
    const read = await screen.findByRole('button', { name: 'Kitleyi bul', hidden: true });
    expect(screen.getByText(/hiçbir şey gönderilmedi/)).toBeInTheDocument();
    // The next reading is another matter.
    answers['POST /api/campaigns/1/audience'] = () => Response.json({ error: 'x', code: 'no_answer' }, { status: 502 });
    await userEvent.click(read);
    expect(await screen.findByText(/Claude cevap vermedi/)).toBeInTheDocument();
    expect(screen.queryByText(/hiçbir şey gönderilmedi/)).not.toBeInTheDocument();
  });

  it('of a campaign that has no audience by now says so until somebody has read it', async () => {
    answers['POST /api/campaigns/1/review'] = () => {
      campaign = {
        ...campaign,
        brief: 'Başka bir brief',
        rule: '',
        version: undefined,
        audience: undefined,
        texts: {},
      };
      return Response.json({ error: 'x', code: 'moved' }, { status: 409 });
    };
    open();
    await userEvent.click(await screen.findByRole('button', { name: 'Önizle ve onayla' }));
    expect(await screen.findByRole('button', { name: 'Kitleyi bul' })).toBeInTheDocument();
    const why = screen.getByText(/Kampanya bu arada değişti/);
    await userEvent.click(within(screen.getByRole('alert')).getByRole('button'));
    expect(why).not.toBeInTheDocument();
  });

  it('that is refused says why until somebody has read it', async () => {
    answers['POST /api/campaigns/1/review'] = () => Response.json({ error: 'x', code: 'nobody' }, { status: 422 });
    open();
    await userEvent.click(await screen.findByRole('button', { name: 'Önizle ve onayla' }));
    const why = await screen.findByText(/mesaj alabilecek kimse yok/);
    await userEvent.click(within(screen.getByRole('alert')).getByRole('button'));
    expect(why).not.toBeInTheDocument();
  });

  it('that is refused says why until somebody does something about it', async () => {
    answers['POST /api/campaigns/1/review'] = () => Response.json({ error: 'x', code: 'nobody' }, { status: 422 });
    open();
    await userEvent.click(await screen.findByRole('button', { name: 'Önizle ve onayla' }));
    expect(await screen.findByText(/mesaj alabilecek kimse yok/)).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole('button', { name: 'Önizle ve onayla' })).toBeEnabled());
    await userEvent.type(screen.getByRole('textbox', { name: 'Kod' }), '1');
    expect(screen.queryByText(/mesaj alabilecek kimse yok/)).not.toBeInTheDocument();
  });

  it('that is refused says why once, and not again about something that the person does later', async () => {
    answers['POST /api/campaigns/1/review'] = () => {
      delete answers['GET /api/campaigns/1'];
      return Response.json({ error: 'x', code: 'nobody' }, { status: 422 });
    };
    open();
    await userEvent.click(await screen.findByRole('button', { name: 'Önizle ve onayla' }));
    expect(await screen.findByText(/mesaj alabilecek kimse yok/)).toBeInTheDocument();
    // The campaign could not be loaded, and the reason still stands there once.
    expect(await screen.findByText(/Sunucuya ulaşılamıyor/)).toBeInTheDocument();
    expect(screen.getByText(/mesaj alabilecek kimse yok/)).toBeInTheDocument();
    const load = (next: Partial<Campaign>) => {
      campaign = { ...campaign, ...next };
      answers['GET /api/campaigns/1'] = () => Response.json(campaign);
      return Response.json({ version: campaign.version });
    };
    answers['PUT /api/campaigns/1/segment'] = () => load({ version: 8 });
    await userEvent.type(screen.getByRole('textbox', { name: 'Kod' }), '1');
    await userEvent.click(screen.getByRole('button', { name: 'Değişikliği kaydet' }));
    await waitFor(() => expect(screen.getByRole('textbox', { name: 'Kod' })).toHaveValue('BURSA20'));
    const none: Audience = { ...audience, criteria: [], segment: { scope: 'filtered', rule: null } };
    answers['PUT /api/campaigns/1/segment'] = () => load({ version: 9, audience: none });
    await userEvent.type(screen.getByRole('textbox', { name: 'Kod' }), '1');
    await userEvent.click(screen.getByRole('button', { name: 'Değişikliği kaydet' }));
    await waitFor(() => expect(screen.queryByRole('heading', { name: 'Gönderim' })).not.toBeInTheDocument());
    expect(screen.queryByText(/mesaj alabilecek kimse yok/)).not.toBeInTheDocument();
  });

  it('that cannot be previewed without a connection leaves no message behind when there is one again', async () => {
    open();
    const button = await screen.findByRole('button', { name: 'Önizle ve onayla' });
    const all = answers;
    answers = {};
    await userEvent.click(button);
    expect(await screen.findByText(/Sunucuya ulaşılamıyor/)).toBeInTheDocument();
    answers = all;
    await waitFor(() => expect(button).toBeEnabled());
    await userEvent.click(button);
    await userEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Vazgeç' }));
    await waitFor(() => expect(screen.queryByText(/Sunucuya ulaşılamıyor/)).not.toBeInTheDocument());
  });

  it('waits for the texts, and says so', async () => {
    campaign.texts = {};
    open();
    expect(await screen.findByText('Önce SMS metnini yazdırın.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Önizle ve onayla' })).toBeDisabled();
  });

  it('sends only after what is listed was accepted', async () => {
    answers['POST /api/campaigns/1/approve'] = () => {
      campaign = { ...campaign, status: 'sending' };
      return Response.json({});
    };
    const dialog = await change();
    const send = within(dialog).getByRole('button', { name: '9 SMS gönder' });
    // The box can be out of sight, so the button says what it waits for.
    expect(send).toBeDisabled();
    expect(send).toHaveAccessibleDescription('Önce listeyi görüp kutuyu işaretleyin.');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Listeye git' }));
    expect(within(dialog).getByRole('checkbox')).toHaveFocus();
    await userEvent.click(within(dialog).getByRole('checkbox'));
    expect(within(dialog).queryByRole('button', { name: 'Listeye git' })).not.toBeInTheDocument();
    await userEvent.click(send);
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(bodyOf('POST /api/campaigns/1/approve')).toEqual({ review: 5, accepted: true });
    // The keyboard goes on where the sending is told about.
    expect(screen.getByRole('heading', { name: 'Gönderiliyor' })).toHaveFocus();
    expect(screen.getByRole('heading', { level: 1, name: 'Kampanya 1' })).toBeInTheDocument();
  });

  it('is not opened over something that was typed while it was on its way', async () => {
    let answer: (response: Response) => void = () => undefined;
    const slow = new Promise<Response>((done) => (answer = done));
    const others = fetch;
    vi.stubGlobal('fetch', (path: string, init?: RequestInit) =>
      path.endsWith('/review') ? slow : others(path, init),
    );
    open();
    await userEvent.click(await screen.findByRole('button', { name: 'Önizle ve onayla' }));
    await userEvent.type(screen.getByRole('textbox', { name: 'SMS metni' }), '!');
    await act(async () => {
      answer(Response.json(review, { status: 201 }));
      await slow;
    });
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(screen.getByRole('textbox', { name: 'SMS metni' })).toHaveValue('Merhaba {{first_name}}!');
    const approval = within(screen.getByRole('region', { name: 'Gönderim' }));
    expect(approval.getByText('Önce değişikliği kaydedin ya da vazgeçin.')).toBeInTheDocument();
    // Without it there is a preview again, for who asks for one.
    vi.stubGlobal('fetch', others);
    await userEvent.click(within(screen.getByRole('region', { name: 'SMS' })).getByRole('button', { name: 'Vazgeç' }));
    await userEvent.click(approval.getByRole('button', { name: 'Önizle ve onayla' }));
    expect(await screen.findByRole('dialog')).toBeInTheDocument();
  });

  it('whose answer is lost is found out', async () => {
    answers['POST /api/campaigns/1/approve'] = () => {
      campaign = { ...campaign, status: 'sending' };
      throw new TypeError('lost');
    };
    const dialog = await change();
    await userEvent.click(within(dialog).getByRole('checkbox'));
    await userEvent.click(within(dialog).getByRole('button', { name: '9 SMS gönder' }));
    expect(await screen.findByRole('heading', { name: 'Gönderiliyor' })).toBeInTheDocument();
    expect(screen.queryByText(/Siz onaylamadan hiçbir şey gönderilmez/)).not.toBeInTheDocument();
    // Nobody knows whose approval it was, so it is not called the one of somebody else.
    expect(screen.getByText(/bu arada onaylandı/)).toBeInTheDocument();
    expect(screen.queryByText(/başka bir önizlemeden/)).not.toBeInTheDocument();
  });

  it.each([
    ['comes late', () => Response.json({ ...review, id: 6 }, { status: 201 })],
    ['is refused late', () => Response.json({ error: 'x', code: 'nobody' }, { status: 422 })],
  ])('can be left while another preview is on its way, and stays closed when that %s', async (_, late) => {
    answers['POST /api/campaigns/1/approve'] = () =>
      Response.json({ error: 'x', code: 'review_over' }, { status: 409 });
    const dialog = within(await change());
    await userEvent.click(dialog.getByRole('checkbox'));
    await userEvent.click(dialog.getByRole('button', { name: '9 SMS gönder' }));
    const again = await dialog.findByRole('button', { name: 'Yeniden önizle' });
    let answer: (response: Response) => void = () => undefined;
    const slow = new Promise<Response>((done) => (answer = done));
    const others = fetch;
    vi.stubGlobal('fetch', (path: string, init?: RequestInit) =>
      path.endsWith('/review') ? slow : others(path, init),
    );
    await userEvent.click(again);
    expect(again).toBeDisabled();
    await userEvent.click(dialog.getByRole('button', { name: 'Vazgeç' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    // Another one can be asked for at once, and the one that comes too late is nobody's.
    vi.stubGlobal('fetch', others);
    const open = screen.getByRole('button', { name: 'Önizle ve onayla' });
    expect(open).toBeEnabled();
    await act(async () => {
      answer(late());
      await slow;
    });
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(screen.queryByText(/mesaj alabilecek kimse yok/)).not.toBeInTheDocument();
    await userEvent.click(open);
    expect(await screen.findByRole('dialog')).toBeInTheDocument();
  });

  it('is not left while it is on its way, says why it failed, and can be left then', async () => {
    let answer: (response: Response) => void = () => undefined;
    const slow = new Promise<Response>((done) => (answer = done));
    const others = fetch;
    vi.stubGlobal('fetch', (path: string, init?: RequestInit) =>
      path.endsWith('/approve') ? slow : others(path, init),
    );
    const box = await change();
    const dialog = within(box);
    const escape = () => fireEvent.keyDown(box, { key: 'Escape' });
    await userEvent.click(dialog.getByRole('checkbox'));
    await userEvent.click(dialog.getByRole('button', { name: '9 SMS gönder' }));
    expect(dialog.getByRole('button', { name: 'Vazgeç' })).toBeDisabled();
    escape();
    answer(Response.json({ error: 'x', code: 'not_ready' }, { status: 503 }));
    // Still there, or nobody would read this.
    expect(await dialog.findByText(/Sunucu henüz hazır değil/)).toBeInTheDocument();
    await waitFor(() => expect(dialog.getByRole('button', { name: 'Vazgeç' })).toBeEnabled());
    escape();
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
  });

  it('is told about also when the campaign cannot be loaded after it', async () => {
    answers['POST /api/campaigns/1/approve'] = () => {
      delete answers['GET /api/campaigns/1'];
      return Response.json({});
    };
    const dialog = await change();
    await userEvent.click(within(dialog).getByRole('checkbox'));
    await userEvent.click(within(dialog).getByRole('button', { name: '9 SMS gönder' }));
    expect(await screen.findByRole('heading', { name: 'Gönderiliyor' })).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    // The preview can have had another rule than this page, so nothing of it is shown as sent.
    expect(screen.queryByText(/şehri Bursa olanlar/)).not.toBeInTheDocument();
    campaign = { ...campaign, status: 'sending', rule: 'Öbür sekmenin kuralı' };
    answers['GET /api/campaigns/1'] = () => Response.json(campaign);
    expect(await screen.findByText('Öbür sekmenin kuralı', {}, { timeout: 4000 })).toBeInTheDocument();
    expect(screen.queryByText(/bu arada onaylandı/)).not.toBeInTheDocument();
  });

  it('shows once more what each phrase became', async () => {
    const dialog = await change();
    const phrases = within(dialog).getByRole('list', { name: "Brief'teki ifadeler" });
    expect(within(phrases).getByText('şehri Bursa olanlar')).toBeInTheDocument();
    expect(within(phrases).queryByRole('button')).not.toBeInTheDocument();
  });

  it('shows the rule, the offer and what has to be seen before it', async () => {
    const offer = { ...audience.offer, ends: '10 Ocak' };
    answers['POST /api/campaigns/1/review'] = () =>
      Response.json({ ...review, audience: { ...audience, offer } }, { status: 201 });
    const dialog = within(await change());
    expect(dialog.getByText(/Aşağıdaki koşulların hepsini sağlayan müşteriler/)).toBeInTheDocument();
    expect(dialog.getByText('Teklif: %20, kod BURSA20, son gün 10 Ocak')).toBeInTheDocument();
    expect(dialog.getByText("Brief'in bu parçası kullanılmadı: “acele”")).toBeInTheDocument();
    expect(dialog.getByText('SMS, orta uzunlukta: 40 karakter, 1 SMS')).toBeInTheDocument();
    expect(dialog.getByText('Merhaba Ayşe')).toBeInTheDocument();
    expect(dialog.getByText(/^\d\d:30(:00)? saatine kadar geçerli$/)).toBeInTheDocument();
    await userEvent.click(dialog.getByRole('checkbox'));
    expect(dialog.getByRole('checkbox')).toBeChecked();
  });

  it('of an e-mail without an offer, and with nothing to be seen, asks for nothing and counts no letters', async () => {
    const typical = { name: 'Ayşe', subject: 'Yeni sezon', body: 'Merhaba', letters: 7 };
    const plain = { ...audience, offer: { discount: '', code: '', ends: '' } };
    answers['POST /api/campaigns/1/review'] = () =>
      Response.json(
        { ...review, audience: plain, channels: { email: { ...review.channels.sms, typical } }, to_accept: [] },
        { status: 201 },
      );
    const dialog = within(await change());
    expect(dialog.getByText('E-posta, orta uzunlukta')).toBeInTheDocument();
    expect(dialog.getByText('Yeni sezon')).toBeInTheDocument();
    expect(dialog.queryByText(/^Teklif/)).not.toBeInTheDocument();
    expect(dialog.queryByRole('checkbox')).not.toBeInTheDocument();
    expect(dialog.getByRole('button', { name: '9 e-posta gönder' })).toBeEnabled();
  });

  it('shows how many get a message, and why the others do not', async () => {
    const row = within(await change()).getByRole('row', { name: /^SMS/ });
    const numbers = within(row).getAllByRole('cell');
    expect(numbers.map((cell) => cell.textContent)).toEqual(['12', '1', '2', '0', '9']);
  });

  it('shows the longest subject, also over the same text', async () => {
    const mail = { name: 'Ayşe', subject: 'Ayşe, merhaba', body: 'Yeni sezon geldi', letters: 13 };
    const channel = { counts: { matched: 1, no_address: 0, no_consent: 0, duplicate: 0, sending: 1 }, typical: mail };
    answers['POST /api/campaigns/1/review'] = () =>
      Response.json({
        ...review,
        channels: { email: { ...channel, longest: { ...mail, subject: 'Abdurrahman Gazi, merhaba' } } },
      });
    const dialog = await change();
    expect(within(dialog).getByText('Ayşe, merhaba')).toBeInTheDocument();
    expect(within(dialog).getByText('Abdurrahman Gazi, merhaba')).toBeInTheDocument();
    answers['POST /api/campaigns/1/review'] = () =>
      Response.json({ ...review, id: 6, channels: { email: { ...channel, longest: mail } } });
    await userEvent.click(within(dialog).getByRole('button', { name: 'Vazgeç' }));
    await userEvent.click(await screen.findByRole('button', { name: 'Önizle ve onayla' }));
    expect(await screen.findAllByText('Ayşe, merhaba')).toHaveLength(1);
  });

  it('of a review that is over sends nothing and asks for another one', async () => {
    answers['POST /api/campaigns/1/approve'] = () =>
      Response.json({ error: 'x', code: 'review_over' }, { status: 409 });
    const dialog = await change();
    await userEvent.click(within(dialog).getByRole('checkbox'));
    await userEvent.click(within(dialog).getByRole('button', { name: '9 SMS gönder' }));
    expect(await within(dialog).findByText(/süresi doldu ya da yerine yenisi açıldı/)).toBeInTheDocument();
    expect(within(dialog).getAllByText(/süresi doldu/)).toHaveLength(1);
    expect(within(dialog).queryByRole('button', { name: '9 SMS gönder' })).not.toBeInTheDocument();
    // There is nothing left to tick the box for.
    await userEvent.click(within(dialog).getByRole('checkbox'));
    expect(within(dialog).queryByRole('button', { name: 'Listeye git' })).not.toBeInTheDocument();
    await userEvent.click(within(dialog).getByRole('button', { name: 'Yeniden önizle' }));
    await waitFor(() => expect(times('POST /api/campaigns/1/review')).toBe(2));
  });

  it('says by name who has changed, and asks to look again', async () => {
    answers['POST /api/campaigns/1/approve'] = () =>
      Response.json(
        {
          error: 'x',
          code: 'changed',
          changed: {
            left: [{ customer: 4, name: 'Ayşe Kaya', channel: 'sms' }],
            left_count: 21,
            joined: [],
            joined_count: 0,
            texts: 0,
            edited: false,
            everyone: true,
            everyone_now: true,
          },
        },
        { status: 409 },
      );
    const dialog = await change();
    await userEvent.click(within(dialog).getByRole('checkbox'));
    await userEvent.click(within(dialog).getByRole('button', { name: '9 SMS gönder' }));
    expect(await within(dialog).findByText(/Ayşe Kaya \(SMS\) ve 20 mesaj daha/)).toBeInTheDocument();
    expect(within(dialog).getByText(/Kitle artık bütün müşteriler/)).toBeInTheDocument();
    expect(within(dialog).getAllByText(/hiçbir şey gönderilmedi/)).toHaveLength(1);
    expect(within(dialog).queryByText(/Yeni eklenen|metni değişti|düzenlendi/)).not.toBeInTheDocument();
    expect(within(dialog).queryByText(/süresi doldu/)).not.toBeInTheDocument();
    expect(within(dialog).queryByRole('button', { name: '9 SMS gönder' })).not.toBeInTheDocument();
    // Nothing is sent from here any more, so the box holds up nothing.
    await userEvent.click(within(dialog).getByRole('checkbox'));
    expect(within(dialog).queryByRole('button', { name: 'Listeye git' })).not.toBeInTheDocument();
    answers['POST /api/campaigns/1/review'] = () => Response.json({ ...review, id: 6 }, { status: 201 });
    await userEvent.click(within(dialog).getByRole('button', { name: 'Yeniden önizle' }));
    // A new review, and nothing of the old one is ticked.
    await waitFor(() => expect(within(screen.getByRole('dialog')).getByRole('checkbox')).not.toBeChecked());
    expect(within(screen.getByRole('dialog')).getByRole('button', { name: '9 SMS gönder' })).toBeDisabled();
  });

  it('says who has joined, that texts are others, and that somebody edited', async () => {
    const changed = {
      left: [],
      left_count: 0,
      joined: [{ customer: 7, name: 'Can Demir', channel: 'sms' }],
      joined_count: 3,
      texts: 2,
      edited: true,
      everyone: false,
      everyone_now: false,
    };
    answers['POST /api/campaigns/1/approve'] = () =>
      Response.json({ error: 'x', code: 'changed', changed }, { status: 409 });
    const dialog = await change();
    await userEvent.click(within(dialog).getByRole('checkbox'));
    await userEvent.click(within(dialog).getByRole('button', { name: '9 SMS gönder' }));
    expect(await within(dialog).findByText(/Yeni eklenen: Can Demir \(SMS\) ve 2 mesaj daha/)).toBeInTheDocument();
    expect(within(dialog).getByText('2 kişinin metni değişti.')).toBeInTheDocument();
    expect(within(dialog).getByText(/teklifi ya da metni düzenlendi/)).toBeInTheDocument();
    expect(within(dialog).queryByText(/Artık almayacak|Kitle artık/)).not.toBeInTheDocument();
  });

  const anotherBrief = () => {
    campaign = { ...campaign, brief: 'Başka bir brief', rule: '', version: undefined, audience: undefined, texts: {} };
  };

  it('of a campaign with another brief still says that nothing was sent', async () => {
    const difference = { left: [], left_count: 0, joined: [], joined_count: 0, texts: 0 };
    answers['POST /api/campaigns/1/approve'] = () => {
      anotherBrief();
      return Response.json(
        { error: 'x', code: 'changed', changed: { ...difference, edited: true, everyone: false, everyone_now: false } },
        { status: 409 },
      );
    };
    const dialog = await change();
    await userEvent.click(within(dialog).getByRole('checkbox'));
    await userEvent.click(within(dialog).getByRole('button', { name: '9 SMS gönder' }));
    // This button is there once the campaign without an audience is loaded.
    const read = await screen.findByRole('button', { name: 'Kitleyi bul', hidden: true });
    expect(screen.getByText(/hiçbir şey gönderilmedi/)).toBeInTheDocument();
    // The next reading is another matter.
    answers['POST /api/campaigns/1/audience'] = () => Response.json({ error: 'x', code: 'no_answer' }, { status: 502 });
    await userEvent.click(read);
    expect(await screen.findByText(/Claude cevap vermedi/)).toBeInTheDocument();
    expect(screen.queryByText(/hiçbir şey gönderilmedi/)).not.toBeInTheDocument();
  });

  it('of a campaign with another brief says so also before the preview', async () => {
    answers['POST /api/campaigns/1/review'] = () => {
      anotherBrief();
      return Response.json({ error: 'x', code: 'moved' }, { status: 409 });
    };
    open();
    await userEvent.click(await screen.findByRole('button', { name: 'Önizle ve onayla' }));
    expect(await screen.findByRole('button', { name: 'Kitleyi bul' })).toBeInTheDocument();
    expect(screen.getByText(/Kampanya bu arada değişti/)).toBeInTheDocument();
  });

  it('that was refused is not told about under a reading that has begun since', async () => {
    let arrive: (response: Response) => void = () => undefined;
    let end: (response: Response) => void = () => undefined;
    answers['POST /api/campaigns/1/review'] = () => {
      const others = fetch;
      vi.stubGlobal('fetch', (path: string, init?: RequestInit) => {
        if (path === '/api/campaigns/1') return new Promise<Response>((r) => (arrive = r));
        if (path === '/api/campaigns/1/audience') return new Promise<Response>((r) => (end = r));
        return others(path, init);
      });
      return Response.json({ error: 'x', code: 'moved' }, { status: 409 });
    };
    open();
    await userEvent.click(await screen.findByRole('button', { name: 'Önizle ve onayla' }));
    expect(await screen.findByText(/Kampanya bu arada değişti/)).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'Yeniden okut' }));
    anotherBrief();
    arrive(Response.json(campaign));
    expect(await screen.findByRole('button', { name: 'Kitleyi bul' })).toBeInTheDocument();
    expect(screen.queryByText(/Kampanya bu arada değişti/)).not.toBeInTheDocument();
    end(Response.json({ error: 'x', code: 'no_answer' }, { status: 502 }));
    arrive(Response.json(campaign));
  });

  it('of what was saved over shows what is there now, and says when it is not everyone any more', async () => {
    const difference = { left: [], left_count: 0, joined: [], joined_count: 0, texts: 0 };
    answers['POST /api/campaigns/1/approve'] = () => {
      campaign = {
        ...campaign,
        version: 8,
        audience: { ...audience, criteria: [], offer: { ...audience.offer, code: 'ANKARA30' } },
      };
      return Response.json(
        { error: 'x', code: 'changed', changed: { ...difference, edited: true, everyone: true, everyone_now: false } },
        { status: 409 },
      );
    };
    const dialog = await change();
    await userEvent.click(within(dialog).getByRole('checkbox'));
    await userEvent.click(within(dialog).getByRole('button', { name: '9 SMS gönder' }));
    expect(await within(dialog).findByText(/Kitle artık neredeyse herkes değil/)).toBeInTheDocument();
    // The page behind it, while the dialog still says what has changed.
    await waitFor(() => expect(screen.getByRole('textbox', { name: 'Kod', hidden: true })).toHaveValue('ANKARA30'));
    expect(within(dialog).getByText(/ya da metni düzenlendi/)).toBeInTheDocument();
    await userEvent.click(within(dialog).getByRole('button', { name: 'Yeniden önizle' }));
    await waitFor(() => expect(bodyOf('POST /api/campaigns/1/review')).toEqual({ version: 8, everyone: false }));
  });
});

it('names its tab after the brief', async () => {
  campaign.brief = `${'ş'.repeat(60)} ve sonrası`;
  open();
  await screen.findByRole('textbox', { name: 'Kod' });
  expect(document.title).toBe(`${'ş'.repeat(60)} | Kampanyalar`);
});

it('says that there is no connection, and not that there is no campaign', async () => {
  delete answers['GET /api/campaigns/1'];
  open();
  expect(await screen.findByText(/Sunucuya ulaşılamıyor/)).toBeInTheDocument();
  // Nobody has a button here, so it goes on by itself.
  answers['GET /api/campaigns/1'] = () => Response.json(campaign);
  expect(await screen.findByRole('textbox', { name: 'Kod' }, { timeout: 4000 })).toBeInTheDocument();
  expect(screen.queryByText(/Sunucuya ulaşılamıyor/)).not.toBeInTheDocument();
});

describe('what was saved, but whose answer was lost', () => {
  const lost = () => {
    throw new TypeError('lost');
  };
  // A server that stops in the middle says nothing about it either.
  const broken = () => Response.json({ error: 'x', code: 'failed' }, { status: 500 });

  it.each([
    ['no answer', lost],
    ['a mistake of the server', broken],
  ])('is the text of the campaign after %s', async (_, end) => {
    answers['PUT /api/campaigns/1/content/sms'] = () => {
      const saved: Text = { ...text, version: 4, origin: 'human', body: `${text.body}!` };
      campaign = { ...campaign, texts: { sms: { current: saved, last: null } } };
      return end();
    };
    open();
    await userEvent.type(await screen.findByRole('textbox', { name: 'SMS metni' }), '!');
    await userEvent.click(screen.getByRole('button', { name: 'Metni kaydet' }));
    expect(await screen.findByText(/Kampanyanın bu arada başka bir metni var/)).toBeInTheDocument();
    const sms = within(screen.getByRole('region', { name: 'SMS' }));
    await waitFor(() => expect(sms.getByRole('button', { name: 'Vazgeç' })).toBeEnabled());
    await userEvent.click(sms.getByRole('button', { name: 'Vazgeç' }));
    expect(screen.getByRole('textbox', { name: 'SMS metni' })).toHaveValue('Merhaba {{first_name}}!');
  });

  it('is the brief of the campaign', async () => {
    answers['PUT /api/campaigns/1/brief'] = () => {
      campaign = {
        ...campaign,
        brief: 'Başka bir brief',
        rule: '',
        version: undefined,
        audience: undefined,
        texts: {},
      };
      return lost();
    };
    open();
    await userEvent.click(await screen.findByRole('button', { name: "Brief'i değiştir" }));
    const box = screen.getByRole('textbox', { name: 'Brief' });
    await userEvent.clear(box);
    await userEvent.type(box, 'Başka bir brief');
    await userEvent.click(screen.getByRole('button', { name: 'Kitleyi bul' }));
    // The form has nothing left to save, and the brief is there to be read.
    await waitFor(() => expect(box).not.toBeInTheDocument());
    expect(screen.getByText('Başka bir brief')).toBeInTheDocument();
    expect(screen.queryByText(/Sunucuya ulaşılamıyor/)).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Kitleyi bul' })).toBeEnabled();
    await userEvent.click(screen.getByRole('button', { name: "Brief'i değiştir" }));
    expect(screen.getByRole('textbox', { name: 'Brief' })).toHaveValue('Başka bir brief');
    expect(screen.queryByText(/Sunucuya ulaşılamıyor/)).not.toBeInTheDocument();
  });
});

describe('what came out of a reading', () => {
  it.each([
    ['a refusal', () => readAs('refused', true), /okumayı reddetti/],
    ['no answer', () => Response.json({ error: 'x', code: 'no_answer' }, { status: 502 }), /Claude cevap vermedi/],
  ])('is not said of another brief, also when nobody knows whether that was saved: %s', async (_, end, said) => {
    campaign = { ...campaign, audience: undefined, version: undefined, rule: '' };
    answers['POST /api/campaigns/1/audience'] = end;
    answers['PUT /api/campaigns/1/brief'] = () => {
      campaign = { ...campaign, brief: 'Başka bir brief' };
      throw new TypeError('lost');
    };
    open();
    await userEvent.click(await screen.findByRole('button', { name: 'Kitleyi bul' }));
    expect(await screen.findByText(said)).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: "Brief'i değiştir" }));
    const box = screen.getByRole('textbox', { name: 'Brief' });
    await userEvent.clear(box);
    await userEvent.type(box, 'Başka bir brief');
    await userEvent.click(screen.getByRole('button', { name: 'Kitleyi bul' }));
    await waitFor(() => expect(box).not.toBeInTheDocument());
    expect(screen.queryByText(said)).not.toBeInTheDocument();
  });

  it.each([true, false])(
    'is not said of a brief that the other tab has saved, before the end of it or after: %s',
    async (current) => {
      answers['POST /api/campaigns/1/audience'] = () => {
        const answer = readAs('refused', current);
        if (!current) campaign = { ...campaign, brief: 'Öbür brief', version: 8 };
        return answer;
      };
      answers['PUT /api/campaigns/1/content/sms'] = () => {
        campaign = { ...campaign, brief: 'Öbür brief', version: 8 };
        return Response.json({ version: 4 });
      };
      open();
      await userEvent.click(await screen.findByRole('button', { name: 'Yeniden okut' }));
      if (current) {
        expect(await screen.findByText(/okumayı reddetti/)).toBeInTheDocument();
        await userEvent.type(await screen.findByRole('textbox', { name: 'SMS metni' }), '!');
        await userEvent.click(screen.getByRole('button', { name: 'Metni kaydet' }));
      }
      expect(await screen.findByText('Öbür brief')).toBeInTheDocument();
      await waitFor(() =>
        expect(screen.queryByRole('progressbar', { name: 'Brief okunuyor' })).not.toBeInTheDocument(),
      );
      expect(screen.queryByText(/okumayı reddetti/)).not.toBeInTheDocument();
    },
  );

  it('is said of another brief that was written here and read', async () => {
    answers['PUT /api/campaigns/1/brief'] = () => {
      campaign = {
        ...campaign,
        brief: 'Başka bir brief',
        rule: '',
        version: undefined,
        audience: undefined,
        texts: {},
      };
      return Response.json({});
    };
    answers['POST /api/campaigns/1/audience'] = () => readAs('refused', true);
    open();
    await userEvent.click(await screen.findByRole('button', { name: "Brief'i değiştir" }));
    const box = screen.getByRole('textbox', { name: 'Brief' });
    await userEvent.clear(box);
    await userEvent.type(box, ' Başka bir brief ');
    await userEvent.click(screen.getByRole('button', { name: 'Kitleyi bul' }));
    expect(await screen.findByText(/okumayı reddetti/)).toBeInTheDocument();
    expect(screen.getByText('Başka bir brief')).toBeInTheDocument();
  });

  it.each([
    ['a refusal', () => readAs('refused', false), /okumayı reddetti/],
    ['no answer', () => Response.json({ error: 'x', code: 'no_answer' }, { status: 502 }), /Claude cevap vermedi/],
  ])(
    'is not said of another brief when somebody comes back to a reading that is under way: %s',
    async (_, end, said) => {
      let answer: (response: Response) => void = () => undefined;
      const slow = new Promise<Response>((done) => (answer = done));
      const others = fetch;
      vi.stubGlobal('fetch', (path: string, init?: RequestInit) => {
        const response = others(path, init);
        return path.endsWith('/audience') ? slow : response;
      });
      answers['POST /api/campaigns/1/audience'] = () => Response.json({});
      campaign = { ...campaign, audience: undefined, version: undefined, rule: '' };
      const first = open({ read: true });
      expect(await screen.findByRole('progressbar', { name: 'Brief okunuyor' })).toBeInTheDocument();
      first.unmount();
      const late = end();
      campaign = { ...campaign, brief: 'Öbür brief' };
      open();
      expect(await screen.findByRole('progressbar', { name: 'Brief okunuyor' })).toBeInTheDocument();
      answer(late);
      await waitFor(() => expect(screen.getByRole('button', { name: 'Kitleyi bul' })).toBeEnabled());
      expect(screen.getByText('Öbür brief')).toBeInTheDocument();
      expect(screen.queryByText(said)).not.toBeInTheDocument();
    },
  );

  it.each([
    ['a refusal', () => readAs('refused', true), /okumayı reddetti/],
    ['no answer', () => Response.json({ error: 'x', code: 'no_answer' }, { status: 502 }), /Claude cevap vermedi/],
  ])('is said of the brief that was read, when the other tab had saved that one before: %s', async (_, end, said) => {
    answers['POST /api/campaigns/1/audience'] = end;
    open();
    const again = await screen.findByRole('button', { name: 'Yeniden okut' });
    // The other tab saves it, and this page does not know yet.
    campaign = { ...campaign, brief: 'Öbür brief', rule: '', version: undefined, audience: undefined, texts: {} };
    await userEvent.click(again);
    expect(await screen.findByText('Öbür brief')).toBeInTheDocument();
    expect(await screen.findByText(said)).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole('button', { name: 'Kitleyi bul' })).toBeEnabled());
    expect(screen.getByText(said)).toBeInTheDocument();
  });

  it('is said to be of no use when the other tab has saved another brief meanwhile', async () => {
    answers['POST /api/campaigns/1/audience'] = () => {
      const late = readAs('ready', false);
      campaign = { ...campaign, brief: 'Öbür brief', version: 8 };
      return late;
    };
    open();
    await userEvent.click(await screen.findByRole('button', { name: 'Yeniden okut' }));
    expect(await screen.findByText('Öbür brief')).toBeInTheDocument();
    expect(await screen.findByText(/okunan kitle kullanılmadı/)).toBeInTheDocument();
  });

  it('is said to be of no use also when there was nobody in it, when the campaign has changed meanwhile', async () => {
    answers['POST /api/campaigns/1/audience'] = () => readAs('no_audience', false);
    open();
    await userEvent.click(await screen.findByRole('button', { name: 'Yeniden okut' }));
    expect(await screen.findByText(/okunan kitle kullanılmadı/)).toBeInTheDocument();
  });
});

describe('what was saved and is loaded later', () => {
  const back = async () => {
    answers['GET /api/campaigns/1'] = () => Response.json(campaign);
    await waitFor(() => expect(screen.queryByText(/Sunucuya ulaşılamıyor/)).not.toBeInTheDocument(), {
      timeout: 4000,
    });
  };

  it('leaves the keyboard to who types in the rule when it is a text', async () => {
    answers['PUT /api/campaigns/1/content/sms'] = () => {
      delete answers['GET /api/campaigns/1'];
      return Response.json({ version: 4 });
    };
    open();
    await userEvent.type(await screen.findByRole('textbox', { name: 'SMS metni' }), '!');
    await userEvent.click(screen.getByRole('button', { name: 'Metni kaydet' }));
    expect(await screen.findByText(/Sunucuya ulaşılamıyor/)).toBeInTheDocument();
    const code = screen.getByRole('textbox', { name: 'Kod' });
    await userEvent.type(code, '1');
    campaign = { ...campaign, texts: { sms: { current: { ...text, version: 4, origin: 'human' }, last: null } } };
    await back();
    expect(code).toHaveFocus();
  });

  it('leaves the keyboard to who types in a text when it is the rule', async () => {
    answers['PUT /api/campaigns/1/segment'] = () => {
      delete answers['GET /api/campaigns/1'];
      return Response.json({ version: 8 });
    };
    open();
    await userEvent.type(await screen.findByRole('textbox', { name: 'Kod' }), '1');
    await userEvent.click(screen.getByRole('button', { name: 'Değişikliği kaydet' }));
    expect(await screen.findByText(/Sunucuya ulaşılamıyor/)).toBeInTheDocument();
    const sms = screen.getByRole('textbox', { name: 'SMS metni' });
    await userEvent.type(sms, '!');
    campaign = { ...campaign, version: 8 };
    await back();
    expect(sms).toHaveFocus();
  });
});

it('loads a campaign again that could not be loaded at its end', async () => {
  campaign.status = 'sending';
  answers['GET /api/campaigns/1/progress'] = () => {
    delete answers['GET /api/campaigns/1'];
    return Response.json({ id: 1, status: 'completed', at: '2026-12-30T10:00:00Z', channels: {} });
  };
  open();
  expect(await screen.findByText(/Sunucuya ulaşılamıyor\. Bağlantıyı/)).toBeInTheDocument();
  campaign = { ...campaign, status: 'completed' };
  answers['GET /api/campaigns/1'] = () => Response.json(campaign);
  await waitFor(() => expect(screen.queryByText(/Sunucuya ulaşılamıyor/)).not.toBeInTheDocument(), { timeout: 4000 });
  expect(screen.getByRole('heading', { name: 'Gönderim bitti' })).toBeInTheDocument();
});

it('can be worked on without the catalogue', async () => {
  delete answers['GET /api/catalog'];
  open();
  expect(await screen.findByRole('textbox', { name: 'SMS metni' })).toHaveValue('Merhaba {{first_name}}');
  expect(await screen.findByText(/Sunucuya ulaşılamıyor\. Bağlantıyı/)).toBeInTheDocument();
});

it('says that something is missing when the catalogue cannot be loaded, and shows a sent text without it', async () => {
  campaign.status = 'completed';
  delete answers['GET /api/catalog'];
  open();
  expect(await screen.findByText('Merhaba {{first_name}}')).toBeInTheDocument();
  expect(await screen.findByText(/Sunucuya ulaşılamıyor\. Bağlantıyı/)).toBeInTheDocument();
  // It is asked for again, and the text is shown as a customer got it.
  answers['GET /api/catalog'] = () => Response.json(catalog);
  expect(await screen.findByText(/^Merhaba Ayşe/, {}, { timeout: 4000 })).toBeInTheDocument();
  expect(screen.queryByText(/Sunucuya ulaşılamıyor\. Bağlantıyı/)).not.toBeInTheDocument();
});

it('shows the subject of a sent e-mail without the catalogue too', async () => {
  campaign.status = 'completed';
  campaign.audience = { ...audience, channels: ['email'] };
  const mail: Text = { ...text, channel: 'email', subject: 'Yeni sezon', body: 'Bir e-posta' };
  campaign.texts = { email: { current: mail, last: null } };
  delete answers['GET /api/catalog'];
  open();
  expect(await screen.findByText('Yeni sezon')).toBeInTheDocument();
  expect(screen.getByText('Bir e-posta')).toBeInTheDocument();
});

it('shows who a campaign went to, and the messages of its channels only', async () => {
  campaign.status = 'completed';
  const mail: Text = { ...text, channel: 'email', subject: 'Yeni sezon', body: 'Bir e-posta' };
  campaign.texts.email = { current: mail, last: null };
  open();
  expect(await screen.findByRole('region', { name: 'Kitle' })).toHaveTextContent('şehri Bursa olanlar');
  expect(screen.getByRole('heading', { name: 'Gönderim bitti' })).toBeInTheDocument();
  const messages = screen.getByRole('region', { name: 'Mesajlar' });
  expect(within(messages).getByRole('heading', { name: 'SMS' })).toBeInTheDocument();
  expect(await within(messages).findByText('Merhaba Ayşe SMS iptal: RET yaz 0000')).toBeInTheDocument();
  expect(within(messages).queryByText(/Bir e-posta/)).not.toBeInTheDocument();
});
