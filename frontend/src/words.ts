import { ApiError } from './api';
import type { Audience, Campaign, Catalog, Channel, Role, State } from './types/api';

const numbers = new Intl.NumberFormat('tr-TR');

export const count = (n: number) => numbers.format(n);

export const time = (iso: string) => new Date(iso).toLocaleTimeString('tr-TR');

export const day = (iso: string) =>
  new Date(iso).toLocaleString('tr-TR', { day: 'numeric', month: 'long', hour: '2-digit', minute: '2-digit' });

export const CHANNEL: Record<Channel, string> = { sms: 'SMS', email: 'E-posta' };

export const ROLE: Record<Role, string> = {
  audience: 'Kitle',
  offer: 'Teklif',
  tone: 'Dil',
  channel: 'Kanal',
  other: 'Diğer',
};

export const STATUS: Record<Campaign['status'], string> = {
  draft: 'Taslak',
  sending: 'Gönderiliyor',
  completed: 'Bitti',
};

export const STATE: Record<State, string> = {
  sent: 'gönderildi',
  queued: 'sırada',
  sending: 'gönderiliyor',
  retry_wait: 'yeniden denenecek',
  failed: 'kabul edilmedi',
  dead: 'altı denemede gitmedi',
  skipped: 'izni kalktı, atlandı',
};

/** "1.240 SMS ve 1.610 e-posta" */
export function messages(n: Partial<Record<Channel, number>>): string {
  const parts = [];
  if (n.sms) parts.push(`${count(n.sms)} SMS`);
  if (n.email) parts.push(`${count(n.email)} e-posta`);
  return parts.join(' ve ');
}

const FAILURE: Record<string, string> = {
  not_found: 'Böyle bir kampanya yok.',
  approved: 'Bu kampanya onaylandı, artık değiştirilemez.',
  moved: 'Kampanya bu arada değişti. Güncel hâline bakıp yeniden deneyin.',
  writing: 'Bu kanalın metni zaten yazılıyor.',
  review_over: 'Bu önizlemenin süresi doldu ya da yerine yenisi açıldı.',
  nobody: 'Bu kitleden mesaj alabilecek kimse yok. Kitleyi genişletin ya da kanal ekleyin.',
  everyone: 'Kitle bütün müşteriler ya da neredeyse hepsi. Bunu istediğinizi işaretleyin.',
  not_accepted: 'Önce listeyi görüp kutuyu işaretleyin.',
  changed: 'Kampanya önizlemeden sonra değişti, hiçbir şey gönderilmedi.',
  approved_other: 'Bu kampanya başka bir önizlemeden onaylandı. Sayfayı yenileyin.',
  no_answer: 'Claude cevap vermedi. Birazdan yeniden deneyin.',
  key_refused:
    'Claude bu sunucunun anahtarını kabul etmiyor. Yeniden denemek işe yaramaz, anahtara bakılması gerekiyor.',
  other_name:
    'Bu sayfa sunucunun tanımadığı bir adresten açıldı. localhost ile açın ya da adı API_HOSTS listesine ekleyin.',
  other_site: 'Sunucu bu isteği başka bir sitenin sayfasından gelmiş saydı ve almadı.',
  unreadable: 'Sunucu bu isteği okuyamadı. Sayfayı yenileyip yeniden deneyin.',
  given_up: 'İstek yarıda kaldı. Yeniden deneyin.',
  // What is wrong with it comes in English, for whoever writes the request by hand.
  invalid: 'Sunucu bunu bu hâliyle kabul etmedi. Sayfayı yenileyip kampanyanın güncel hâline bakın.',
  not_ready: 'Sunucu henüz hazır değil. Birazdan yeniden deneyin.',
  cut_off: 'Bağlantı koptu. Metin sunucuda yazılmaya devam ediyor olabilir.',
};

/** What went wrong with a call, for whoever made it. */
export function explain(error: unknown): { title: string; details: string[] } {
  if (error instanceof ApiError) {
    const title = FAILURE[error.code];
    if (title) return { title, details: [] };
    if (error.code === 'faulty_text') return { title: 'Bu metin bu hâliyle gönderilemez.', details: error.problems };
    // Something between the page and the API answered.
    if (error.code === '') return { title: 'Sunucu şu an cevap veremiyor. Birazdan yeniden deneyin.', details: [] };
    return { title: 'Sunucuda bir hata oldu. Ayrıntısı sunucunun günlüğünde.', details: [] };
  }
  return { title: 'Sunucuya ulaşılamıyor. Bağlantıyı ve sunucuyu kontrol edin.', details: [] };
}

/** The examples of the page: one for each thing that can happen to a brief. */
export const EXAMPLES: { name: string; brief: string }[] = [
  {
    name: 'Terk edilen sepet',
    brief:
      "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun.",
  },
  {
    name: 'Şehir ve seviye',
    brief: "Bursa'daki gold üyelerimize %20 indirim yapalım. Kod BURSA20, son gün 10 Ocak. Samimi bir dille.",
  },
  { name: 'Yalnızca SMS', brief: 'Son 14 günde sepetini doldurup almayan müşterilere SMS ile hatırlatma yapalım.' },
  { name: 'Desteklenmeyen ifade', brief: "İzmir'deki podcast dinleyen müşterilere %10 indirim, kod SES10." },
  { name: 'Belirsiz ifade', brief: 'Sitemizi hiç ziyaret etmemiş gümüş üyelere 100 TL indirim, kod GERIGEL100.' },
  { name: 'Herkes', brief: 'Bütün müşterilere %10 indirim, kod HERKES10.' },
  { name: 'Küçük kitle', brief: "Eskişehir'deki platin üyelere 250 TL indirim, kod ESK250." },
];

/** What to say about a brief that is longer than the server takes, counted as it counts. */
export function tooLong(brief: string, catalog: Pick<Catalog, 'brief'> | undefined): string | undefined {
  const letters = Array.from(brief.trim()).length;
  if (!catalog || letters <= catalog.brief) return undefined;
  return `Brief en fazla ${count(catalog.brief)} karakter olabilir, bu ${count(letters)} karakter.`;
}

/** Whether an audience has a rule to run, or is every customer. */
export const ruled = (audience: Audience) => audience.segment.scope === 'everyone' || !!audience.segment.rule;

/** What has to be done before the page may begin again or send. */
export const UNSAVED = 'Önce değişikliği kaydedin ya da vazgeçin.';
