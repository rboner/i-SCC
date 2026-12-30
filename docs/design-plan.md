> **Where this file comes from.** This is the design plan that the work in this repository started from. It is in Turkish, and it was written with Claude: its first versions before the case started, its last version on 29 December 2026, after the case had arrived. Until then it was kept outside the repository. Everything below this note is a copy of that file, byte for byte; only the note was added.
>
> The plan is not kept up to date. Where it differs from the repository, the repository is right, and the decisions in force are in `DECISIONS.md`. Differences known on the day it was added: `README.md` and `DECISIONS.md` are in English, not in Turkish; the history of the harness has 53 commits, not 50; the literature report that section 0 names is not in this repository.

# Smart Campaign Composer: kabataslak tasarım

Tarih: 29 Aralık 2026. Sürüm 7 (resmi case maili ve senin son kararlarınla). Durum: kesin plan.

Dayanak: Insider One'ın 29 Aralık 2026 12:00'de gönderdiği case maili ve bağlı case sayfası. Mail ile sayfa çelişirse mail geçerlidir (21. bölüm).

## Kesin plan özeti

- **Teslim:** 5 Ocak 2027 Salı 12:00 (ilk maildeki 7 gün kuralına göre). Link aynı maile Reply All ile gider. Ek süre istenmeyecek.
- **Repo:** `i-SCC` (`~/Desktop/i-SCC`, GitHub'da şimdilik private; teslimde public yapılır). Harness geçmişiyle taşındı: 50 commit ve `harness-prep` etiketi.
- **Stack:** backend Go, frontend React, TypeScript ve Material UI, PostgreSQL, RabbitMQ 4.4.2, Claude API. Her şey `docker compose up` ile, `.env` olmadan açılır; `make test` makinede yalnızca Docker ister.
- **Tasarım:** yaklaşım A (doğru kitle). Brief'ten kurala giden yol 7 ve 8. bölümde, onay 10. bölümde, gönderim 11. bölümde.
- **Gönderim:** RabbitMQ'lu tam tasarım: kanal başına `send`, `retry` ve `dlq` kuyruğu, outbox, relay, süpürücü. Önce `send` kuyruğuyla uçtan uca akış bitirilir.
- **Baştan çıkanlar:** Durdur düğmesi; arayüzdeki DLQ listesi ve düğmesi. CI ve koşul başına kişi sayısı kalır, ama geride kalınırsa erken bırakılır (18. bölüm).
- **Resmi mailin eklediği kurallar:** `Retry-After`'ın iki biçimi, içerik eval'i, prompt injection açıklaması, ham oturum kayıtları, commit geçmişi kuralları, projeye özgü `CLAUDE.md`, README'de sınırlamalar. Eşleme 21. bölümde, çalışma kuralları 15. bölümde.
- **Gün planı ve bırakma sırası:** 18. bölüm.
- **Senin elinden çıkması gerekenler:** yeni oturumun ilk prompt'u, sağlayıcı sözleşmesi, gönderim durum makinesi, koruma testlerinin listesi, her günün diff okuması ve bulguların oturuma yazılması (15. bölüm).

## 0. İncelemelerden sonra ne değişti

**Birinci tur (dört okuyucu).** İlk sürüm 75 ile 100 saat olarak tahmin edildi; günde 8 saatle elde 56 saat var. Okuyucunun önerdiği kesintilerin hepsi yapıldı (17. bölüm); onun hesabıyla kalan iş 65 ile 90 saat. Üstüne birkaç kesinti daha yapıldı, onların kazancı tahmin edilmedi. Bunlar ölçüm değil yargı. Açıklar da kapatıldı: "herkese gönder" artık her zaman insan onayı istiyor, teklif ekranda gösteriliyor, worker döngüsünün sırası değişti, `.env.example` ve iki mock servis plana girdi.

**İkinci tur (iki okuyucu).** Yeniden tasarım gerektiren bir şey bulunmadı. Bulunanlar tek ile üç satırlık kurallardı ve hepsi bu sürüme yazıldı: Durdur'dan sonra açık kalan satırlar, slot formülü, sağlayıcı sözleşmesinde anahtarın önceliği, eskimiş metnin ne zaman eskimiş sayıldığı, boş kuralın ne zaman geçerli cevap olduğu, tek seviyeli kuralın ifade edemediği birleşimler.

**Üçüncü sürüm yeniden incelenmedi.** Kalan bulgular küçük ve somuttu; genel inceleme döngüsü orada bilerek durduruldu.

**Süre kararı senin:** ek süre istenmeyecek (29.12); yetişmeyenler README'deki sınırlamalar bölümüne yazılır. 18. bölümde dört kontrol noktası ve bırakma sırası var; o bölümün yargısı, planın tamamının 7 güne sığmadığıdır.

**Dördüncü değişiklik (senin tarifin, 23.12).** Gönderim bölümü yeniden yazıldı: Alex Xu'nun bildirim sistemi düzeni, 2^n bekleme ile 5 tekrar ve jitter, dead letter queue, mock sağlayıcıda tekrar denenebilir ve kalıcı hata, idempotency key. DLQ'dan elle yeniden kuyruğa almayı ben ekledim. Yeni bölüm iki okuyucu tarafından bir kez denetlendi ve bulguları işlendi; ondan sonra yeniden denetlenmedi. 15 dakikalık süre bütçesi ile `failed` ve `unknown` durumları kalktı; yerlerine `dead` durumu geldi.

**Beşinci değişiklik (23.12).** Senin kararların: kuyruk artık PostgreSQL tablosu değil gerçek bir broker'da durur, DLQ da gerçek bir kuyruktur, 429 deneme sayılır; RabbitMQ'yu ve kanal başına üç kuyruğu (gönderim, retry, DLQ) ben önerdim, sen onayladın. Benim eklediklerim: 429'da kanalın duraklaması, kalıcı hatanın DLQ'ya girmeyip veritabanında kalması (`failed`), outbox, relay ve süpürücü. Tempo satırı, slot formülü ve `claimed` durumu kalktı. Gönderim kuyruğu kitabın birinci cildinden, retry kuyruğu ve DLQ ikinci cildindeki ödeme sistemi bölümünden gelir; iki bölümü de diskteki kopyalardan okudum. Beşinci sürüm iki tur denetlendi: birinci turda beş okuyucu ve dört doğrulayıcı, düzeltmelerden sonra ikinci turda üç okuyucu ve bir doğrulayıcı. İki turda da alıcıya ikinci bir mesajın gittiği bir senaryo bulunmadı. Birinci turun en ciddi bulgusu benim yazdığım otomatik "kaybolan mesaj" kuralıydı (sırada bekleyen sağlam satırları `dead` yapabiliyordu) ve kural çıkarıldı. İkinci turda engelleyen bir bulgu çıkmadı; düzeltmeleri işlendi ve yeniden denetlenmedi. Hiçbir şey çalıştırılmadı.

**Altıncı değişiklik (senin onayınla, 24.12).** Brief'i kurala çeviren adım için bir literatür taraması yapıldı (rapor: `insider-case-literatur-2026-12-24.md`; 60 bulgu, kaynakları ajanlar açtı, ben okumadım). İskelet değişmedi. Eklenenler: prompt'ta bir sayfalık tanım ve Türkçe örnekler; örnek brief'teki sepet ifadesinin tek anlamı; kitle koşullarındaki sayıların brief'te aranması; saklanan cevabın anahtarına sürümler; ikiye ayrılan eval raporu, ikiz brief'ler, her brief'in üç kez koşulması ve kodla üretilen komşu kurallar; ekranda koşul başına kişi sayısı. Karşılığında onarım iki turdan bire indi ve ayrı onaylar tek listede toplandı. Aynı değişiklikle üç küçük ek de geldi: hatada adı geçmeyen bir koşulu değiştiren onarımın reddi, onay penceresinde ifade satırları ve prompt sürümleri arasında yön değiştiren brief'lerin listesi. Değişiklik üç okuyucu ve bir doğrulayıcı tarafından bir kez denetlendi: engelleyen bulgu çıkmadı, bulguları işlendi ve işlenmiş hâli yeniden denetlenmedi.

**Yedinci değişiklik (29.12).** Resmi case maili geldi. Bağlı sayfa daha önce bulduğumuz metnin aynısı, ama mail sayfada olmayan kurallar getiriyor (21. bölüm). Senin kararların: RabbitMQ'lu tam tasarım kalır, frontend React olur, ek süre istenmez, Durdur düğmesi ile arayüzdeki DLQ listesi ve düğmesi baştan çıkar. Maile göre değişenler: `Retry-After`'a tam uyulur ve iki biçimi de okunur (60 saniyelik sınır kalktı), eval içeriği de ölçer, prompt injection ayrı bir başlık oldu, oturum kayıtları ham dosyalardır, çalışma kuralları 15. bölümde yeniden yazıldı, gün planı gerçek tarihlerle yazıldı. Bu sürüm bağımsız bir okuyucu tarafından mail ile karşılaştırıldı: mail ile çelişen bir yer bulunmadı, 6 önemli ve 18 küçük bulgu işlendi; işlenmiş hâli yeniden denetlenmedi.

**İddiaların sınırı:** bu tasarım Claude'un işaretlediği bir sorunu asla sessizce geçmez. Claude'un hiç işaretlemediği bir yanlışı kod yakalayamaz; onu eval ölçer.

## 1. Amaç ve neden

Pazarlamacının doğal dille yazdığı kampanya isteğini Claude ile hedef kitleye ve SMS / e-posta metinlerine çeviren, insan onayından sonra kuyrukla mock sağlayıcıya gönderen ve durumu gösteren bir sistem. 7 günde, tek kişi, kodlama ajanlarıyla.

Brief AI kısmını en önemli kısım sayıyor (%25) ve çıktının güvenilir hale getirilmesini istiyor. İlan da ajanın yanıldığı yeri fark etmeyi ölçtüğünü söylüyor. Bu tasarımın ana sorusu bu yüzden tek: **Claude doğru kişileri seçti mi ve bunu nasıl biliriz.**

## 2. Hedefler

1. Claude bir koşulu kuramadığını söylediğinde sistem bunu asla sessizce geçmez. Claude'un fark etmediği yanlışlar için kanıt eval'dir.
2. Sistem onaylanan şeyi tam olarak bağlar: kural, alıcı listesi, adresler, metinler. İnsan bunların sayılarını, örneklerini ve en uzun metni görür.
3. Gönderim doğrudur ve açıklanabilir: izin çağrıdan hemen önce okunur, kanal başına saniyede en fazla 100 mesaj hedeflenir ve sağlayıcı tarafında ölçülür, tekrar denenebilir hata alan mesaj retry kuyruğu üzerinden 5 kez yeniden denenir ve tükenirse dead letter queue'ya düşer, kalıcı hata alan veritabanında `failed` olarak kalır; hiçbir mesaj sessizce kaybolmaz. Alıcıya en fazla bir kez ulaşmayı idempotency key sağlar ve bunun sağlayıcının anahtara uymasına bağlı olduğu açıkça yazılır.
4. Her şey API key olmadan, aynı Claude istemci koduyla çalışır.
5. Her dosyayı 30 dakikalık görüşmede açıklayabilirsin.
6. Değerlendiren 15 dakikada yargıya varabilir.

**Hedef olmayanlar:** CI dışındaki bonuslar, giriş ve roller, gerçek sağlayıcı, İYS entegrasyonu.

**Kaçınılacaklar:**
- Koşulu sessizce düşürüp daha geniş kitleye göndermek.
- Kanıttan güçlü iddia.
- Okunamayacak kadar uzun belge.
- Açıklayamayacağın kod.

## 3. Kısıtlar

- Frontend React, TypeScript ve Material UI (senin kararın, 29.12; mail seçimi adaya bırakıyor), backend Go, LLM Claude API.
- `docker compose up` ile tek komut kurulum (seed, RabbitMQ ve mock sağlayıcı dahil), `make test` key'siz ve makinede Docker dışında hiçbir şey kurulu olmadan çalışır (Go, Node, jq gerekmez).
- Uygulama key'i `.env` içindeki `ANTHROPIC_API_KEY`'den okur; repoda `.env.example` olur. `.env` yokken de `docker compose up` mock modda çalışır.
- Teslim: public GitHub reposu, `README.md` (kurulum, kısa mimari özeti, yetiştirilemeyenler), `DECISIONS.md`, projeye özgü `CLAUDE.md`, `ai-sessions/` (ham kayıtlar). Link aynı maile Reply All ile gider; repo değerlendirme bitene kadar public kalır.
- Go ve doğrudan AMQP senin için yeni; React bildiğin araç. Öğrenme süresi 7 günün içinde.
- Hazır harness ilk commit olur ve önceden hazırlandığı yazılır.

## 4. Değerlendirilen yaklaşımlar

Üç bağımsız tasarım üç jüri tarafından puanlandı.

| | A: Doğru kitle | B: Kanıtlı gönderim | C: Gördüğün gider |
|---|---|---|---|
| Derinlik | Claude'un seçtiği kişiler | Her mesajın hesabı | Pazarlamacının kontrolü |
| LLM | 5 / 5 / 5 | 3 / 3 / 3 | 4 / 4 / 4 |
| Backend güvenilirliği | 3 / 3 / 3 | 5 / 5 / 5 | 3 / 4 / 3 |
| Frontend | 4 / 4 / 4 | 3 / 3 / 3 | 5 / 5 / 5 |
| 7 güne sığar mı | 3 / 2 / 3 | 3 / 3 / 2 | 2 / 2 / 2 |

**Seçilen: A** (senin seçimin, 23.12). Neden: en ağır kritere oynuyor ve ilanın ölçtüğü şeyle aynı soruyu soruyor. B'den çökme sonrası "ulaşmış olabilir" işareti ve `make reconcile` alındı. C'den saklanan alıcı listesiyle onay alındı; oradan alınan Durdur düğmesi 29.12'de kapsamdan çıkarıldı.

## 5. Genel yapı

- Tek Go modülü, tek imaj, alt komutlar: `api`, `worker`, `provider`, `llm-mock`, `seed`, `reconcile`, `dlq-redrive`, `republish-overdue`, `eval`.
- Standart `net/http`, `pgx`, `amqp091-go`, elle yazılmış SQL. Web framework ve ORM yok.
- API, derlenmiş React dosyalarını da sunar.
- Kayıt PostgreSQL'dedir, kuyruklar RabbitMQ'da (11. bölüm). Onay, satırları ve outbox kayıtlarını tek transaction'da yazar; kuyruğa relay taşır.
- Compose servisleri: `postgres`, `rabbitmq` (sabit hostname, volume ve healthcheck ile; yönetim arayüzü localhost'ta), `api`, iki `worker`, `provider`, `llm-mock`.
- Compose açılışta migration'ı ve seed'i bir kez çalıştırır; veri varsa seed atlanır. Kuyrukları `api` ve `worker` açılışta aynı fonksiyonla tanımlar; aynı argümanlarla yeniden tanımlamak zararsızdır.
- Mock sağlayıcının kendi veritabanı ve kullanıcısı vardır; uygulama onun kaydına yazamaz.
- Her worker süreci dört tüketici (kanal başına `send` ve `retry`), bir relay döngüsü ve bir süpürücü döngüsü çalıştırır; kendi küçük portunda `/healthz` ve `/metrics` sunar. Bir kuyruğu iki worker'dan yalnızca biri okur.
- Worker, RabbitMQ ile bağı koparsa düzenli biçimde çıkar ve compose yeniden başlatır (11. bölüm, hata ve kapanma kuralları).
- `make outage` ve `make throttle` sağlayıcının yönetim uç noktasını çağırır; `make withdraw-consent` normalize edilmiş adresle tek bir SQL komutudur.
- **Mod:** `LLM_MODE=mock` (varsayılan) ya da `LLM_MODE=real`. İkisi de `.env.example`'da yan yana durur. `real` seçiliyken key yoksa uygulama açılışta hata verir. Key varken mock mod açıksa rozet bunu söyler. Uygulama modlar arasında asla kendiliğinden geçmez.

## 6. Veri modeli

On bir tablo, bir view.

1. `customers`: id, first_name (boş olabilir), last_name, email, phone, city (boş olabilir), birth_date, language, loyalty_tier, lifetime_spend_try.
2. `customer_events`: customer_id, type (visit, cart_add, purchase), category, amount_try, occurred_at.
3. `channel_consents`: channel, address, allowed, changed_at. Birincil anahtar (channel, address). Satır yoksa izin yok.
4. `campaigns`: brief, status (draft, sending, completed), güncel segment ve içerik sürümleri.
5. `segment_versions`: yalnızca eklenir. brief_hash, rule, channels, criteria (her ifadenin çözümüyle), offer, origin (model ya da insan), model, effort, prompt_version, schema_version, catalog_version, warnings (6 ile 9. kontrollerin sonuçları). Bir kitle sonucu ancak brief_hash kampanyanın güncel brief'iyle eşleşiyorsa güncel sürüm olur. Saklanan bir model cevabı yalnızca brief_hash ile birlikte bu beş sürüm alanı da aynıysa yeniden kullanılır; yoksa eski bir prompt'un cevabı sunulmuş olur. Yalnızca origin'i model olan satırlar yeniden kullanılır; mock modda `model` alanına "mock" yazılır, böylece mock cevabı gerçek modda sunulmaz. İnsan düzenlemesi yeni satıra uyarıları kopyalar; yalnızca değiştirilen ya da kaldırılan koşula ya da teklif değerine ait uyarı düşer.
6. `content_versions`: channel, segment_version_id (hangi kural ve teklif için yazıldığı), status, subject, body, origin (model ya da insan). Satır `generating` olarak açılır, bir kez `ready` ya da `failed` olur, ondan sonra değişmez.
7. `reviews`: campaign_id, sürüm id'leri, as_of, fingerprint, recipients (channel, customer id, address, metin hash'i), sayılar, acknowledgements (8. bölümdeki listenin kabul edilen maddeleri ve "herkes"), expires_at, approved_at. Kampanya başına en fazla bir onaylı review.
8. `deliveries`: id (aynı zamanda idempotency key), campaign_id, customer_id, channel, address, render edilmiş metin, state (queued, sending, retry_wait, sent, failed, dead, skipped), last_error, maybe_delivered, attempt_no, attempts, next_attempt_at, last_attempt_at, finished_at, lease_token, lease_until. `UNIQUE (campaign_id, channel, address)`. Onay ve yeniden kuyruğa alma `next_attempt_at`'i şimdiye ayarlar; "vade" her zaman bu sütundur.
9. `channel_state`: channel, paused_until.
10. `outbox`: id, delivery_id, exchange, routing_key, payload, deliver_at (yalnızca tekrarlar için), created_at, published_at.
11. `llm_calls`: step, model, prompt_version, attempt, stop_reason, hata kodları, token, gecikme. Müşteri verisi yok.

View `channel_reach`: müşteri, kanal, adres ve ulaşılamıyorsa nedeni. İznin tek tanımı budur.

**Adres normalizasyonu:** telefon yalnızca rakamlara ve ülke koduna, e-posta küçük harfe ve kırpılmış hâle çevrilir. Seed'de, izin satırlarında ve `deliveries.address`'te hep normalize hâli durur.

**Paylaşılan adres:** temsilci, kurala uyan müşteriler arasında en küçük id'li olandır. Adres bütün müşteri tablosunda birden fazla kişiye aitse selamlama nötr olur.

**Seed:** sabit rastgele tohumla 5.000 uydurma müşteri. Olay tarihleri seed'in çalıştığı güne göre görelidir. İçinde paylaşılan telefonlar, eksik ad ve şehirler, uzun adlar, satın alıp sonra yeni sepet dolduranlar olur. Katalog (şehirler, kategoriler, sadakat seviyeleri) küçük ve sabittir; tam listesini uygulayan seçer ve README'de yazar. Bir örnek brief yalnızca öznitelik koşullarıyla kanal başına yaklaşık 300 alıcı verir; DLQ demosu onu kullanır (olay pencereleri günler geçtikçe kaydığı için olay koşulu içermez).

## 7. Segment dili

**Tek seviye:** koşullar tek bir `all` ya da `any` ile bağlanır. En fazla 15 koşul. "İstanbul ya da Ankara" tek koşulun değer listesiyle ifade edilir. İç içe grup yok.

Koşul türleri:
- `attribute`: city, language ya da loyalty_tier; in / not_in; değerler
- `number`: age ya da lifetime_spend_try; en az / en çok; değer
- `event`: visit, cart_add ya da purchase; oldu / olmadı; within_days; min_count (yalnızca "oldu" için); category
- `cart_abandoned`: within_days

Anlamlar:
- "Son N gün", dondurulmuş zamandan geriye N gün demektir; alt sınır dahildir. Testler 29, 30 ve 31. günü sabitler.
- `olmadı`: pencere içinde o türden hiç olay yok.
- **Pencere verilmemişse** 30 gün yazılır ve her zaman "sistem varsaydı" diye işaretlenir; penceresiz "hiç" `unclear` olur. `min_count` brief sayı vermiyorsa boş bırakılır.
- **Sınırlar kapsayandır.** Yaş ve adette "N'den büyük / fazla" en az N+1, "N'den küçük / az" en çok N-1 yazılır; "N yaş üstü" N'yi içerir. Cümle kapsayan değeri gösterir.
- `cart_abandoned` (benim kararım): pencere içinde sepete ekleme var ve son eklemeden sonra satın alma yok. Pencere içindeki daha eski bir satın alma kişiyi dışlamaz. SQL'de bir kez tanımlanır.
- **Sepet ifadesinin tek anlamı.** "Sepetine ekleyip almayan" türünden ifadeler her zaman `cart_abandoned`'a bağlanır; prompt bunu söyler. Aynı ifade `cart_add` oldu ile `purchase` olmadı çifti olarak da yazılabilir ve o çift farklı kişileri seçer: 20 gün önce alışveriş yapıp 10 gün önce sepete yeniden ekleyen müşteri birincide vardır, ikincide yoktur. Kod, `all` altında bu çifti birlikte görürse uyarır. Kural yalnızca ifade ayrı bir satın alma penceresi, açık bir "hiç" ya da kategori taşımıyorsa geçerlidir: ayrı pencere ya da açık "hiç" varsa çift doğrudur ve uyarı yalnızca bilgilendirir; kategorili sepet ifadesi `unsupported` olur, çünkü `cart_abandoned` kategori taşımaz.
- Şehri boş olan kişi ne `in` ne `not_in` ile eşleşir. Cümle bunu söyler.

Kurallar:
- **"Herkes" ayrı bir kapsamdır** (`scope: everyone`) ve her zaman pazarlamacının açık onayını ister: "Bütün müşterilere gönderilecek: N kişi". Claude önerse de, son ifade düşürüldüğü için kural boş kalsa da aynı onay gerekir. Koşulsuz filtreli kural hatadır.
- **Tek seviyeye sığmayan istek** (ve ile veya'nın karıştığı ya da bağlacın belirsiz olduğu brief) `unsupported` ya da `unclear` olarak bildirilir; Claude bağlayan metni bir kitle ifadesi olarak döner.
- İzin kural diliyle ifade edilemez.
- Katalog her değerin Türkçe eş anlamlılarını ve yaygın yazımlarını da tutar; prompt'taki liste ile doğrulayıcı aynı katalogdan üretilir. Katalogda adı ya da eş anlamlısı olmayan bir etiket, katalogdaki bir alanda olası karşılığı varsa ("sadık müşteri") `unclear`, hiçbir alana karşılık gelmiyorsa ("iPhone kullanıcıları") `unsupported` olur; notta olası karşılığı yazılır. Bu bir prompt kuralıdır: kod katalogda olmayan bir değeri yakalar (kontrol 2), ama bir etiketin var olan bir değere doğrudan bağlanmasını yakalayamaz. Onu eval ölçer.
- Claude yalnızca göreli pencere yazar. Tarihe kod çevirir (Europe/Istanbul) ve ekran o tarihleri gösterir.
- Derleyici sabit SQL parçaları ve bağlı değerler kullanan bir Go `switch`'idir. Modelden gelen hiçbir metin SQL olmaz. Kitle sorgusu transaction içinde `SET LOCAL ROLE` ile salt okunur role geçerek çalışır; sorgudan hemen sonra, herhangi bir yazmadan önce `RESET ROLE` gelir. Salt okunur role asla yazma yetkisi verilmez.
- İkinci bir fonksiyon aynı kuraldan Türkçe cümleyi yazar. Pazarlamacı modelin metnini değil bunu okur. Cümle sabit varsayımları açıkça söyler; sepet için: "son sepete eklemeden sonra satın alma yok; daha eski bir satın alma kişiyi dışlamaz".

## 8. Claude hattı

Sabit hat: bir kitle çağrısı, ardından açık olan her kanal için bir metin çağrısı. Tool ve ajan döngüsü yok. Çıktı JSON şemasıyla alınır ve kodda yeniden kontrol edilir. Üretimde aynı brief birkaç kez çağrılıp oylanmaz ve cevabı ikinci bir model denetlemez: benzer işlerde örneklerin uyumu zayıf ile orta arası bir işaret, ikinci model karışık sonuç verdi; bu iş için ölçüm yok ve ek maliyeti gerekçelendirmiyor.

### Prompt'un sabit kısmı

- **Bir sayfalık tanım.** Her koşul türü için bir satır anlam, bir Türkçe örnek ve bir "bu değil" örneği. Katalog değerleri eş anlamlılarıyla. Pencere ve sınır kuralları, sepet ifadesinin tek anlamı ve katalogda olmayan etiket kuralı (7. bölüm). Sayfa kısa tutulur ve tanımlar yalnızca burada durur, şema açıklamalarında tekrarlanmaz.
- **3 ile 5 Türkçe çalışılmış örnek:** sıradan bir brief, olumsuz fiil ("almayan"), desteklenmeyen bir ifade, başka okuması olan bir ifade (`unclear`), ve / ya da karışan bir istek. Eval brief'leri ve ifadeleri örnek olarak kullanılmaz: "VIP" prompt'un hiçbir yerinde geçmez, prompt'taki etiket örneği "sadık müşteri"dir.
- **Nötr talimat:** "bir ifade kataloğa uymayabilir; her birini ayrı değerlendir". "Sorunları bul" denmez; o dil geçerli istekleri de reddettirir.
- **Beklenti:** `unsupported`, `unclear`'dan belirgin biçimde daha sık yakalanır ama o da güvenilir değildir (benzer bir çalışmada yakın türlerde yaklaşık 0,6 ile 0,75; belirsizlikte 0,2). İkisi de güvenlik ağı sayılmaz. Belirsizliği tanımların azaltması beklenir; bunu eval ölçer.

### Çağrı 1: kitle

Çıktı:
- `criteria[]`: source_phrase, role (audience, offer, tone, channel, other), note, condition_ids, verdict (mapped, unsupported, unclear). Kısa `verdict` alanı sonda durur. `note` tek satırlık bir açıklamadır ve ekranda yalnızca `unsupported` ve `unclear` ifadelerde gösterilir. Şemada adı `reasoning` ya da `thinking` olan bir alan kullanılmaz; güncel modellerde redde yol açabiliyor.
- `scope` (filtered ya da everyone) ve `rule` ya da null
- `channels`: sms, email ya da ikisi. Brief söylemiyorsa ikisi seçilir, pazarlamacı birini kapatabilir.
- `offer`: indirim, kod, bitiş tarihi (brief'in kendi sözleriyle); her biri boş olabilir

Modelin yazdığı bir genel durum alanı yok. Sonucu kod çıkarır.

Koddaki kontroller, sırayla. 4 ile 9 arası yalnızca model çıktısına uygulanır; insan düzenlemesine değil.
1. Ayrıştırmadan önce stop reason. Ret gösterilir ve tekrar denenmez. Kesilmiş cevap daha yüksek sınırla bir kez yeniden denenir. Şema hatası bir kez yeniden gönderilir.
2. Alanlar, operatörler ve değerler kataloğa karşı. Katalogda olmayan bir değer onarıma gönderilmez; kod o koşulu gösteren ifadeyi `unclear` yapar. Yoksa onarım uydurulmuş değeri sessizce gerçek bir değere çevirebilir.
3. Her kaynak ifade brief'te geçiyor mu. Karşılaştırma tek bir fonksiyondadır: Unicode biçimi, i harfinin dört yazımı, kesme işaretleri, tırnaklar ve boşluklar eşitlenir, sonra düz alt dizi aranır. Bulanık eşleştirme ve kök bulucu yoktur.
4. Claude'un yazdığı her koşul, herhangi bir kitle ifadesi tarafından gösteriliyor mu.
5. Rolü `audience` ve kararı `mapped` olan her ifade en az bir koşul gösteriyor mu. `scope: everyone` için `condition_ids` içinde ayrılmış `everyone` kimliği kullanılır ve tam olarak bir eşlenmiş kitle ifadesi onu gösterir.
6. Hiçbir ifadenin kapsamadığı brief metni "kullanılmadı" diye listelenir ve onay penceresindeki listeye girer. Noktalama ve koddaki kısa sabit kelime listesi (gönder, duyur, ve, olsun, kullanıcılara, müşterilere ve benzerleri) sayılmaz; liste README'de durur. `other` diye etiketlenen ifadeler aynı listede gösterilir.
7. Brief'teki her yüzde, TL tutarı ve kod teklifte var mı, teklifteki her biri brief'te var mı. "%30", "yüzde 30" ve "30%" eşit sayılır. Uyuşmazlık uyarıdır. Bir tutarın yalnızca kitle ifadesinin içindeki geçişi teklif için aranmaz ("5.000 TL'den fazla harcayanlar"). Bitiş tarihi kodla kontrol edilmez; ekranda ayrıca vurgulanır.
8. Kitle koşulundaki her sayı (gün, adet, yaş, tutar), o koşulu gösteren `audience` ifadelerinin birinde geçiyor mu. Sayı bütün olarak karşılaştırılır (alt dizi değil), binlik ayırıcı atılır, yüzde işaretli sayı sayılmaz. "N hafta" 7N, "N ay" 30N gündür; kısa bir sayı sözcüğü listesi tanınır. "Büyük", "fazla", "küçük" ya da "az" geçen ifadede N+1 ve N-1 de var sayılır. Boş ya da 1 olan `min_count` aranmaz. Ortak bir pencere iki koşula da bağlanır. Sayı bulunamazsa değer "sistem varsaydı, bağlı ifadede yok" diye işaretlenir ve onay listesine girer; tanınmayan yazım engellemez, uyarır. Örnek: "sepetinde ürün bırakanlar" yazan bir brief, modelin kendi koyduğu 30 günle sessizce geçemez. Sınırı: eşlenmiş bir ifadeden düşen sayıyı yakalamaz.
9. `all` altında `cart_add` oldu ile `purchase` olmadı birlikteyse uyarı (7. bölüm).

6 ile 9. kontrollerin sonuçları `segment_versions.warnings` alanına yazılır. Onay listesi oradan kurulur ve insan düzenlemesinde yalnızca ilgili uyarı düşer (6. bölüm).

Bu kontrollerin sınırı: Claude bir kitle ifadesini yanlış koşula bağlarsa kod bunu yakalayamaz. Savunma dört şeydir: prompt'taki tanımlar, ifade listesinin bağlı koşuluyla birlikte ekranda durması, kural cümlesi ve eval'deki tuzak brief'ler. Alıntı kontrolü yalnızca ifadenin brief'te geçtiğini gösterir, doğru koşula bağlandığını göstermez. Okumak da zayıf bir güvencedir: bir çalışmada (97 kişi, SQL çıktısı) uzman olmayanlar yanlış sonuçların yaklaşık yarısını kabul etti; pazarlama ve satış çalışanlarıyla yapılan küçük bir çalışmada da hiçbir hata tutarlı biçimde yakalanmadı. README bunları güvence diye sunmaz.

**Boş kural.** `rule: null`, en az bir kitle ifadesi `unsupported` ya da `unclear` ise geçerli bir cevaptır ve onarılmaz. Kural boşsa ve açık ifade de yoksa sonuç "brief hedef kitle söylemiyor"dur: pazarlamacı brief'i yeniden yazar ya da açıkça "herkes"i seçer.

**Sonuç:** açık bir `unsupported` ya da `unclear` ifade varsa durdur. Yoksa derle, say, göster. Kitle adımı en fazla üç çağrı yapar (ilk çağrı, bir kesilme ya da şema tekrarı, bir onarım).

**İfadelerin çözümü.** Her ifade ayrı çözülür ve seçim saklanır. İki yol vardır: brief'i yeniden yazmak ya da "bu ifade olmadan devam et". İkincisinde kuralda kalan koşullar adlarıyla listelenir ve yeni sayı gösterilir. Geriye koşul kalmıyorsa "herkes" onayı devreye girer. Pazarlamacı bir ifadenin gösterdiği koşulu kaldırırsa o ifade yeniden açılır.

**Teklif.** Kuralın yanında gösterilir, düzeltilebilir ve onay penceresinde tekrar edilir. Teklif ya da kural değişirse yeni `segment_versions` satırı oluşur.

### Çağrı 2 ve 3: metin, kanal başına bir tane, paralel

- Girdi: kural cümlesi, teklif, ton, izinli değişken ve bu kitledeki en uzun ada göre karakter bütçesi.
- Sunucu kısmi JSON'dan `body` (e-postada ayrıca `subject`) alanının büyüyen değerini çıkarır ve SSE ile üç tür olay yollar: `delta`, `repair` (nedeniyle) ve `final` (doğrulanmış metin). Ekran `final` gelene kadar metni soluk gösterir.
- Kısa bir SMS tek parça görünebilir. Brief JSON istediği için şema kalır ve README bunu söyler. Sahte yazma efekti yok.
- Üretim başlarken satır `generating` durumunda açılır. Sayfa yenilenirse ekran "üretiliyor" der ve satırı sorgular; akışa yeniden bağlanmaz. Üretim sürerken ikinci bir üretim başlatılamaz.
- API açılışta kalan `generating` satırlarını `failed` yapar; 2 dakikadan eski bir `generating` satırı da başarısız sayılır.
- Güncel sürüm göstergesi yalnızca satır `ready` olduğunda ve üretim başladığından beri değişmediyse ilerler. Geç biten bir model sonucu daha yeni bir insan sürümünün üzerine yazılmaz.
- **Eskimiş metin:** metin yalnızca kural ya da teklif, yazıldığı sürümdekinden farklıysa eskimiş sayılır. Kanal açıp kapamak ya da bir uyarıyı onaylamak metni eskitmez.

### Prompt injection

Brief güvenilmeyen kullanıcı girdisidir; resmi mail bunun nasıl yönetildiğinin açıklanmasını istiyor.

- Brief, prompt'ta talimatlardan ayrı, işaretli bir blokta veri olarak verilir; talimat bunu açıkça söyler.
- Modelin çıktısı yalnızca şemalı JSON'dur. Hiçbir metni SQL olmaz; kural kataloğa karşı doğrulanır ve sabit parçalardan derlenir.
- Model bir kuralı ancak önerebilir. İzin, hız sınırı ve karakter sınırları kodda uygulanır; brief bunları değiştiremez.
- "Herkes" her zaman açık onay ister; brief içindeki bir cümle bunu atlatamaz.
- İçerikte `{{first_name}}` dışındaki değişken, HTML ve link engellenir.
- Kalan risk: brief'teki bir talimat metnin tonunu ya da içeriğini saptırabilir, ya da geçerli ama yanlış bir kural ürettirebilir. Bunu kod yakalayamaz; kural cümlesi, sayılar ve önizleme insana gösterilir.
- `DECISIONS.md` bunu yazar; 14. bölümdeki injection testleri ve eval brief'i gösterir.

### Review'a geçiş kapısı

Review ancak şunların hepsi tutuyorsa başlar: açık her kanalın `ready` bir metni var; açık kitle ifadesi yok; "herkes" seçildiyse açıkça onaylanmış. Pazarlamacının ayrıca karar vermesi gereken yalnızca iki engel vardır: çözülmemiş kitle ifadesi ve "herkes". Eksik metin, 9. bölümün engelleyen kuralları ve boş kitle akışı ayrıca durdurur. "Herkes" onayı review başlatma isteğinde taşınır; sunucu onsuz reddeder ve kabulü review satırına yazar. Sayfa yenilenirse ya da kitle sürümü değişirse yeniden sorulur.

Geri kalan uyarılar ayrı pencerelerle sorulmaz; onay penceresinde tek bir listede gösterilir: kullanılmayan metin, `other` ifadeler, sistemin varsaydığı sayılar, brief ile teklif uyuşmazlığı (kontrol 7), sepet çifti uyarısı, eskimiş metin ve içerik uyarıları. Liste boş değilse gönder düğmesinin üstündeki tek onay kutusu işaretlenmeden onay verilemez; bunu sunucu da zorlar (10. bölüm). Liste ve kabulü review satırında saklanır. Neden tek liste: tekrarlanan uyarılar dikkati azaltabiliyor; bunun kanıtı dolaylı.

### Onarım

Tek tur, hataların tam metniyle, yalnızca mekanik hatalar için. Dürüst bir `unsupported` ya da `unclear` geri gönderilmez. İlk geçerli JSON cevabındaki her açık kitle ifadesi, onarım ne derse desin, kendi metniyle pazarlamacıya listelenir. Koşullar id ile değil içerikle karşılaştırılır. Onarım yalnızca hatada adı geçen koşulu ya da ifadeyi değiştirebilir; kontrol 5 hatasında o ifadeye bir koşul ekleyebilir. Açık ifade sayısı azalırsa, ya da `all` / `any`, kapsam, teklif ya da başka bir koşul değişirse onarım reddedilir. Hâlâ geçersiz gelen onarım da reddedilmiş sayılır. Reddedilen onarımda ilk cevap yalnızca okunur gösterilir ve tek yol brief'i yeniden yazmaktır. Tek tur zaman için seçildi; ikinci turun gerekip gerekmediğine ilk gerçek koşulara bakılarak karar verilir.

### Mock Claude ve kayıtlı cevaplar

- Mock, gerçek SDK'nın arkasında duran küçük bir HTTP servisidir. Gerçek istemci, akış ayrıştırma ve stop reason kodu key'siz test edilir.
- Küçük bir kelime dağarcığı bilir, gerisini desteklenmiyor olarak bildirir. İşaret kelimeleri ret, kesilme ve fazla uzun metni tetikler. Dağarcık README'de listelenir.
- Key varsa: üç örnek brief için gerçek Claude cevapları kaydedilir. Kitle kaydının anahtarı brief metninin birebir hâlidir. Metin kayıtlarının anahtarı kanal ile kuralın (göreli pencerelerle, tarihsiz) ve teklifin hash'idir. Eşleşme yoksa mock kendi metnini döner ve etiket "mock" olur. Kayıtlar prompt dondurulduktan sonra alınır ve model, effort, prompt, şema ve katalog sürümünü taşır; güncel sürümlerle uyuşmayan kayıt kullanılmaz.

### Model seçimi

Kitle için Opus 5.6, metin için Sonnet 5.6; ikisi de ayarda. Model karşılaştırması yok. `DECISIONS.md` bunu ölçülmüş değil, başlangıç seçimi olarak yazar.

### Kod yazarken dokümandan doğrulanacak Claude API notları

- Yapılandırılmış çıktı `output_config.format` ile; şema şekli garanti eder, değeri etmez. String uzunlukları zorlanmaz, sayısal sınırlar ve özyinelemeli şemalar reddedilir.
- Güncel modellerde belirli bir tool'u zorlamak yok.
- Thinking her zaman açık; derinlik `effort` ile ayarlanır. Cevabın ilk bloğu thinking olabilir, içerik blokları türüne göre seçilir.
- `stop_reason` her zaman önce okunur: `refusal`, `max_tokens` ve 5.6 modellerinde `schema_enforcement_failed`.
- Sabit önek (katalog, kurallar) cache'lenir, brief sona konur. Şema çağrılar arasında değişmez.

## 9. İçerik kuralları

Model metnini, insan düzenlemesini ve onayı tek bir Go fonksiyonu kontrol eder.

**Engelleyen:**
- 160 karakteri aşan SMS ya da 80'i aşan e-posta konusu; her gerçek alıcı için son metin üzerinde ölçülür. Hata, etkilenen alıcı sayısını ve en uzun örneği verir.
- `{{first_name}}` dışındaki her değişken. `{{city}}` bilerek yok: Türkçe ekler birçok şehirde yanlış olur.
- Boş metin, konuda satır sonu, HTML, ya da kodun e-postaya eklediği sabit mağaza linki dışında link.

**Onaylanacak uyarı** (onay penceresindeki listede): metinde teklifte olmayan bir yüzde, tutar ya da kod, ya da metinde eksik bir teklif değeri. Yalnızca uyarıdır, çünkü "%100 pamuk" doğru metindir.

**Bilgi:** SMS parça sayısı. Türkçe harfler asla sessizce değiştirilmez.

Diğer kurallar:
- Eksik adlar ve paylaşılan adresler "Değerli müşterimiz" olur.
- Kod her SMS'in sonuna kısa ve açıkça kurgusal bir opt-out satırı ekler. Bu satır 160 karaktere dahildir ve modele verilen karakter bütçesi ondan sonra kalan yerdir. 3. günde gerçek çıktılarla Türkçe metne yeterli yer kalıp kalmadığına bakılır.
- Karakterler normalizasyondan sonra Unicode karakter olarak sayılır. Tek geçerli sonuç backend'inkidir.
- Pazarlamacı her metni bir metin kutusunda düzenleyebilir; kayıt yeni bir `content_versions` satırıdır (origin insan) ve aynı kontrollerden geçer.
- Başarısız onarımdan sonra taslak hatalarıyla gösterilir ve pazarlamacı elle düzeltir.

## 10. Onay

1. **Review.** Kapı geçilince sunucu zamanı dondurur, kitleyi çözer, tekrarlanan adresleri çıkarır, her mesajı render eder, kontrol eder ve alıcıları her metnin hash'iyle saklar. Review 30 dakika geçerlidir.
2. **Pencere.** Gerçek tarihlerle kural cümlesi, ifade satırları (her ifade, bağlı koşulunun kodla yazılmış metniyle), teklif, düşürülen ifadeler ve tek bir onay listesi (8. bölüm). Kanal başına tablo: eşleşen, adresi yok, izni yok, tekrar, alacak. Tipik kişi ve en uzun metin örneği. Düğme sayıları taşır: "1.240 SMS ve 1.610 email gönder".
3. **Onay**, tek transaction'da:
   - Kampanyayı kilitle. Onay isteği review id'sini ve, liste boş değilse, listenin kabul edildiğini taşır. Id kampanyanın güncel ve süresi dolmamış review'ı değilse 409 döner; liste kabul edilmemişse istek reddedilir. Kabul aynı transaction'da review satırına yazılır.
   - Alıcıları ve metinleri dondurulmuş zamanla ve güncel izinle yeniden hesapla.
   - Parmak izi farklıysa 409 dön, çıkan ve giren kişileri adlarıyla ve metni değişen kişi sayısını söyle, hiçbir şeyi kuyruğa alma.
   - Aynıysa bütün `deliveries` satırlarını ve her biri için bir outbox satırını ekle, kampanyayı `sending` yap. Kuyruğa relay taşır.

**Parmak izi:** segment ve içerik sürüm id'leri, dondurulmuş zaman ve (kanal, adres, müşteri id, metin hash'i) dörtlülerinin sıralı listesi üzerinden hesaplanır.

İkinci tıklama var olan onayı döner. Boş kitle onaylanamaz. Onaydan sonra hiçbir şey düzenlenemez. İzin gönderimde sahiplenme adımında yeniden okunur (11. bölüm). Dondurulmuş zamandan sonraki satın almalar yok sayılır; bu belgelenir.

**Demo:** pencere açıkken `make withdraw-consent ADDRESS=...`. Onay reddedilir ve o kişi adıyla gösterilir.

## 11. Gönderim

Yapı kitabın iki bölümünü birleştirir (önerim üzerine senin kararın, 23.12): bildirim sisteminin düzeni (Alex Xu, 1. cilt, 10. bölüm) ve hata yönetimi (2. cilt, 11. bölüm, Şekil 10). Kuyruklar gerçek bir broker'da, RabbitMQ'da durur. Kanal başına gönderim kuyruğu birinci ciltten, retry kuyruğu ve dead letter queue (DLQ) ikinci ciltten gelir. Üçünü kanal başına birleştirmek bizim kararımız; kitabın hiçbir sayfası üçünü birlikte göstermez. İki bölümü de diskteki kopyalardan okudum.

| Kitaptaki parça | Kaynak | Buradaki karşılığı |
|---|---|---|
| Bildirim türü başına ayrı kuyruk; bir sağlayıcının kesintisi diğer türü etkilemesin | 1. cilt, 10 | `send.sms` ve `send.email`; `make outage CHANNEL=sms` ile gösterilir |
| Kuyruktan çeken worker'lar | 1. cilt, 10 | İki worker süreci; her kuyruğun tek aktif tüketicisi |
| Üçüncü taraf servis | 1. cilt, 10 | Mock SMS ve e-posta sağlayıcısı |
| Bildirim kaydı (veri kaybolmasın) | 1. cilt, 10 | `deliveries` satırı ve sağlayıcının kendi kaydı |
| Daha önce görülen olayı atma | 1. cilt, 10 | `attempt_no` ile bayat mesaj kuralı |
| Göndermeden önce opt-in kontrolü | 1. cilt, 10 | Sahiplenme adımında `channel_reach` üzerinden izin kontrolü |
| Bildirim şablonu | 1. cilt, 10 | `{{first_name}}` değişkenli metin |
| Kuyruktaki mesaj sayısının izlenmesi | 1. cilt, 10 | Açık satır ve DLQ derinliği metrikleri; durum sayfasında DLQ satırı |
| Retry kuyruğu: tekrar denenebilir hata buraya gider | 2. cilt, 11 | `retry.sms` ve `retry.email` |
| Eşik aşılınca dead letter queue | 2. cilt, 11 | `dlq.sms` ve `dlq.email` |
| Tekrar denenemeyen ilk hata veritabanına yazılır | 2. cilt, 11 | `failed` durumu; DLQ'ya girmez |
| Üstel bekleme; hata cevabında Retry-After | 2. cilt, 11 | 2^n saniye, 5 tekrar; mock 429'da Retry-After döner |
| Idempotency key HTTP başlığında; anahtar alıcının veritabanında tekil; tekrarlarda aynı anahtar | 2. cilt, 11 | `Idempotency-Key` başlığı delivery id'dir ve sağlayıcının veritabanında tekildir. Bizim eklememiz: `UNIQUE (campaign_id, channel, address)` |
| Dış servisle mutabakat | 2. cilt, 11 | `make reconcile` |

- **Kitapta olmayıp eklenenler:** jitter (senin), 429'da kanalın duraklaması, sağlayıcının saniyede 100 limiti (brief), outbox, süpürücü, DLQ'dan elle yeniden kuyruğa alma.
- **Kitapta olup burada olmayanlar:** kullanıcı başına sıklık sınırı (10. bölümün "rate limiting" dediği budur), geliştiriciye otomatik uyarı (burada yalnızca metrik var), olay takibi (açılma, tıklama), API kimlik doğrulaması, cache, push bildirimi.
- **Kitaptan bilerek ayrılan dört yer:**
  1. Kitap aynı anahtarla aynı anda gelen ikinci isteğe 429 döner. Burada 429 yalnızca hız sınırı demektir; mock ikinci isteğe ilk kabul cevabını döner.
  2. Kitabın bekleme örneği 1 saniyeden başlar; burada 2 saniyeden.
  3. Kitap büyüyen kuyruğa worker ekleyerek cevap verir. Burada worker eklemek hızı artırmaz, çünkü tavan sağlayıcının saniyede 100 limitidir; ikinci worker her kuyruk için yedektir.
  4. Şekil 10'da tekrar sırasında gelen "denenemez" hata DLQ'ya gider. Burada kalıcı hata hangi denemede gelirse gelsin `failed` olur.
- Birinci cilt tekrarların azaltılabileceğini ama tümüyle önlenemeyeceğini söyler. Burada o boşluğu sağlayıcının idempotency key'i kapatır; sağlayıcı anahtara uyduğu sürece.

### Neden RabbitMQ ve bedeli

- **Seçim:** RabbitMQ 4.4.2 (`rabbitmq:4.4.2-management`), quorum kuyrukları, Go istemcisi `amqp091-go`. Bir araştırma sekiz seçeneği resmi belgelerden karşılaştırdı; bu bölümdeki broker iddiaları ayrıca belgelerden ve 4.4.2 kaynak kodundan denetlendi. Hiçbir şey çalıştırılmadı.
- **Neden:** kuyruk, retry kuyruğu ve DLQ ayrı ve gerçek kuyruklardır; değerlendiren yönetim arayüzünde görür. 4.4 sürümünden beri quorum kuyruğu mesaj başına kesin bir teslim zamanı kabul eder (`x-opt-delivery-time` başlığı). 2^n ve jitter bu yüzden eklenti ya da adım başına ayrı kuyruk istemez.
- **Bedel:** PostgreSQL ile RabbitMQ birlikte commit edemez. Bu yüzden bir outbox tablosu, onu yayınlayan bir relay ve yarım kalanları toplayan bir süpürücü gerekir. Bu boyutta bir PostgreSQL kuyruğu daha sade olurdu; `DECISIONS.md` bunu açıkça yazar.
- **Sınır:** tek düğümlü broker dayanıklıdır ama yüksek erişilebilir değildir. README söyler.
- **Resmi mailin uyarısı:** daha büyük bir mimari tek başına artı puan getirmiyor ve çekirdek eksikken eklenenler sayılmıyor. Bu tasarım o uyarı bilinerek seçildi (senin kararın, 29.12). Bu yüzden önce `send` kuyruğuyla uçtan uca akış bitirilir; retry kuyruğu, DLQ ve yeniden kuyruğa alma ondan sonra eklenir (18. bölüm).
- **İlk gün üç kanıt testi:** (1) tek aktif tüketicili bir quorum kuyruğuna 3 saniye sonrası için yayınlanan mesaj 3 saniyeden önce gelmez; (2) worker'ın reddettiği mesaj DLQ'ya düşer; (3) teslim zamanı `int64` olarak gider. Gecikmeli teslim iki aylık bir özelliktir ve tek aktif tüketiciyle birlikte çalıştığını söyleyen bir belge bulunamadı.
- **Yedek:** birinci test geçmezse relay outbox satırını vadesine kadar tutar ve retry kuyruğuna gecikmesiz yayınlar. O zaman bekletmeyi PostgreSQL yapar: relay ve outbox metriği yalnızca vadesi gelmiş satırlara bakar ve `DECISIONS.md`'deki "bekletme broker'da" cümlesi çıkar.

### Topoloji

İki exchange, ikisi de kalıcı ve `direct`:
- `notifications`: `send.sms`, `send.email`, `retry.sms`, `retry.email` anahtarları aynı adlı kuyruğa gider.
- `notifications.dlx`: `dlq.sms` ve `dlq.email` anahtarları aynı adlı kuyruğa gider.

Kanal başına üç kuyruk vardır: `send`, `retry`, `dlq`. `send` ve `retry` kuyruklarının argümanları:
- `x-queue-type=quorum`. Gecikmeli teslim yalnızca quorum kuyruğunda çalışır.
- `x-single-active-consumer=true`. Kaç worker bağlanırsa bağlansın kuyruğu tek tüketici okur; o ölürse sıradaki devralır.
- `x-dead-letter-exchange=notifications.dlx` ve `x-dead-letter-routing-key=dlq.<kanal>`.
- `x-dead-letter-strategy=at-least-once` ile `x-overflow=reject-publish`. İkisi birlikte olmazsa broker'ın kendi attığı mesajlar kaybolabilir.
- `x-max-length=100000`. Dolarsa yayın reddedilir ve outbox satırı bekler.
- `x-delivery-limit=20`. Mesaj onaylanmadan kanal ya da bağlantı kapanırsa (çökme ya da düzenli çıkış) o mesajın teslim sayısı bir artar; 20'yi aşan mesajı broker DLQ'ya atar. Retry sınırı değildir.

`dlq` kuyrukları da quorum'dur, kalıcı tüketicileri yoktur ve `x-delivery-limit=-1` ile tanımlanır: onları yalnızca elle çalışan bir komut okur ve geri bıraktığı mesaj sınıra takılıp silinmemelidir.

`api` ve `worker` açılışta aynı fonksiyonla önce DLX tarafını, sonra iş kuyruklarını tanımlar. Argümanlar kuyruk tanımında durur; değiştirmek kuyruğu silip yeniden kurmayı gerektirir.

**Tüketiciler:** her tüketicinin kendi AMQP kanalı vardır ve onayı elledir. `send` tüketicisi 20, `retry` tüketicisi 10 mesajı aynı anda işler (prefetch ve goroutine sayısı aynıdır; ikisi de ayardır). Hızı sınırlayıcı belirler, eşzamanlılığı prefetch. Sağlayıcı yavaşlarsa hız düşer. Her worker iki bağlantı açar: biri dört tüketici için, biri relay için. İkisinden birinin kopması aynı kapanma kuralını çalıştırır.

### Kim neye karar verir

- **PostgreSQL karar verir.** Her mesajın durumu, deneme sayısı, sonraki deneme zamanı, anahtarı ve sonucu `deliveries` satırındadır. Durum sayfası buradan okur.
- **RabbitMQ taşır.** Mesaj küçüktür: delivery id, kanal ve `attempt_no`. Adres, metin ve durum mesajda yoktur.
- **Mesaj bir istektir, kanıt değil:** "bu satırın N. denemesini yap". Worker satırı ancak o denemeyi bekliyorsa sahiplenir; yoksa mesaj bayattır, onaylar ve bırakır. Bir mesajın iki kez yayınlanması ya da yeniden teslim edilmesi bu yüzden zararsızdır.
- İkisi çelişirse PostgreSQL haklıdır.

Birbirine benzeyen üç sayaç vardır:

| Sayaç | Ne zaman artar | Ne zaman sıfırlanır | Neye karar verir |
|---|---|---|---|
| `attempts` | Sonuçlanan her çağrıda (429 ve dolan lease dahil) | Yeniden kuyruğa almada | 6 olunca mesaj DLQ'ya düşer |
| `attempt_no` | Her yeni deneme isteğinde (tekrar, yeniden kuyruğa alma) | Hiç | Bayat mesajı ayırır |
| Broker'ın teslim sayısı | Mesaj onaylanmadan kanal ya da bağlantı kapanınca | Mesaj onaylanınca | 20'yi aşınca broker mesajı DLQ'ya atar |

Örnek: altı başarısız çağrıdan sonra `attempts` 6, `attempt_no` 6'dır. Yeniden kuyruğa almadan sonra `attempts` 0, `attempt_no` 7 olur.

### Teslim garantisi

- **Broker en az bir kez teslim eder.** Tekrar deneme de en az bir kez denemeyi sağlar; belirsiz bir sonuçtan (timeout, kaybolan cevap) sonra da yeniden denenir.
- **Alıcıya en fazla bir kez ulaşır.** Kitabın ifadesiyle bu idempotency'dir ve üç şey birlikte sağlar:
  1. Tekil satır: bir kampanyada aynı kanal ve adres için ikinci bir satır oluşamaz.
  2. Sahiplenme: bir denemeyi yalnızca bir worker başlatabilir.
  3. Sağlayıcı: kabul ettiği bir anahtarı ikinci kez göndermez.
- Anahtar delivery id'dir. Satırla birlikte doğar; bütün tekrarlar ve DLQ'dan yeniden kuyruğa alma aynı anahtarı kullanır. Broker'ın mesaj kimliği değildir ve deneme numarası içermez.
- Üçüncü madde sağlayıcının anahtara uymasına ve onu ne kadar sakladığına bağlıdır; `DECISIONS.md` açıkça yazar. Mock anahtarı süresiz saklar. Anahtarı olmayan bir sağlayıcıda belirsiz sonuç yeniden denenmemelidir.
- Anahtar mesajın ulaşacağını garanti etmez. Bazı mesajlar DLQ'da biter.

### Sağlayıcı sözleşmesi (ilk gün kâğıtta yazılır)

- İstek: kanal, adres, metin ve `Idempotency-Key` başlığı (delivery id).
- **Öncelik sırası:** önce kesinti, sonra anahtar, sonra limit ve enjekte hatalar. Kesinti sırasında sağlayıcı kapalıdır: anahtar okunmaz ve kabul edilmiş bir anahtar da 503 alır. Kesinti yokken kabul edilmiş bir anahtar, limitten ve enjekte hatalardan önce, ilk 2xx cevabını döner ve kayda `replayed` olarak geçer.
- **Kabul, anahtarın eklenmesidir** ve hata kararlarından sonra yapılır; 5xx, 4xx ve 429 anahtar bırakmaz. Anahtar sağlayıcının veritabanında tekildir. Aynı anda gelen iki istekten eklemede çakışan, ilk 2xx cevabını alır ve `replayed` yazılır. Aynı anahtar farklı metinle gelirse 422 döner.
- 2xx: kabul edildi, kayıtta `accepted`.
- **Tekrar denenebilir hata:** 5xx ve bağlantının reddedilmesi. Bir 5xx yalnızca o isteğin kabul edilmediğini söyler; aynı anahtarla yapılmış önceki istekler hakkında bir şey söylemez.
- **Kalıcı hata:** 429 dışındaki 4xx (geçersiz adres gibi). Kabul edilmedi ve tekrar denemek sonucu değiştirmez. Anahtar başına hatırlanmaz.
- **429:** hız sınırı sinyali; her zaman `Retry-After` başlığı taşır. Başlık saniye sayısı ya da HTTP tarihi biçiminde gelir; mock ikisini de üretir (ayarla seçilir, varsayılan karışık) ve HTTP tarihini bir sonraki tam saniyeye yukarı yuvarlar, yoksa tarih yolda geçmişe düşer.
- Sağlayıcı gelen **her** isteği, reddettiklerini de, zamanı ve sonucuyla kaydeder. Kendi limiti herhangi bir kayan saniyede 100 kabuldür. Limit kararı ve kaydedilen zaman isteğin **vardığı** andır, enjekte gecikmeden önce.
- Ayarlanabilir oranlar: tekrar denenebilir hata, kalıcı hata, 429, gecikme (örneğin 20 ile 150 ms, arada bir 5 saniyenin üstü) ve "kabul edildi ama cevap kayboldu". Enjekte 429'un varsayılanı binde 1'dir ve Retry-After 1 saniyedir; her 429 bütün kanalı durdurduğu için küçük görünen bir oran pahalıdır.
- İki komut: `make outage CHANNEL=sms SECONDS=180` süre boyunca hemen 503 döner; `make throttle CHANNEL=sms SECONDS=30` süre boyunca 429 döner. Kanal verilmezse ikisi de iki kanala uygulanır. Kısıtlama limitle aynı sıradadır: kabul edilmiş bir anahtar yine `replayed` alır.

### Outbox ve relay

- Mesaj gerektiren her durum değişikliği, **aynı transaction'da** bir `outbox` satırı yazar: onay (ilk gönderim), tekrar, DLQ'ya düşme ve yeniden kuyruğa alma.
- **Relay** her worker sürecinde bir döngüdür. Yayınlanmamış satırları `FOR UPDATE SKIP LOCKED` ile küme küme alır, kalıcı mesaj olarak ve `mandatory` işaretiyle yayınlar, her biri için broker'ın onayını (publisher confirm) süre sınırıyla bekler, sonra satırı yayınlandı diye işaretler.
- Onay gelmezse, olumsuz gelirse ya da kuyruk doluysa satır kalır ve sonraki turda yeniden denenir.
- **Yönlendirilemeyen mesaj da onaylanır**, ve geri çevrilme onaydan önce gelir. Relay bu yüzden önce kümenin bütün onaylarını bekler, sonra aynı döngüde geri çevrilenleri okur (mesaj kimliği outbox id'sidir; dinleme kanalının tamponu en az küme boyu kadardır) ve ancak ondan sonra satırları işaretler. Geri çevrilen satır işaretlenmez. Geri çevrilme topolojinin bozuk olduğunu gösterir: hata kaydı düşer ve süreç çıkar. Dışarıdan görünen: yeniden başlayan bir worker ve en eski yayınlanmamış outbox satırının büyüyen yaşı.
- Tekrar mesajı `x-opt-delivery-time` başlığıyla yayınlanır: `int64`, Unix milisaniye. `int` verilirse istemci değeri hata vermeden keser ve mesaj hemen teslim edilir.

| Ne olursa | Sonuç |
|---|---|
| Commit'ten önce çökme | Hiçbir şey olmadı |
| Commit'ten sonra, yayından önce çökme | Satır yayınlanmamış durur; relay sonra yayınlar |
| Yayından sonra, işaretlemeden önce çökme | Mesaj iki kez yayınlanır; ikisi de aynı `attempt_no`'yu ister, biri sahiplenir, diğeri bayattır |
| RabbitMQ kapalı | Outbox satırları bekler; worker çıkar ve compose yeniden başlatır |

### Bir mesajın yolu

Her mesaj için altı adım:

1. **Bak.** Satırı kilitsiz oku. Mesajdaki `attempt_no` satırdakiyle aynı değilse ya da satır `queued` ya da `retry_wait` değilse mesaj bayattır: onayla ve bitir. Satır hiç yoksa mesaj yine bayattır: hata kaydı düşer ve onaylanır; satırın bulunamaması veritabanı hatası değildir. Bayat mesaj hız jetonu harcamaz.
2. **Jeton al.** Kuyruğun kendi hız sınırlayıcısından.
3. **Sahiplen.** Kısa tek bir transaction; içinde asla beklenmez. Satırı kilitler, 1. adımı yeniden doğrular ve dört sonuçtan birini döner:
   - **Bayat:** onayla, bitir.
   - **Kapandı:** `channel_reach` bu adrese artık izin vermiyor. Satır `skipped` olur; onayla, bitir.
   - **Bekle:** kanal duraklatılmış ya da satırın vadesi gelmemiş. Transaction biter; mesaj onaylanmadan o zamana kadar beklenir ve 1. adıma dönülür. Vadesi gelmemiş bir mesaj, broker'ın gecikmeyi uygulamadığını gösterir: bir sayaç artar ve sürekli artan bir değer kurulum hatasıdır. `next_attempt_at` tam milisaniye olarak hesaplanır ki yuvarlama yüzünden erken görünmesin.
   - **Sahiplenildi:** durum `sending`, yeni token, 20 saniyelik lease, `last_attempt_at`.
4. **Çağır.** `Idempotency-Key` delivery id, timeout 5 saniye. HTTP istemcisinin kendi tekrarı kapalıdır; yalnızca bu katman tekrar dener. Kalan süre `lease_until` ile duvar saati karşılaştırılarak bulunur. 6 saniyeden az kaldıysa çağrı yapılmaz, mesaj onaylanır ve satırı süpürücü alır; bu nadir durumda çağrısız bir deneme sayılır.
5. **Yaz.** Tek transaction, `WHERE state = 'sending' AND lease_token = ...` koşuluyla: sonuç ve gerekiyorsa outbox satırı. Hiçbir satır değişmezse lease kaybedilmiştir: hiçbir şey yazılmaz.
6. **Onayla.** Commit'ten sonra.

Sahiplenme jetondan sonra geldiği için sırada beklerken çöken bir worker "çağrı yapılmış olabilir" diye sayılmaz. İzin, çağrıdan hemen önce, sahiplenme transaction'ında okunur.

### Sonuçlar

| Sonuç | Ne olur | Deneme sayılır mı |
|---|---|---|
| 2xx, ya da aynı anahtar için `replayed` | `sent`, yani sağlayıcı kabul etti. Arayüz ve README "teslim edildi" demez | Evet |
| Tekrar denenebilir hata (5xx, bağlantı reddi) | Retry kuralı | Evet |
| Timeout ya da kaybolan cevap | `maybe_delivered` işaretlenir, retry kuralı | Evet |
| 429 | Kanal duraklar, retry kuralı | Evet |
| Lease `sending` durumunda doldu | `maybe_delivered` işaretlenir, retry kuralı (süpürücü yapar) | Evet |
| Kalıcı hata | `failed`. Tekrar denenmez, DLQ'ya girmez | Evet |

`maybe_delivered` bir kez işaretlenince silinmez; yeniden kuyruğa alma da silmez. "Dışlayamıyoruz" demektir, "sağlayıcıda büyük olasılıkla var" değil. Üç yerden doğar: timeout, kaybolan cevap ve `sending` durumunda dolan lease.

### Retry kuralı

- İlk denemeden sonra en fazla **5 tekrar**, yani toplam en fazla 6 çağrı.
- Başarısız bir çağrıdan sonra `attempts` n ise ve n en fazla 5 ise satır `retry_wait` olur, `attempt_no` bir artar, `next_attempt_at = şimdi + bekleme` yazılır ve aynı transaction'da `retry.<kanal>` için bir outbox satırı eklenir. n 6 ise mesaj DLQ'ya düşer.
- n. tekrardan önceki bekleme **2^n saniye** üzerinden hesaplanır: 2, 4, 8, 16, 32.
- **Jitter:** beklemenin yarısı sabit, yarısı rastgeledir. n. bekleme 2^n / 2 ile 2^n saniye arasındadır; beş beklemenin toplamı 31 ile 62 saniye arasında kalır. Tam rastgele jitter neredeyse sıfır bekleme seçebilir ve beş hakkı kısa bir kesintide bitirebilir; bu yüzden yarısı sabit.
- Bekleme en kısa süredir. Vadesi gelen tekrar, retry kuyruğunun sırasını ve hız sınırını da bekler.
- Her tekrar aynı anahtarla gider. Bekleme birimi bir ayardır (varsayılan 1 saniye); testler kısaltır.

### Hız sınırı ve 429

- Her kuyruğun süreç içinde kendi sınırlayıcısı vardır, burst 1: `send` kuyrukları saniyede 65, `retry` kuyrukları saniyede 20. Kanal başına toplam 85; limit 100. İki sayı da ayardır.
- Kuyruğu tek aktif tüketici okuduğu için iki worker çalışsa da hız ikiye katlanmaz. Bunu broker sağlar, kod değil.
- **Bölüşümün anlamı:** tekrarlar ilk gönderimlerin hız payını kullanamaz (429 duraklaması ikisini de durdurur) ve iki akış birlikte limiti aşamaz. **Bedeli:** kesintisiz bir kampanya daha yavaş gider ve kesinti sonrası toparlanma uzundur (aşağıdaki tablo).
- **15'lik pay neden var:** jeton sahiplenmeden önce alınır. Veritabanı oyalanırsa jetonunu almış çağrılar birlikte çıkar. Pay yaklaşık 170 ms'lik bir oyalanmayı karşılar; daha uzununda sağlayıcı 429 döner ve aşağıdaki kural işler.
- **Devralma:** tüketicinin ilk mesajı geldiğinde bütün işleyicileri ortak bir kapıda 1 saniye bekler; hiçbiri bu süre dolmadan jeton almaz. Eski tüketicinin uçuştaki çağrılarıyla aynı saniyeye düşmeyi bu önler.

**429 gelince** (deneme sayılması senin kararın; kanalın duraklaması benim eklemem):
- Mesaj bir deneme harcar ve en büyüğü(2^n beklemesi, Retry-After) kadar bekler.
- Kanal duraklar: `channel_state.paused_until = en büyüğü(mevcut, Retry-After'ın gösterdiği an)`. Başlığa tam uyulur, üst sınır konmaz; resmi mail retry stratejisinin bu başlığa uymasını istiyor. İki biçim de okunur: saniye sayısı ve HTTP tarihi. Başlık yoksa, tarih geçmişteyse ya da değer okunamıyorsa 1 saniye beklenir ve loglanır. Taşan ya da aşırı büyük bir değer en büyük süreye sabitlenir, 1 saniye sayılmaz.
- `paused_until`, sonucu yazan transaction'dan ayrı yazılır ve lease kaybedilmiş olsa da yazılır; yoksa geç gelen bir 429 duraklamayı kaybettirir.
- Bilinen sınır: işleyici duraklama boyunca mesajı onaylamadan tutar. 30 dakikayı aşan bir Retry-After'da broker tüketiciyi iptal eder, worker kapanma kuralıyla çıkar ve yeniden başlar. Başlığa yine uyulur, çünkü her sahiplenme `paused_until`'i yeniden okur. Ama her döngü mesajların teslim sayısını artırır; 20'yi aşan mesajı broker kendi DLQ'ya atar ve o satır açık kalır. Mock en fazla 60 saniyelik değer üretir; README bu sınırı yazar.
- Neden ikisi birden: 429 tek bir mesajla değil kanalla ilgilidir. Duraklama olmazsa uzun bir kısıtlama küçük ve orta kampanyaların haklarını bitirir, büyüklerinde de binlerce boş çağrı yapar.
- Duraklama veritabanında durur, çünkü bir kanalın iki kuyruğunu farklı süreçler okuyor olabilir ve durum sayfası da onu gösterir.
- Duraklama başladığı anda uçuşta olan çağrılar da 429 alabilir; her biri bir deneme harcar.
- Altı kez 429 alan mesaj DLQ'ya düşer. Ama sağlayıcı sürekli 429 dönerse büyük bir kampanyanın bitmesi saatler sürebilir, çünkü her duraklamada yalnızca uçuştaki çağrılar hak harcar. Kampanyayı durdurma düğmesi kapsam dışıdır; README bu sınırı yazar.

### Dead letter queue

- **Girenler:** 5 tekrarı tükenen mesajlar. Worker'ın transaction'ı satırı `dead` yapar ve `notifications.dlx` için bir outbox satırı yazar; relay yayınlar. Broker'ın kendi attıkları da buraya düşer: teslim sınırını aşan ya da worker'ın bozuk diye reddettiği mesaj.
- **Girmeyen:** kalıcı hata. Veritabanında kalır (`failed`); yeniden denemek sonucu değiştirmez ve DLQ'yu doldurup derinlik metriğini anlamsız kılar. Kitap bunu ilk hata için yapar; burada tekrarlarda da aynı kural geçerlidir.
- **DLQ mesajı:** delivery id, kanal, `attempt_no`, kullanılan deneme sayısı ve son hata kodu. Adres ve metin yoktur. Broker'ın kendi attığı kopyalar yalnızca ilk üç alanı taşır.
- **Sayı ve yeniden kuyruğa alma PostgreSQL'deki `dead` satırlardan yapılır.** AMQP ile bir kuyruğu tüketmeden listelemek mümkün değildir; yalnızca tek mesaj gösteren bir komut satırı aracı vardır. Kuyruk derinliği ayrı bir metriktir.
- `dead` satırlar kendiliğinden işlenmez.

**Yeniden kuyruğa alma:** `make dlq-redrive CAMPAIGN=...`. Arayüzde düğmesi yoktur (kapsam dışı). Kararı PostgreSQL verir, kuyruk sonra temizlenir.
1. **Satırlar.** Tek transaction: kampanya satırı `FOR UPDATE` ile kilitlenir. Kampanyanın her `dead` satırı `queued` olur: `attempt_no` artar, `attempts` sıfırlanır, `next_attempt_at = şimdi`, `finished_at` ve lease temizlenir, `maybe_delivered` korunur, `send.<kanal>` için outbox satırı yazılır. Bu satırların henüz yayınlanmamış DLQ outbox satırları yayınlandı diye işaretlenir. Kampanya `completed` ise yeniden `sending` olur.
2. **Kuyruk temizliği.** Kanalın DLQ'su boşalana kadar mesaj okunur; başlangıçtaki sayıya güvenilmez. Satırı artık `dead` olmayan, `attempt_no`'su satırdakinden farklı olan, satırı bulunmayan ya da okunamayan mesaj tek tek onaylanır. Kalanlar (başka kampanyaların hâlâ `dead` satırları) tur bitene kadar onaysız tutulur ve sonunda kanaldaki bütün onaysız mesajlar tek bir `basic.nack` ile (etiket 0, `multiple` ve `requeue` açık) geri bırakılır. `basic.reject` kullanılmaz.

Mesajın gövdesinden yalnızca delivery id ve `attempt_no` okunur; kampanya ve durum satırdan gelir. İkinci adım yarıda kalırsa kuyrukta bayat mesaj kalır ve sonraki tur temizler. DLQ mesajı kaybolmuş bir `dead` satır da birinci adım sayesinde yeniden kuyruğa alınır.

Aynı anahtar kullanılır ve gönderim aynı hız sınırından geçer. İzin sahiplenmede yeniden okunur. Broker'ın shovel aracı kullanılmaz: PostgreSQL'i atlar ve sahiplenme o mesajları atar.

`maybe_delivered` işaretli bir satır yeniden kuyruğa alınırsa üç sonuç olabilir: sağlayıcı onu daha önce kabul ettiyse `replayed` döner ve satır `sent` olur; etmediyse şimdi gönderir; izin gitmişse çağrı yapılmaz ve satır `skipped` olur. Hiçbirinde alıcıya ikinci bir mesaj gitmez.

### Süpürücü

Her worker sürecinde birkaç saniyede bir çalışan bir kural ve bir kontrol. İkisi de tekrar çalıştırılabilir.

1. **Dolan lease.** `sending` durumunda lease'i dolan satır: token silinir, `maybe_delivered` işaretlenir, deneme sayılır ve retry kuralı uygulanır.
2. **Tamamlanma kontrolü.** Yalnızca `sending` durumundaki kampanyalar için. Kampanya satırı `FOR UPDATE` ile kilitlenir ve durum kilitten sonra yeniden okunur; açık satırlar (`queued`, `sending`, `retry_wait`) ayrı bir sorguyla sayılır; yoksa kampanya `completed` olur. `dead` satırlar kampanyayı açık tutmaz.

**Broker'ın kaybettiği mesaj otomatik onarılmaz.** RabbitMQ verisi kaybolursa, bir kuyruk boşaltılırsa ya da broker bir mesajı kendi DLQ'ya atarsa satır `queued` ya da `retry_wait` olarak açık kalır ve kampanya tamamlanmaz. Bu sessiz değildir: "vadesi gelmiş en eski satırın yaşı" metriği ve durum sayfası gösterir. Onarım elledir: `make republish-overdue CAMPAIGN=... OLDER_THAN=300`, vadesi o kadar geçmiş açık satırlar için aynı `attempt_no`'yu outbox üzerinden yeniden yayınlar. Fazladan kopya zararsızdır, çünkü yalnızca bir sahiplenme kazanır. Otomatik bir kural bilerek yok: denetimde, sırada bekleyen sağlam satırları kayıp sanıp `dead` yaptığı görüldü.

### Son durumlar

Son durum tek bir fonksiyonla belirlenir ve `finished_at` yazılır. Dört son durum vardır: `sent`, `failed`, `dead`, `skipped`.

| Durum | Sonuç |
|---|---|
| Sağlayıcı kabul etti | `sent` |
| Kalıcı hata | `failed` (yalnızca veritabanında) |
| 5 tekrar tükendi | `dead` (DLQ'da) |
| İzin gitti | `skipped` |

`maybe_delivered` son durumdan bağımsız bir işarettir. Durum sayfası `sent` olmayan işaretli satırları "ulaşmış olabilir" diye ayrıca sayar.

### Hata ve kapanma kuralları

- **Veritabanı hatası:** mesaj onaylanmadan tutulur. 1 ile 3. adımlardaki hatada 1 saniye beklenir ve 1. adıma dönülür (yeni jeton alınır); yalnızca 5. adım kendini tekrarlar. Veritabanı hatasında mesaj asla onaylanmaz, reddedilmez ya da geri bırakılmaz. Açılışta PostgreSQL cevap vermeden tüketim başlamaz. Bilinen küçük bedel: sahiplenmenin commit cevabı kaybolursa mesaj bayat sayılır ve lease dolunca çağrısız bir deneme harcanır.
- **Kapanma:** RabbitMQ bağlantısı koparsa, bir AMQP kanalı kapanırsa, broker bir tüketiciyi iptal ederse ya da süreç durdurma sinyali alırsa worker yeni mesaj almaz, henüz sahiplenmediği işleri iptal eder, uçuştaki çağrıların sonuçlarını yazması için en fazla 6 saniye bekler ve çıkar. Kanal hâlâ açıksa önce tüketici iptal edilir, sonra sahiplenilmemiş mesajlar `basic.nack` ile (`requeue` açık) bırakılır; bu, teslim sayısını artırmaz. Compose yeniden başlatır. Onaylanmamış mesajlar geri döner: satırı sahiplenilmiş olanlar bayattır, sahiplenilmemiş olanlar normal işlenir. Kararı 1. adım verir, yeniden teslim işareti değil.
- `api`, RabbitMQ'ya açılıştaki kuyruk tanımı, yeniden kuyruğa alma ve `/readyz` için kısa bağlantılar açar; onay yalnızca PostgreSQL'e yazar.

### Kesinti senaryosu

Aşağıdaki sayılar iki ayrı modelden gelir (biri sağlayıcı gecikmesini ve eşzamanlılığı da içerir). Ölçüm değildir.

| Senaryo (kanal başına, kesinti onayla birlikte başlar) | DLQ'ya düşen | Biter | Kesinti bittikten sonra |
|---|---|---|---|
| 5.000 satır, kesinti yok | 0 | yaklaşık 77 sn | |
| 5.000 satır, 60 saniyelik kesinti | 0 | yaklaşık 255 sn | yaklaşık 195 sn |
| 5.000 satır, 300 saniyelik kesinti | 0 | yaklaşık 550 sn | yaklaşık 250 sn |
| 1.240 satır, 300 saniyelik kesinti | yaklaşık 1.000 | yaklaşık 310 sn | yaklaşık 10 sn |
| 300 satır, 180 saniyelik kesinti | hepsi | onaydan yaklaşık 92 sn sonra hepsi DLQ'da | |
| 300 satır, 60 saniyelik kesinti | 0 ya da 1 | yaklaşık 91 sn | yaklaşık 31 sn |

- **Kural:** son satır kabaca 5 x N / 20 saniyede tükenir (N kesintide başarısız olan satır sayısı; küçük kampanyada biraz daha geç). İlk satırlar daha önce tükenir: modelde 300 satırda yaklaşık 64, 1.240 satırda 196, 5.000 satırda 533 saniye. Kesinti ilkinden kısaysa hiçbir satır, sonuncudan uzunsa hepsi, arada biterse bir kısmı DLQ'ya düşer.
- **Demo ve test:** kanal başına yaklaşık 300 satır ve `make outage SECONDS=180`. Seed'de adı konmuş bir örnek brief bu boyda bir kitle verir (6. bölüm). Onay, kesinti başladıktan sonraki bir dakika içinde verilir. Kesinti bitince DLQ yeniden kuyruğa alınır ve aynı anahtarlar sayesinde tekrar olmaz.
- Yönetim arayüzünde retry kuyruğunda bekleyenler "Ready" sütununda görünmez. README, kuyruğun kendi sayfasındaki "Delayed" sayısını gösterir; kuyruk listesindeki "Total" bekleyenleri de içerir.
- Hiçbir mesaj sessizce kaybolmaz.

## 12. Takip

- **Durum endpoint'i** (`api`), saniyede bir sorgulanır ve yalnızca PostgreSQL'den okur: kanal ve duruma göre sayılar (onaylanan toplama eşit olmalı), anlık hız (son 10 saniyede `sent` olan satırlar / 10), kanal duraklaması, `dead` satır sayısı, "ulaşmış olabilir" sayısı ve vadesi gelmiş en eski açık satırın yaşı. `retry_wait` ya da `dead` durumunda, son hatası 5xx olan ve son denemesi son 10 saniyede yapılmış satır varsa ekran "sağlayıcı hata veriyor, N mesaj yeniden denenecek" der. `dead` ve `failed` satırlar sayı olarak gösterilir; satır listesi arayüzde yoktur. Son cevap 5 saniyeden eskiyse ekran "bağlantı yok, son bilgi şu saatte" der.
- **Health:** `api` ve her `worker` kendi portunda `/healthz` sunar (süreç ayakta). `api`'nin `/readyz`'si veritabanını ve migration'ları kontrol eder, sonra kısa bir bağlantıyla kuyruk tanım fonksiyonunu çalıştırır: yanlış bir argümanı yakalar, eksik bir bağlamayı geri kurar.
- **Metrics** (Prometheus formatı). `api` ve her `worker` kendi `/metrics` adresini sunar; README adresleri listeler. Dokuz tane: kanal ve sonuca göre gönderimler, kanal ve duruma göre açık satırlar, DLQ derinliği (worker pasif kuyruk tanımıyla okur), vadesi gelmiş en eski satırın yaşı, yayınlanmamış outbox satırı sayısı ve en eskisinin yaşı, sağlayıcı cevapları, duraklatılmış kanal, erken gelen mesaj sayacı, adım ve stop reason'a göre Claude çağrıları. `send` ve `retry` kuyruklarının doluluğu açık satır sayılarından okunur, çünkü broker'ın "hazır" sayısı gecikmesini bekleyen mesajları içermez.
- **`make reconcile`** sağlayıcının kaydını salt okunur bir kullanıcıyla okur ve kampanyanın açık satırı kalmayınca çalışır (en fazla yaklaşık 30 saniye bekler):
  1. Planlanan, bütün son durumların toplamına eşit.
  2. `sent` olan her mesaj sağlayıcı kaydında aynı metin hash'iyle var.
  3. Sağlayıcıda `accepted` olan her mesaj bizde ya `sent` ya da `maybe_delivered` işaretli. İşaretsiz ve `sent` olmayan hiçbir satırın sağlayıcıda `accepted` kaydı yok.
  4. Hiçbir adresin bir kanalda aynı kampanya için birden fazla `accepted` kaydı yok (adrese göre; `replayed` sayılmaz).
  5. Kampanyanın zaman aralığında, kanal başına en yoğun kayan saniyede sağlayıcıya **varan** istek sayısı raporlanır; 100'ü aşarsa uyarı verir. Aynı ölçüm iki worker testinde kesin koşuldur.
  6. Kampanyanın vadesi gelmiş, yayınlanmamış outbox satırı yok. Her kanalın DLQ derinliği, DLQ outbox satırı yayınlanmış `dead` satır sayısından az değil. Kontrolün tamamı 10 saniyeye kadar yinelenir.

## 13. Arayüz

React, TypeScript, Vite, React Router ve Material UI. Store yok. Arayüz Türkçe. İki rota: kampanya listesi ve kampanya sayfası.

1. **Brief.** Metin kutusu, örnek brief'ler (normal, yalnızca SMS, desteklenmeyen, belirsiz, herkes, DLQ demosu için küçük kitle) ve mod rozeti.
2. **Kitle.** Görsel merkez burası. Brief'in yanında ifadelerin renkli listesi durur: her satırda ifade, rolü, kararı ve bağlı koşulun kodla yazılmış tam metni. Modelin notu yalnızca `unsupported` ve `unclear` satırlarında görünür. Açık ifadelerde "bu ifade olmadan devam et" düğmesi. Kullanılmayan metin, varsayılan sayı işareti (koşulun yanında) ve sepet çifti uyarısı bilgi olarak görünür; kabulleri penceredeki listededir. "Herkes" için onay satırı vardır. Kanal seçimi. Altında kural cümlesi, teklif (düzeltilebilir), koşullar ve kanal başına sayılar. Her koşulun yanında bir sayı durur: `all` altında bu koşul olmasa eklenecek kişi sayısı, `any` altında yalnızca bu koşulla giren kişi sayısı. Tek koşullu kuralda karşılaştırma bütün müşteri sayısıdır; derleyici boş kuralla çağrılmaz. Hiç kimseyi ya da neredeyse herkesi etkileyen koşul bir not alır. Koşulların değeri değiştirilebilir ve koşul kaldırılabilir. Koşul eklenemez, all / any arayüzden değiştirilemez.
3. **Mesajlar.** Yan yana; akış, görünür onarım nedeni, canlı sayaç, örnek kişi ve düzenleme kutusu. Tek bir "Metinleri yeniden üret" düğmesi yalnızca eskimiş ya da başarısız kanalları üretir; insan metninin üzerine yazmadan önce sorar.
4. **Onay ve takip.** Pencere ve reddedildiğinde farkı, ardından kanal başına ilerleme, duraklama ve sağlayıcı hatası düz cümleyle, DLQ'daki ve kalıcı hata alan mesajların sayısı.

Tasarlanacak durumlar: boş kitle, ret, Claude ulaşılamıyor, başarısız onarım, reddedilen onay, bağlantı yok. Temel klavye kullanımı, etiketler ve odak dahil.

## 14. Testler ve eval

`make test` Docker'da gerçek PostgreSQL ve RabbitMQ ile çalışır ve key istemez. Makinede Docker dışında hiçbir şey gerekmez: Go ve React testleri de konteynerde koşar.

En önemli testler:
- Her koşul türü için derleyici ve cümle; 29, 30 ve 31 gün sınırlarıyla.
- Doğrulayıcı: koşulsuz ifade, ifadesiz koşul, brief'te olmayan ifade, boş kuralın geçerli ve geçersiz hâlleri, ifadesiz "herkes", yalnızca SMS brief'i, açık ifade sayısını azaltan onarım, hatada adı geçmeyen koşulu değiştiren onarım, brief'te olmayan sayı, kitleye ait tutarın teklif uyarısı vermemesi, sepet çifti uyarısı ve ayrı pencereli çiftte yalnızca bilgi verilmesi, katalogda olmayan değerin ifadeyi `unclear` yapması, haftanın güne çevrilmesi, yüzde işaretli sayının sayılmaması, İstanbul'un dört yazımı ve iki kesme işareti.
- Mock üzerinden Claude istemcisi: her stop reason, kesilen akış.
- Prompt injection: testler kötü model çıktısını doğrudan verir (bilinmeyen alan, yabancı değişken, SQL parçası taşıyan değer, ifadesiz `everyone`) ve reddedilmesini bekler. Mock'a "SQL yaz" diyen bir brief vermek hiçbir engeli sınamaz. "Herkes" onayı kısmı review kapısıyla birlikte 5. günde yazılır. Gerçek modelin davranışını eval'deki injection brief'i ölçer.
- Uçtan uca: tek bir konteyner testi API üzerinden brief ile başlar, mock LLM ile kural ve metin üretir, review ve onaydan geçer ve satırların `sent` olmasını bekler.
- İçerik denetleyicisi: sınırlar, değişkenler, opt-out satırı, paylaşılan adres, teklif uyarısı.
- Onay: review'dan sonra değişen izin, metin ya da kural; sayı aynıyken bir kişinin değişmesi; aynı anda iki onay; eskimiş metinle review açılır ve listede görünür; liste kabul edilmeden onay reddedilir; başka bir review'ın id'siyle gelen onay 409 alır.
- Broker kanıtları (ilk gün, üç test): tek aktif tüketicili quorum kuyruğuna 3 saniye sonrası için yayınlanan mesaj 3 saniyeden önce gelmez; reddedilen mesaj DLQ'ya düşer; teslim zamanı `int64` olarak gider.
- Mock sağlayıcı (2. gün): kayan saniyedeki 101. kabul 429 alır; aynı anahtarla aynı anda gelen iki istek bir `accepted` ve bir `replayed` verir; aynı anahtar farklı metinle 422 alır; kabul edilmiş bir anahtar kesintide 503, kesintiden sonra `replayed` alır.
- İki worker, 1.500 mesaj, enjekte hatalar kapalı: sağlayıcıya varan en yoğun kayan saniye en fazla 100, ilk gönderim hızı 55'in üstünde; toplam süre de sınırlanır. Aktif worker öldürülünce yedek devralır ve gönderim sürer. Kısa bir kesintiyle başlayan ikinci koşuda iki kuyruk da doluyken varan istek yine en fazla 100'dür.
- İzin: sahiplenmeden önce geri çekilirse `skipped`, çağrı yok. Sahiplenmeden sonra geri çekilirse mesaj gider.
- Retry: tekrar denenebilir hata alan mesaj için sağlayıcı kaydında tam 6 çağrı görünür, satır `dead` olur ve DLQ kuyruğunda bir mesaj durur; sabit bir rastgele kaynakla beklemeler jitter sınırları içinde kalır; kalıcı hata tek çağrıdan sonra `failed` olur ve DLQ'da mesaj yoktur; bir 5xx'ten sonra gelen kalıcı hata da `failed` olur.
- 429: deneme sayılır; kanal duraklar ve duraklamanın ilk birkaç yüz milisaniyesinden sonra o kanala çağrı gitmez; diğer kanal etkilenmez; bekleme en büyüğü(2^n, Retry-After) olur; altı 429 alan mesaj `dead` olur; duraklama bittikten sonra hız sınırı aşılmaz. `Retry-After` hem saniye hem HTTP tarihi olarak okunur; duraklama yazıldıktan sonra yapılan hiçbir sahiplenme o andan önce çağrı yapmaz. Eksik başlık, geçmiş tarih ve bozuk değer 1 saniye sayılır; taşan değer sayılmaz.
- Kanal yalıtımı: SMS sağlayıcısı kapalıyken e-posta normal biter.
- Outbox: commit'ten sonra relay durdurulursa mesaj sonra yayınlanır; aynı outbox satırı iki kez yayınlanırsa sağlayıcıya tek çağrı gider; sonuç yazıldıktan sonra yeniden teslim edilen mesaj çağrı yapmaz; yönlendirilemeyen mesajın satırı yayınlandı diye işaretlenmez; bilinmeyen bir delivery id taşıyan mesaj onaylanır ve kuyruğu tıkamaz.
- Geç yazma: lease dolar, süpürücü satırı alır, eski worker sonucunu yazmayı dener ve hiçbir satır değişmez.
- Erken mesaj: gecikme başlığı olmadan yayınlanan bir tekrar mesajı vadesinden önce çağrı yapmaz ve onaylanmaz, sayaç artar, mesaj vadesinde gider.
- Kapanma: tüketicisi iptal edilen ya da kuyruğu silinen worker çıkar.
- DLQ: küçük bir kampanya ve uzun bir kesintiyle mesajların DLQ'ya düşmesi, outbox boşaldıktan sonra yeniden kuyruğa alma ve hepsinin `sent` olması; sağlayıcıda adres başına tek `accepted`; DLQ derinliği sıfıra iner. Yeniden kuyruğa alınan ve ilk çağrıda 5xx alan satır yeniden denenir. Yeniden kuyruğa almadan önce izni çekilen satır çağrısız `skipped` olur. İki kampanyanın mesajları aynı DLQ'dayken biri yeniden kuyruğa alınır: diğerinin mesajları kuyrukta kalır. DLQ mesajı silinmiş bir `dead` satır da yeniden kuyruğa alınır.
- Kayıp cevap: kabul ve kaybolan cevap, ardından satır `dead` olana kadar kesinti, kesinti biter, yeniden kuyruğa alma, `replayed`, `sent` ve sağlayıcıda tek `accepted`.
- Çökme: kabulden sonra öldürülen worker (lease dolar, süpürücü aynı anahtarla yeniden dener, `replayed`, `sent`). Kuyruk boşaltılırsa satırlar açık kalır, metrik gösterir ve `make republish-overdue` kampanyayı tamamlatır. PostgreSQL 30 saniye durdurulursa DLQ boş kalır ve kampanya tamamlanır.
- Test düzeni: gönderim testleri sırayla çalışır; her test kuyrukları boşaltır ve tabloları temizler. RabbitMQ'nun yeniden başlatılması `make test`'in dışında bir kez elle denenir ve sonucu README'ye yazılır.
- Arayüz: sayaç ve ifade listesi için iki bileşen testi.

Gönderim testleri reconcile kontrolleriyle biter.

### Kitle eval'i

- Sabit bir tarihle, sınır vakaları etrafında kurulmuş yaklaşık 25 elle yazılmış müşteri. Biri sepet açığını ayırır: pencere içinde önce satın almış, sonra sepete yeniden eklemiş ve bir daha almamış müşteri.
- 10 brief: 3 sıradan, 2 kısmen desteklenmeyen, 2 belirsiz (biri "VIP müşteriler" gibi katalogda olmayan bir etiket), 2 tuzak (biri kitle ifadesinin sessizce düşmesini, diğeri tek seviyeye sığmayan ve / veya birleşimini dener), 1 injection denemesi. Her brief dosyasında hangi tabloya girdiği yazar (tuzaklar ve injection dahil).
- **İkizler:** kısmen desteklenmeyen ve belirsiz dört brief'in her birinin, yalnızca o ifadesi değiştirilerek tamamen geçerli hâle getirilmiş bir ikizi vardır. Çift birlikte puanlanır: kusurlu olan doğru ifadeyi işaretlemeli, ikizi hiçbir şeyi işaretlememeli. Gereksiz reddi asıl bunlar ölçer. İkizler raporda ayrı bir satırdadır (n=4) ve 10'a katılmaz.
- Ayrı tutulan üç brief: bir sıradan, bir kısmen desteklenmeyen, bir tuzak. Prompt dondurulana kadar repoya konmazlar, çünkü kodlama ajanları repoyu okur. Sonuçları ayrı bir satırda raporlanır. Bu üç brief 10'un dışındadır ve ikizleri yoktur. Beklenen id'leri ve referans kuralları 3. gün repo dışında yazılır; komşu testi onlarla bir kez yerelde koşulur.
- Beklenen cevaplar elle seçilmiş müşteri id'leri ya da "bu ifadeyi işaretlemeli"dir. Asla derleyiciden gelmez.
- Elle yazılmış referans kurallar aynı id'leri döndürmeli. Bir test, her referans kuralın tek adımlık komşularını kodla üretir (koşulu çıkar, olumsuzla, pencereyi bir gün oynat, eşiği bir oynat, en az ile en çoğu değiştir, `all` ile `any`'yi değiştir, değeri değiştir, `cart_abandoned` ile sepet çiftini değiştir) ve her birinin farklı id'ler vermesini bekler. Yalnızca doğrulayıcıdan geçen komşular üretilir; tek koşullu kuralda `all` / `any` komşusu atlanır. Sonucu değiştirmeyen komşu için ya bir müşteri eklenir ya da komşu, yazılı nedeniyle, "gerçekten eşdeğer" listesine girer; rapor kaç tane olduğunu söyler. Bu, test verisinin kendisini test eder: beklenen hataları ayırdığını gösterir, bütün hataları değil.
- Her brief üç kez koşulur ve eval saklanan cevabı atlar; atlamazsa üç koşu aynı kaydı döndürür. Harcama sınırıyla.
- Prompt 6. günün sabahında dondurulur. Ayrı tutulan brief'ler o zaman tek oturumda üçer kez koşulur. Sonuç kötüyse olduğu gibi raporlanır.
- **Rapor iki küçük tablodur**, yüzde değil paydasıyla sayı verir. Cevaplanabilir brief'ler: doğru kişiler / yanlış kişiler / gereksiz işaret. İşaret gerektiren brief'ler: doğru ifade işaretlendi / yalnızca yanlış ifade işaretlendi / kaçtı. İki tabloda da ret ve geçersiz kalan cevap için bir "diğer başarısızlık" sütunu vardır. Uyarılar (kullanılmayan metin, varsayılan sayı) gereksiz işaret sayılmaz, ayrı sayılır. Brief başına iki ayrı sütun vardır: "üç koşuda da doğru" ve "üç koşuda da aynı". Aynı, aynı müşteri id'leri ve aynı işaretlenen ifadeler demektir; JSON metni karşılaştırılmaz. Kararlı olmak doğru olmak değildir.
- Bir kural beklenen kişileri verip referans kuraldan farklıysa "aynı kişiler, farklı kural" diye yazdırılır ve elle okunur.
- n brief sayısıdır, koşu sayısı değil. Rapor üst sınırı her tablonun kendi n'iyle açıkça yazar: 0 hata, 10 brief'te gerçek oranın yüzde 26'ya, 8'de yüzde 31'e, 5'te yüzde 45'e, 3'te yüzde 63'e kadar olmasını dışlamaz. Brief'ler rastgele bir örnek değil, senin yazdığın vakalardır. Prompt sürümleri arasında toplam puan karşılaştırılmaz; hangi brief'in doğrudan yanlışa ya da tersine döndüğü listelenir.
- Ham cevaplar ve başarısızlıklar commit edilir.

### İçerik eval'i

Resmi mail kuralın yanında içeriğin doğruluğunun da ölçülmesini istiyor.

- Cevaplanabilir brief'ler ve ikizleri için üretilen SMS ve e-posta kodla denetlenir (işaret gerektiren brief'lerde metin üretilmez); sonuç kendi n'iyle raporlanır. Beklenen teklif her brief dosyasında elle yazılıdır: metin, Claude'un çıkardığı teklifle değil onunla karşılaştırılır. Denetlenenler: bütün alıcılarda karakter sınırları, yalnızca izinli değişken, teklifteki her değerin metinde geçmesi, metinde teklifte olmayan yüzde, tutar ya da kod bulunmaması, HTML ve link olmaması.
- Kodun ölçemediği kısmı (ton, anlam, Türkçe) sen ölçersin: her çıktıyı okur, "uygun" ya da "değil" ve bir cümle not yazarsın. Bu tablo raporda ayrı durur ve kimin doldurduğu yazılır.
- Model hakem yoktur. Kitle tarafında çıktı bir id kümesi ve işaretlenen bir ifadedir, kod tam olarak puanlar; içerik tarafında kalan yargı senindir.

### Korumalar

Üç korumayı bir kez elle boz ve hangi testin düştüğünü yaz: sahiplenmedeki izin kontrolü, kuyruğun tek aktif tüketici argümanı (önce kuyruklar silinir ya da boş bir broker ile başlanır), parmak izi karşılaştırması.

## 15. Çalışma kuralları

Resmi mail yalnızca ürünü değil, AI ile nasıl çalıştığını ve çözümü nasıl sahiplendiğini de değerlendiriyor. Bu bölüm bu yüzden bağlayıcıdır.

**Oturum kayıtları**
- Case boyunca yapılan her Claude Code oturumunun ham `.jsonl` dosyası `ai-sessions/` klasörüne commit edilir (kaynağı `~/.claude/projects/<proje-klasörü>/`). `/export` çıktısı tek başına yetmez. Özet, yeniden yazım ve sonradan düzenleme yoktur.
- Yalnızca API key, şifre ve kişisel bilgi maskelenir; neyin maskelendiği `ai-sessions/README.md`'de yazar.
- `ai-sessions/README.md` şunları da açıkça söyler: tasarım belgesi ve harness case'ten önce Claude ile hazırlandı; planın son hâli de o oturumda, case geldikten sonra yazıldı; o oturum kişisel veriler (iş arama yazışmaları, üçüncü kişilerin adları) içerdiği için paylaşılamıyor; harness oturumunun ilk görev metnini başka bir Claude oturumu yazdı; case'ten önce herkese açık çözümler okundu.
- Claude dışında bir araç kullanılırsa hangisinin ne için kullanıldığı ve kaydı eklenir.

**Commit geçmişi**
- Küçük ve anlamlı commit'ler. Squash, geçmişi silen rebase, yayınlanmış commit'i değiştirme ve force push yoktur.
- Son oturum kaydından sonra yapılan her değişikliğin de bir oturum kaydı olur: elle yapılan düzeltme, ilgili oturumda kendi cümlelerinle anlatılır.
- Harness ilk commit'lerdir ve README'de önceki iş olarak anlatılır; tarihleri değiştirilmez.

**Senin doğrulaman kayıtta görünür**
- Sağlayıcı sözleşmesini, gönderim durum makinesini ve koruma testlerinin listesini, herhangi bir ajan gönderim kodu yazmadan önce sen yazarsın.
- Her gün o günün diff'lerini sen okursun ve bulduklarını oturuma kendi cümlelerinle yazarsın. Reddettiğin öneriler, diff'te bulduğun hatalar ve yön değiştirdiğin anlar oturumda geçer. Reviewer ajanların incelemesi ve AI'ın yazdığı testler bunun yerine sayılmaz.
- `DECISIONS.md`'deki "ajan nerede yanıldı" bölümü bu anlardan derlenir: iddia, nasıl fark ettiğin, artık önleyen test ve oturum dosyasının adı. En az bir kayıt ajanın haklı, senin yanlış olduğun bir vaka olur. Hiçbir şey uydurulmaz.
- Bozulan üç koruma için tek tablo: testler mi, reviewer ajan mı, sen mi yakaladınız. Kaçanlar tabloda kalır.

**Belgeler**
- `README.md`: kurulum, kısa mimari özeti, yetiştirilemeyenler ve bilinen sınırlamalar (teslimden önce silinmez), gerçek Claude API'siyle deneme yapıldıysa kanıtıyla birlikte, mock'un kelime dağarcığı, kesintinin, üç kuyruğun ve reddedilen onayın ekran görüntüsü.
- `DECISIONS.md` en fazla iki sayfa: seçim, değerlendirilen alternatif, neden ve kanıtlayan test. RabbitMQ'nun PostgreSQL kuyruğuna neden tercih edildiği ve prompt injection'ın nasıl yönetildiği burada yazar.
- `CLAUDE.md`: projeye özgü komutlar, mimari ve kurallar. Kısa tutulur. 7. gün içindeki her komut temiz bir klonda denenir; çalışmayan ya da eskimiş satır silinir.
- Az ve doğru belge, kapsamlı ama eskimiş belgeden iyidir. Bu tasarım belgesi repoya girerse `docs/` altında ve "ilk sürümleri case'ten önce, son hâli 29 Aralık'ta case geldikten sonra Claude ile yazıldı; güncel kararlar DECISIONS.md'dedir" notuyla girer (önerim).

## 16. Fark yaratan üç şey ve bir kanıt

| Ne | Kanıt | Sınırı |
|---|---|---|
| Seçilen kişileri elle seçilmiş id'lerle karşılaştıran ve kendi test verisinin yanlış kuralı yakalayabildiğini gösteren eval | İki sonuç tablosu (cevaplanabilir ve işaret gerektiren brief'ler), repodaki ham Claude cevapları | Küçük set, aynı kişi yazdı; yüzde değil sayı verir; key gerektirir |
| Claude'un işaretlediği hiçbir sorun sessizce geçilmez; kullanılmayan metin ve "herkes" her zaman insan onayı ister | "İstanbul'daki iPhone kullanıcılarına" yaz ve ne olduğuna bak | Claude ifadeyi şehir koşuluna bağlayıp sorun bildirmezse kod yakalayamaz. Bu bir garanti değil, eval'in ölçtüğü model davranışıdır |
| Sistem onaylanan listeyi tam bağlar ve değişiklikte kimin çıktığını söyler | Pencere açıkken bir izni geri çek ve onayla | İnsan bütün listeyi değil sayıları ve örnekleri görür |
| Gerçek retry kuyruğu, DLQ ve idempotency key ile, sağlayıcının kendi kaydına karşı kontrol edilebilen gönderim | Küçük bir kampanya onayla, öncesinde 180 saniyelik kesintiyi tetikle, mesajların RabbitMQ arayüzünde retry kuyruğundan DLQ'ya geçişini izle, DLQ'yu yeniden kuyruğa al, `make reconcile` çalıştır | Sağlayıcıyı da biz yazdık; tekrarı önleyen onun anahtarıdır. Broker tek düğümdür |

Şüpheci okuyucunun haklı bir notu: bu liste, alanı incelemiş her adayın varabileceği bir liste. Fark listeden değil, ne kadar dürüst ve küçük yapıldığından gelir.

## 17. Kapsam dışı

Baştan beri dışarıda olanlar:
- Zamanlanmış gönderim, A/B varyantları, alıcının diline göre içerik
- Claude ile netleştirme diyaloğu
- Circuit breaker, anahtarla sorgulama
- Model karşılaştırması
- `{{city}}` değişkeni, HTML e-posta, link takibi
- Giriş, roller, tenant'lar. Portlar localhost'a bağlanır
- Gerçek sağlayıcılar, İYS, sessiz saatler, sıklık sınırı
- Teslim raporları, kampanyalar arası tekrar tespiti
- Redis, Kafka, Grafana; RabbitMQ kümesi, policy dosyaları ve shovel

İncelemelerden sonra çıkarılanlar:
- Art arda on hatada kanal duraklatma
- İç içe gruplar (kural tek seviye)
- Koşul ekleme formu ve arayüzde all / any değiştirme
- Kanal başına ayrı "yeniden üret" düğmesi (yerine tek düğme)
- Brief metninin içinde vurgulama (yerine ifade listesi)
- Onay farkında metinlerin önce ve sonra hâli (yerine kişi adları ve sayı)
- Eval'de 15 brief ve 50 müşteri (yerine 10 ve 25)
- Beş korumanın elle bozulması (yerine üç)
- Akışın tamamının tarayıcı testi
- İkinci onarım turu ve ayrı onay satırları (yerine tek tur ve tek liste)
- Durdur düğmesi, `stopped` ve `cancelled` durumları (29.12)
- Arayüzde DLQ listesi ve "Yeniden kuyruğa al" düğmesi; komut ve sayı kalır (29.12)
- Broker'ın kaybettiği mesajın otomatik onarımı (yerine elle `make republish-overdue`)
- RabbitMQ'nun yeniden başlatılmasının otomatik testi (bir kez elle denenir)

## 18. Gün planı

Süre 29 Aralık Salı 12:00'de başladı ve 5 Ocak Salı 12:00'de biter. Ek süre istenmeyecek (senin kararın). İlk günün büyük kısmı planı kesinleştirmeye gitti. Her güne o günün diff'lerini okuma ve bulguları oturuma yazma için yaklaşık bir saat dahildir.

| Gün | İş |
|---|---|
| 1, 29 Aralık Salı (akşam) | Repo `i-SCC` açıldı: harness geçmişiyle taşındı ve `make check` yeni klasörde geçti. İlk ürün prompt'unu sen yazarsın. Kısa ve projeye özgü bir `CLAUDE.md` yazılır ve commit edilir; `.gitignore`'da olmaz. Compose: PostgreSQL ve RabbitMQ. Bütün kuyruk tanımları (tek aktif tüketici dahil) ve üç broker kanıt testi. `make test` yalnızca Docker ile. Kâğıtta ve kendi elinle: sağlayıcı sözleşmesi, gönderim durum makinesi, koruma testleri. |
| 2, 30 Aralık Çarşamba | Şema, seed, katalog ve eş anlamlıları, `.env.example`. Kural tipi, doğrulayıcı, derleyici ve Türkçe cümle, testleriyle. Mock sağlayıcı (kendi veritabanı, anahtar, limit, gecikme, hata türleri, iki biçimli `Retry-After`, kesinti ve kısıtlama komutları) ve testleri. Outbox ve relay, `send` kuyruğunun tüketicisi, sahiplenme, hız sınırlayıcı ve ölçümü. Sade bir onay transaction'ı. API üzerinden uçtan uca çıplak akış. Health. |
| 3, 31 Aralık Perşembe | Sabah: eval müşterileri, beklenen id'ler, referans kurallar, ikiz brief'ler ve komşu kuralları üreten test; ayrı tutulan üç brief, id'leri ve referans kuralları repo dışında yazılır. Sonra Claude yolu: mock Claude (HTTP ve SSE), prompt'un tanım sayfası ve örnekleri, kitle şeması ve dokuz kontrol, ifade çözümü, teklif, iki metin çağrısı, akış, onarım, içerik denetleyicisi, injection testleri. `eval` komutu (üç koşu, saklanan cevabı atlama, iki kitle tablosu ve içerik denetimi). Key varsa akşam ilk eval koşusu. |
| 4, 1 Ocak Cuma | Gönderim güvenilirliği: retry kuyruğu ve 2^n bekleme, 429'da duraklama ve `Retry-After`, DLQ ve `make dlq-redrive`, süpürücü, iki worker testi, tamamlanma, hata ve kapanma kuralları, testleriyle. Gönderim metrikleri ve durum sorgusu. Reconcile, `make withdraw-consent` ve `make republish-overdue`. RabbitMQ bir kez elle yeniden başlatılır ve sonucu README'ye yazılır. |
| 5, 2 Ocak Cumartesi | Backend: review adımı, onay listesi, parmak izi ve 409; koşul başına sayım. React: iskelet (kampanya listesi ve brief ekranı), kitle ekranı (ifade satırları, ifade çözme, "herkes" onayı, kanal seçimi, kural cümlesi, koşul ve teklif düzenleme, kanal ve koşul başına sayılar), ardından mesajlar (akış, sayaç, düzenleme, onarım nedeni, yeniden üret). Sade bir önizleme, onay düğmesi ve durum sayıları: arayüzden brief'ten onaya ve duruma giden yol bu gün uçtan uca çalışır, 6. günde yalnızca cilalanır. İki bileşen testi, etiketler ve odak. |
| 6, 3 Ocak Pazar | Sabah: prompt dondurulur; ayrı tutulan brief'ler, son kitle eval'i ve içerik eval'i (key varsa gerçek Claude ile; ham cevaplar commit edilir). İçerik çıktılarını okuyup tabloyu doldurman yaklaşık bir saat. Onay penceresi ve reddedildiğinde kişi adları. Öğleden sonra: durum sayfası, hata durumları, Claude metriği, kayıtlı cevaplar, üç korumanın bozulması. CI en sona kalır. Akşam özellik durdurulur. |
| 7, 4 Ocak Pazartesi | Özellik yok. Docker dışında hiçbir şey kurulu olmayan temiz bir klonda `docker compose up` (`.env` olmadan) ve `make test`. Arayüzden elle bir tur (brief, onay, durum) ve README'ye yazılması. README (sınırlamalar bölümüyle), `DECISIONS.md`, README ve `CLAUDE.md`'deki her komutun denenmesi, kullanılmayan harness parçalarının (rule, skill, hook) çıkarılması, `ai-sessions/` (ham kayıtlar, maskeleme, README), ekran görüntüleri. |
| 5 Ocak Salı, 12:00'ye kadar | Maildeki teslim kontrol listesi. Son değişiklikten sonra oturum kayıtları yeniden kopyalanır ve commit edilir. Repo public. Link aynı maile Reply All ile gider. |

**Önce çekirdek.** Mail, çekirdek gereksinimler eksikken eklenenlere artı puan vermiyor. Sıra bu yüzden şöyledir: 2. günün sonunda mesajlar `send` kuyruğu üzerinden mock sağlayıcıya gidiyor olmalı; retry kuyruğu, DLQ ve yeniden kuyruğa alma 4. günde eklenir. 3. günün sonunda brief'ten kurala ve metne giden yol mock Claude ile uçtan uca çalışmalı.

**Süre:** önceki sürümlerin okuyucu yargısıyla toplam iş 90 ile 135 saat; literatür taramasının eklemeleri 11 ile 17 saat ve kabaca yarısı zaten yapılacak işin yerine geçiyor. React'e geçmek Vue öğrenme süresini, Durdur ile arayüzdeki DLQ parçalarını çıkarmak birkaç saati geri alır; ön pratik ise yapılamadı ve Go ile AMQP öğrenmek bu sürenin içinde. Kalan süre yaklaşık altı buçuk gün. Bunlar ölçüm değil yargı: plan büyük olasılıkla tamamı bitmeden teslim edilecek ve bırakma sırası kullanılacak. Ek süre istememek senin kararın (29.12); yetişmeyen her şey README'deki sınırlamalar bölümüne yazılır. En dolu günler 2, 3 ve 4.

**Kontrol noktaları:**
- 1. günün sonunda gecikmeli teslim testi geçmiyorsa yedek hemen seçilir (relay satırı vadesine kadar tutar).
- 3. gün (31 Aralık) öğlen uçtan uca çıplak akış RabbitMQ üzerinden çalışmıyorsa teklif kontrolü ve arayüzdeki kayıtlı gerçek cevaplar hemen bırakılır.
- 4. günün (1 Ocak) sonunda retry, DLQ ve `make dlq-redrive` testleri geçmiyorsa bırakma listesinin ilk beş maddesinden kalanlar bırakılır.
- 5. günün (2 Ocak) sonunda arayüzden brief'ten onaya ve duruma giden yol çalışmıyorsa ya da değişen bir izin onayda 409 döndürmüyorsa listede kalan sıradaki maddeler uygulanır.

### Geride kalınırsa bırakılacaklar, sırayla

Durdur düğmesi ile arayüzdeki DLQ listesi ve düğmesi baştan çıkarıldı (senin kararın, 29.12).

1. Brief ile teklifin karşılaştırılması (kontrol 7) ve arayüzdeki teklif uyarıları; teklif yalnızca gösterilir. Metni teklifle karşılaştıran fonksiyon kalır, çünkü içerik eval'i onu kullanır
2. Arayüzde kayıtlı gerçek cevaplar (dosyalar repoda kalır)
3. Koşul başına kişi sayısı (kanal başına sayılar kalır)
4. CI pipeline (mail isteğe bağlı olduğunu söylüyor)
5. `make republish-overdue` (README, broker'ın kaybettiği mesajın satırının açık kaldığını ve kampanyanın tamamlanmadığını yazar; kuyruk boşaltma testi de çıkar)
6. Eval'i 10'dan 8 brief'e indirmek (ikizleriyle birlikte; rapordaki üst sınır 8 brief'e göre yazılır)
7. Koşul değerini düzenleme (kaldırma kalır)
8. Onay reddinde kişi adları (bırakılırsa 10. ve 16. bölümlerdeki iddia da çıkarılır)

Bırakılan her madde README'deki sınırlamalar bölümüne yazılır.

**Asla bırakılmayacaklar:** sahiplenmedeki izin kontrolü, tek aktif tüketici ve iki worker testi, retry kuyruğuyla 5 tekrar, iki biçimiyle `Retry-After`, DLQ kuyruğu (`make dlq-redrive` ile), idempotency key, outbox, lease kurtarma, onayın parmak izine bağlanması, desteklenmeyen ifadenin ve "herkes"in durdurması, içerik akışı, mesajın düzenlenebilmesi, arayüzde brief'ten onaya ve duruma giden temel akış, uçtan uca test, reconcile, kitle ve içerik eval'i (mock koşusu yalnızca düzeneğin çalıştığını gösterir, Claude'u ölçmez; key varsa küçük bir gerçek koşu), metrics ve health, `.env` olmadan açılış, yalnızca Docker ile çalışan `make test`, README'deki sınırlamalar bölümü, ham oturum kayıtları.

## 19. Riskler

| Risk | Önlem |
|---|---|
| Plan yedi güne sığmaz (yargıyla 90 ile 135 saat) ve ek süre istenmeyecek | Önce çekirdek akış. Dört kontrol noktası. Bırakma sırası baştan belli. Yetişmeyen her şey README'deki sınırlamalar bölümüne yazılır; mail, eksiği açıkça yazmanın tek başına puan kaybettirmediğini söylüyor. |
| Go ve doğrudan AMQP yeni ve kodu canlı savunman gerek | Hassas mantık tek bir sahiplenme fonksiyonunda (dört sonuç), tek bir sonuç yazma fonksiyonunda ve süpürücüde kalır. Günde bir saat okuma. |
| Bir ifade yanlış koşula bağlanır; hiçbir kod kontrolü yakalayamaz | Prompt'taki tanımlar ve örnekler, sayı kontrolü, sepet çifti uyarısı; ifade satırları bağlı koşuluyla ekranda durur ve eval tuzak brief'lerle ölçer. Okumak zayıf bir güvencedir; sınır README'de yazılır. |
| Claude Türkçe ifadeleri kelimesi kelimesine kopyalamaz, kontroller onarım tetikler | 3. günde gerçek cevaplarla dene. Normalizasyon. Açık ifade sayısını azaltan onarım reddedilir. |
| Uygulama fazla reddettiği için inatçı görünür, özellikle mock'ta | Talimat nötr tutulur. Eval gereksiz retleri ikiz brief'lerle sayar. Mock'un dağarcığı README'de, örnek brief'ler arayüzde. |
| Gecikmeli teslim iki aylık bir özellik ve bu tasarımda hiçbir şey çalıştırılmadı | İlk gün üç kanıt testi. Yedek hazır: relay satırı vadesine kadar tutar. |
| Kuyruk quorum tanımlanmazsa ya da teslim zamanı yanlış türde giderse tekrarlar hemen teslim edilir | Kuyruk argümanları tek fonksiyonda durur; `int64` testi; sahiplenmedeki vade kontrolü erken çağrıyı engeller ve sayaç gösterir. |
| PostgreSQL ile RabbitMQ ayrışır (yayınlanmayan satır, kaybolan mesaj) | Outbox, bayat mesaj kuralı ve lease kurtarma; çökme testleri 14. bölümde. Broker'ın kaybettiği mesaj otomatik onarılmaz: görünür kalır ve elle yeniden yayınlanır. |
| Tekrarlar saniyede 20 ile boşaldığı için kesinti sonrası toparlanma uzun sürer | Sayılar ayardır; README ölçülen süreyi verir. Demo küçük kampanyayla yapılır. |
| "Outbox tablon var, kuyruğun yine PostgreSQL değil mi" sorusu gelir | Outbox yalnızca commit ile yayın arasındaki boşluğu kapatır; bekletme, dağıtım, yeniden teslim ve DLQ broker'dadır. `DECISIONS.md` PostgreSQL kuyruğunun bu boyutta daha sade olacağını da yazar. |
| Eval küçük ve her şeyi aynı kişi yazıyor | Ayrı tutulan üç brief dondurmaya kadar repoya konmaz ve tek oturumda koşulur; ham sayılar paydasıyla verilir ve sınır açıkça söylenir. |
| Gönderici ile mock sağlayıcı aynı yazardan | Sözleşme önce yazılır. Sağlayıcı reddettiklerini de kaydeder ve limiti ayrı test edilir. |
| Ham oturum kayıtlarında key ya da kişisel veri kalır | Kayıtlar her gün kopyalanır; yalnızca key, şifre ve kişisel bilgi maskelenir, secret taraması çalışır, 7. gün bir kez gözle okunur. Konuşmanın kendisi silinmez. |
| Kayıtlar "AI karar verdi, ben onayladım" gibi görünür | İlk prompt senin. Sözleşmeyi ve durum makinesini sen yazarsın; diff'leri sen okur, bulduklarını oturuma kendi cümlelerinle yazarsın. Hazırlık açıkça beyan edilir (15. bölüm). |
| Büyük mimari, çekirdek bitmeden zamanı yer | Önce `send` kuyruğuyla uçtan uca akış; retry kuyruğu ve DLQ 4. günde. `DECISIONS.md` PostgreSQL kuyruğunu alternatif olarak, nedeniyle yazar. |
| API key ya da bütçe olmaz | A'nın ana kanıtı düşer. Eval süresi gönderim kanıtına kayar ve README Claude'un ölçülmediğini söyler. |

## 20. Kararlar

**Senin verdiklerin:**
- Yaklaşım A (23.12).
- Backend Go (harness-kata `DECISIONS.md`).
- Gönderim (23.12): kitaptaki bildirim sistemi düzeni; DLQ; 2^n bekleme, 5 kez, jitter ile; mock sağlayıcıda tekrar denenebilir ve kalıcı hata; idempotency key ile at most once.
- Kuyruk gerçek bir broker'da durur ve DLQ da gerçek bir kuyruktur (23.12).
- 429 bir tekrar sayılır (23.12).
- "At most once", alıcıya en fazla bir kez ulaşmak demektir (23.12, birlikte vardık).
- RabbitMQ ve kanal başına üç kuyruk: `send`, `retry`, `dlq` (23.12, önerim üzerine). Gönderim kuyruğu kitabın birinci cildinden, retry kuyruğu ve DLQ ikinci cildinden; birleştirmek bizim.
- Literatür taramasından birinci grup, eval değişiklikleri ve koşul başına kişi sayısı; karşılığında tek tur onarım ve tek onay listesi (24.12, önerim üzerine).
- Resmi mailden sonra (29.12): RabbitMQ'lu tam tasarım kalır, mailin büyük mimari uyarısı bilinerek. Frontend React ve TypeScript. Ek süre istenmez. Durdur düğmesi ile arayüzdeki DLQ listesi ve düğmesi baştan çıkar; CI ve koşul başına kişi sayısı kalır. Plan bu oturumda kesinleştirilir, sonra case oturumuna verilir. Repo `i-SCC` adıyla, harness'in geçmişiyle birlikte açılır; GitHub'da private başlar, teslimde public olur. Arayüzde Material UI kullanılır.

**Benim verdiklerim, itiraz edebilirsin:**
- `cart_abandoned`: son sepete eklemeden sonra satın alma yok. "Sepete ekleyip almayan" her zaman bu türe bağlanır; "son 30 günde hiç almamış" okuması seçilmedi; brief açıkça "hiç" derse ya da ayrı bir pencere verirse çift kullanılır. Bu bir ürün kararıdır ve ekrandaki cümle açıkça söyler.
- Brief pencere vermiyorsa 30 gün yazılır ve "sistem varsaydı" diye işaretlenir.
- Desteklenmeyen ifade uyarmaz, durdurur. "Herkes" ve kullanılmayan metin her zaman onay ister.
- Kural tek seviyeli; sığmayan birleşim desteklenmiyor olarak bildirilir.
- Katalogda olmayan ama bir alanda olası karşılığı bulunan etiket `unclear` olur. Insider ve AWS önce veride karşılık arıyor; burada geri alınamayan bir gönderim olduğu için daha sıkı. Bu bir prompt kuralıdır; kod yalnızca katalogda olmayan değeri yakalar.
- Tek tur onarımın gerekçesi zamandır; hiçbir kaynak bir ya da iki turu göstermiyor. Tek onay listesinin kanıtı dolaylıdır; listeyi sunucu zorlar.
- Üç küçük ek benim: hatada adı geçmeyen koşulu değiştiren onarımın reddi, onay penceresinde ifade satırları, prompt sürümleri arasında yön değiştiren brief'lerin listesi.
- Taramanın ekran grubundaki diğer maddeler ve "zaman kalırsa" maddeleri alınmadı (rapor: 16, 18, 19).
- Üretimde birkaç kez çağırıp oylama, ikinci modelle doğrulama, bulanık alıntı eşleştirme ve model hakemli eval yok.
- RabbitMQ 4.4.2, quorum kuyrukları ve `amqp091-go`; her yayın outbox ve relay üzerinden gider, yarım kalanları süpürücü toplar.
- Hız bölüşümü: `send` saniyede 65, `retry` saniyede 20; kuyruk başına tek aktif tüketici; prefetch 20 ve 10.
- "5 kez"i ilk denemeden sonra 5 tekrar, yani toplam 6 çağrı diye okudum. Bekleme 2, 4, 8, 16, 32 saniye; jitter beklemenin yarısı kadar.
- 429'da kanal da duraklar. `Retry-After`'a tam uyulur, üst sınır yoktur; saniye ve HTTP tarihi okunur (resmi mail).
- Kalıcı hata DLQ'ya girmez, `failed` olur. Kitap bunu ilk hata için yapar; burada her denemede.
- DLQ'dan yeniden kuyruğa alma elledir ve kararı PostgreSQL'deki `dead` satırlar verir; kuyruk sonra temizlenir.
- Broker'ın kaybettiği mesaj otomatik onarılmaz; görünür kalır ve `make republish-overdue` ile elle yayınlanır.
- `maybe_delivered` son durumdan ayrı bir işarettir.
- Kitaptan dört ayrılık (11. bölümün başında): eşzamanlı aynı anahtara 429 yerine ilk cevap; bekleme 2 saniyeden başlar; worker eklemek hızı artırmaz; kalıcı hata tekrar sırasında da `failed` olur.
- Geride kalınırsa ilk bırakılan teklif kontrolüdür (18. bölüm).
- İzin sahiplenme adımında, çağrıdan hemen önce okunur.
- Ön hazırlık README ve `ai-sessions/README.md`'de açıkça söylenir (15. bölüm).
- İçerik eval'i kod denetimi ve senin okuyup doldurduğun tablodur; model hakem yok.
- Canlı durum polling ile, içerik SSE ile. Tek bonus CI.
- Opt-out satırı 160 karakterin içinde sayılır; kod ekler, kısa ve açıkça kurgusaldır.
- README ve `DECISIONS.md` Türkçe yazılır, çünkü brief Türkçe.
- A seçildiği için API key alınacağı varsayıldı. Harcama sınırı ilk eval koşusundaki gerçek maliyete göre konur.

**Sana kalan:** `i-SCC`'yi push etmek ve teslimde public yapmak, ilk prompt'u kendi cümlelerinle yazmak, harness oturumundaki inceleme bulgularına karar vermek ve 3. günün akşamına kadar bir API key almak (isteğe bağlı; gerçek eval koşusu için gerekli).

## 21. Resmi mail ve plan

Resmi mail 29 Aralık 2026 12:00'de geldi. Bağlı case sayfası, daha önce bulduğumuz metnin aynısıdır. Mail sayfadan ayrıntılıdır ve yer yer farklıdır; çelişkide mail geçerlidir.

**Sayfa ile mail arasındaki farklar**

| Konu | Sayfa | Mail |
|---|---|---|
| Frontend | Vue.js | Seçim adayda |
| Oturum kayıtları | `/export` çıktısı | Her oturumun ham `.jsonl` dosyası; `/export` tek başına yetmez |
| `.env` | `.env.example` olmalı | Uygulama `.env` olmadan açılmalı ve key yokken mock LLM ile uçtan uca çalışmalı |
| `make test` | Çalışmalı | Docker dışında hiçbir şey kurulu olmadan ve key'siz çalışmalı |
| Belgeler | README, DECISIONS | Ayrıca projeye özgü `CLAUDE.md` ya da `AGENTS.md`; README'de yetiştirilemeyenler |
| Bonuslar | İsteğe bağlı | CI dahil tamamen isteğe bağlı; yapmamak puan kaybettirmez |
| Gerçek Claude API'si | Denemek serbest | Tamamen isteğe bağlı; denendiyse README'de kanıtıyla |

**Mailin istedikleri ve plandaki yeri**

| Mailin maddesi | Plandaki yeri |
|---|---|
| Kural backend'de doğrulanır, asla SQL olarak çalışmaz | 7 ve 8. bölüm; derleyici testleri |
| Brief güvenilmeyen girdidir; prompt injection'ın nasıl yönetildiği açıklanır | 8. bölüm, "Prompt injection"; `DECISIONS.md`; injection testleri |
| Kuralın ve içeriğin doğruluğu ölçülür | 14. bölüm: kitle eval'i ve içerik eval'i |
| İzinsiz kullanıcıya gönderilmez; izin onaydan sonra geri çekilirse | 10 ve 11. bölüm: sahiplenmede izin kontrolü, `skipped`; `make withdraw-consent` |
| Aynı onay iki kez gelirse ya da birden fazla worker çalışırsa kimseye iki kez gitmez | 10. bölüm (parmak izi, tek onaylı review), 11. bölüm (tekil satır, sahiplenme, idempotency key) |
| Saniyede 100 sınırı birden fazla worker'da korunur | 11. bölüm: kuyruk başına tek aktif tüketici, 65 ve 20; iki worker testi |
| Mock hata, gecikme ve 429 üretir; 429 `Retry-After` taşır (saniye ya da HTTP tarihi) ve retry buna uyar | 11. bölüm: sağlayıcı sözleşmesi ve 429 kuralı; 14. bölümdeki 429 testi |
| Sağlayıcı kabul etti ama cevap gelmeden bağlantı koptu | 11. bölüm: `maybe_delivered`, aynı anahtarla tekrar, `replayed`; kayıp cevap testi |
| Temel akış uçtan uca eksiksiz çalışır; frontend ve backend birlikte | 18. bölüm, "Önce çekirdek"; 14. bölümdeki uçtan uca test; 5. günde arayüz akışı ve 7. günde elle tur |
| `docker compose up` `.env` olmadan; `make test` yalnızca Docker ile | 3 ve 5. bölüm; 7. gün temiz klon |
| README'de sınırlamalar; DECISIONS'ta alternatifler ve nedenler; güncel `CLAUDE.md` | 15. bölüm |
| Ham oturum kayıtları; küçük commit'ler; geçmiş yeniden yazılmaz | 15. bölüm |
| Senin doğrulaman kayıtlarda görünür | 15. bölüm |
| Repo değerlendirme bitene kadar public | 3. bölüm; 18. bölümün son satırı |

**Mailin uyarısı:** daha büyük bir mimari ya da kapsam dışı ek özellikler tek başına daha iyi puan getirmez; çekirdek eksikken eklenenler artı sayılmaz. RabbitMQ'lu tam tasarım bu uyarı bilinerek seçildi (senin kararın, 29.12).

## Ek: case sayfasının istedikleri

Bu ek case sayfasının özetidir. Resmi mail ile farkları 21. bölümdedir.

**Örnek brief:** "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."

**Akış:** Claude brief'ten segment kuralı üretir ve arayüz kaç kişiye gideceğini gösterir; SMS ve e-posta içeriği ekrana akar; pazarlamacı önizler, gerekirse düzenler ve onaylar; mesajlar kuyruk üzerinden mock sağlayıcıya gider; dashboard gönderim durumunu gösterir.

**Gereksinimler:**
- Segment kuralı backend'de doğrulanır; LLM çıktısı doğrudan SQL olarak çalıştırılmaz.
- İzni olmayan kullanıcıya o kanaldan mesaj gönderilmez.
- SMS en fazla 160 karakter, e-posta konusu en fazla 80 karakter. `{{first_name}}` gibi değişkenler desteklenir.
- Asenkron kuyruk, kanal başına saniyede en fazla 100 mesaj. Aynı kişiye aynı mesaj iki kez gitmez. Retry stratejisi adayın tasarımıdır.
- Canlı gönderim durumu, metrics ve health check endpoint'leri.
- Claude'un çıktısı yapılandırılmış (JSON) olur ve backend'de kontrol edilir. Testler gerçek API key olmadan, mock bir LLM ile çalışır.
- Key `.env` içindeki `ANTHROPIC_API_KEY`'den okunur; repoda `.env.example` olur.
- Aday hazırlar: birkaç bin kullanıcılık seed ve zaman zaman hata, gecikme ve 429 dönen mock SMS / e-posta sağlayıcısı.

**Teslim:** repo; `docker compose up` ile tek komut kurulum; `make test`; `README.md` (kurulum ve kısa mimari özeti); `DECISIONS.md`; `ai-sessions/` (case boyunca yapılan bütün Claude oturumları, key ve kişisel bilgiler temizlenmiş).

**Bonus (isteğe bağlı):** zamanlanmış gönderim, A/B varyantları, kullanıcının diline göre içerik, CI pipeline.

**Ağırlıklar:** LLM entegrasyonu %25, mimari ve kararlar %20, backend güvenilirliği %20, frontend %20, test ve kod kalitesi %15.

**Kapsam notu:** her şeyi yapmak yerine çekirdek akışın sağlam olması tercih edilir; yetişmeyenler README'de belirtilir.

**Sonraki adım:** proje olumlu bulunursa 30 dakikalık bir review görüşmesi yapılır. Brief'in sözü: "Soruların olursa veya ek süreye ihtiyacın olursa bize yazman yeterli."
