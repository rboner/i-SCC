import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router';
import { beforeEach, expect, it, vi } from 'vitest';

import { App } from './App';

let answers: Record<string, () => Response>;
let asked: string[];

beforeEach(() => {
  asked = [];
  answers = {
    'GET /api/mode': () => Response.json({ llm_mode: 'mock', key_set: false }),
    'GET /api/catalog': () => Response.json({ values: {}, brief: 2000, most: {}, text: {} }),
    'GET /api/campaigns': () =>
      Response.json({
        campaigns: [
          { id: 4, brief: "Konya'dakilere", status: 'completed', created_at: '2026-12-30T10:00:00Z', planned: 1240 },
        ],
      }),
    'GET /api/campaigns/9': () => Response.json({ id: 9, brief: 'yeni', status: 'draft', rule: '', texts: {} }),
    'POST /api/campaigns': () => Response.json({ id: 9 }, { status: 201 }),
    'POST /api/campaigns/9/audience': () =>
      Response.json({ outcome: 'unusable', current: true, criteria: [], brief: 'yeni' }),
  };
  vi.stubGlobal('fetch', (path: string, init?: RequestInit) => {
    const call = `${init?.method ?? 'GET'} ${path}`;
    asked.push(call);
    const answer = answers[call];
    return answer ? Promise.resolve(answer()) : Promise.reject(new TypeError(call));
  });
});

const at = (path: string) =>
  render(
    <MemoryRouter initialEntries={[path]}>
      <App />
    </MemoryRouter>,
  );

it('lists the campaigns, and says when it is not Claude who answers', async () => {
  at('/');
  const link = await screen.findByRole('link', { name: "Konya'dakilere" });
  expect(link).toHaveAttribute('href', '/kampanya/4');
  // One long brief must not hide the others. A test without a layout sees only
  // what the page asks for, and not that it is three lines a phone can show.
  expect(link).toHaveStyle({ overflow: 'hidden', minWidth: '220px' });
  const styles = Array.from(document.querySelectorAll('style'), (s) => s.textContent).join('');
  expect(styles).toMatch(/-webkit-line-clamp:\s*3/);
  const row = screen.getByRole('row', { name: /Konya/ });
  expect(within(row).getByRole('cell', { name: 'Bitti' })).toBeInTheDocument();
  expect(within(row).getByRole('cell', { name: '1.240' })).toBeInTheDocument();
  expect(within(row).getByRole('cell', { name: /^30 Aralık/ })).toBeInTheDocument();
  expect(screen.getByText(/Deneme modu/)).toBeInTheDocument();
});

it('names its tab, also for who comes back from a campaign', async () => {
  const before = document.createElement('title');
  before.textContent = 'another page';
  document.head.append(before);
  at('/');
  await screen.findByRole('link', { name: "Konya'dakilere" });
  expect([...document.querySelectorAll('title')].map((t) => t.textContent)).toContain('Kampanyalar');
  before.remove();
  expect(document.title).toBe('Kampanyalar');
});

it('says why there is no list, until there is one', async () => {
  const list = answers['GET /api/campaigns'];
  delete answers['GET /api/campaigns'];
  at('/');
  const all = within(screen.getByRole('region', { name: 'Bütün kampanyalar' }));
  expect(await all.findByText(/Sunucuya ulaşılamıyor/)).toBeInTheDocument();
  if (list) answers['GET /api/campaigns'] = list;
  expect(await all.findByRole('link', { name: "Konya'dakilere" }, { timeout: 4000 })).toBeInTheDocument();
  expect(all.queryByText(/Sunucuya ulaşılamıyor/)).not.toBeInTheDocument();
});

it('says that there is no campaign yet, and that a long list is only the newest', async () => {
  const entry = { id: 1, brief: 'b', status: 'draft', created_at: '2026-12-30T10:00:00Z', planned: 0 };
  const list = (n: number) =>
    Response.json({ campaigns: Array.from({ length: n }, (_, i) => ({ ...entry, id: i + 1 })) });
  answers['GET /api/campaigns'] = () => list(0);
  const none = at('/');
  expect(await screen.findByText(/Henüz kampanya yok/)).toBeInTheDocument();
  expect(screen.queryByRole('table')).not.toBeInTheDocument();
  none.unmount();
  answers['GET /api/campaigns'] = () => list(99);
  const all = at('/');
  expect(await screen.findByRole('table')).toBeInTheDocument();
  expect(screen.getByRole('heading', { name: 'Bütün kampanyalar' })).toBeInTheDocument();
  expect(screen.queryByText(/Henüz kampanya yok/)).not.toBeInTheDocument();
  all.unmount();
  // The API lists a hundred.
  answers['GET /api/campaigns'] = () => list(100);
  at('/');
  expect(await screen.findByRole('heading', { name: 'En yeni 100 kampanya' })).toBeInTheDocument();
});

it('says what Claude does when it is Claude who answers', async () => {
  answers['GET /api/mode'] = () => Response.json({ llm_mode: 'real', key_set: true });
  at('/');
  expect(await screen.findByText("Brief'leri Claude okuyor, metinleri Claude yazıyor")).toBeInTheDocument();
});

it('begins a campaign from an example and has its brief read', async () => {
  at('/');
  await userEvent.click(screen.getByRole('button', { name: 'Terk edilen sepet' }));
  await userEvent.click(screen.getByRole('button', { name: 'Kitleyi bul' }));
  expect(await screen.findByText(/geçerli bir kural çıkmadı/)).toBeInTheDocument();
  expect(asked.filter((c) => c.startsWith('POST'))).toEqual(['POST /api/campaigns', 'POST /api/campaigns/9/audience']);
});

it('says that a brief is too long also when the limit could not be loaded at first', async () => {
  const catalog = answers['GET /api/catalog'];
  delete answers['GET /api/catalog'];
  at('/');
  fireEvent.change(screen.getByRole('textbox', { name: 'Brief' }), { target: { value: 'ş'.repeat(2001) } });
  await waitFor(() => expect(asked).toContain('GET /api/catalog'));
  if (catalog) answers['GET /api/catalog'] = catalog;
  expect(await screen.findByText(/en fazla 2\.000 karakter olabilir/, {}, { timeout: 4000 })).toBeInTheDocument();
});

it('says that a brief is too long before it is sent', async () => {
  at('/');
  const brief = screen.getByRole('textbox', { name: 'Brief' });
  fireEvent.change(brief, { target: { value: 'ş'.repeat(2001) } });
  expect(await screen.findByText(/en fazla 2\.000 karakter olabilir, bu 2\.001/)).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Kitleyi bul' })).toBeDisabled();
  fireEvent.change(brief, { target: { value: 'ş'.repeat(2000) } });
  expect(screen.getByRole('button', { name: 'Kitleyi bul' })).toBeEnabled();
});

it('says why a campaign could not begin, and lets somebody try again', async () => {
  answers['POST /api/campaigns'] = () => Response.json({ error: 'x', code: 'not_ready' }, { status: 503 });
  at('/');
  await userEvent.click(screen.getByRole('button', { name: 'Terk edilen sepet' }));
  await userEvent.click(screen.getByRole('button', { name: 'Kitleyi bul' }));
  expect(await screen.findByText(/Sunucu henüz hazır değil/)).toBeInTheDocument();
  expect(screen.getByRole('button', { name: 'Kitleyi bul' })).toBeEnabled();
});

it('takes no letters while a campaign begins, which would not be in it', async () => {
  let answer: (response: Response) => void = () => undefined;
  const slow = new Promise<Response>((done) => (answer = done));
  const others = fetch;
  vi.stubGlobal('fetch', (path: string, init?: RequestInit) =>
    path === '/api/campaigns' && init?.method === 'POST' ? slow : others(path, init),
  );
  at('/');
  const box = screen.getByRole('textbox', { name: 'Brief' });
  const begin = screen.getByRole('button', { name: 'Kitleyi bul' });
  expect(begin).toBeDisabled();
  await userEvent.type(box, 'Herkese');
  await userEvent.click(begin);
  expect(begin).toBeDisabled();
  await userEvent.type(box, ' ek');
  expect(box).toHaveValue('Herkese');
  expect(screen.getByRole('button', { name: 'Terk edilen sepet' })).toHaveAttribute('aria-disabled', 'true');
  answer(Response.json({ error: 'x', code: 'not_ready' }, { status: 503 }));
  expect(await screen.findByText(/Sunucu henüz hazır değil/)).toBeInTheDocument();
  await userEvent.type(box, ' ek');
  expect(box).toHaveValue('Herkese ek');
});

it('has a word for an address that is none', async () => {
  at('/kampanya/dokuz');
  expect(await screen.findByText('Böyle bir kampanya yok.')).toBeInTheDocument();
});

it('has a word for a page that is none', () => {
  at('/yok');
  expect(screen.getByText('Böyle bir sayfa yok.')).toBeInTheDocument();
});
