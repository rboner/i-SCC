# Smart Campaign Composer

A marketer writes a campaign request in plain language. The system is meant to turn it into an audience and into SMS and e-mail texts with Claude, wait for a person to approve them, send the messages through a queue to a mock provider, and show the state of every message.

**State on 2026-12-31.** The way from a brief to the last message works with the HTTP API: Claude, or a small stand-in for it, reads the brief and writes the texts; a person reviews and approves; two workers send through RabbitMQ to a mock provider; numbers and a comparison with the provider's own record say what became of it. A page in Turkish does all of it. Claude has been measured once, on fourteen briefs that were written for it, and read them all right ([what that shows and what it does not](docs/eval.md#the-first-run-with-claude)).

## Run

Needs Docker with Compose, GNU Make and git. No `.env` file is needed. It was run with Docker Compose v5.3.1. `make test` needs a Compose that knows the tag `!reset`, which `compose.test.yaml` uses, and says so when it does not; `docker compose up` does not read that file.

```bash
docker compose up
```

Starts PostgreSQL 18.7 and RabbitMQ 4.4.2, builds the image of the application (on every start, from cached layers; the first time it downloads the Go modules and the npm packages), and runs two of its commands once: `migrate` creates the schema, and `seed` fills an empty database with 5,000 made-up customers. On a later start `seed` finds the customers and adds nothing. Four more commands keep running: `api`, with the page at http://localhost:8080 and the HTTP API under `/api` (`API_PORT=8081 docker compose up` when that port is taken); `llm-mock`, which answers the API in the place of Claude, see "Who reads the brief and writes the texts"; `provider`, the mock of the SMS and e-mail provider; and `worker`, twice. A worker publishes the messages that wait in the database and sends what the queues hold to the provider. RabbitMQ's management UI is at http://localhost:15672, user `guest`, password `guest` (`RABBITMQ_UI_PORT=15673` in front of the command when that port is taken). It shows the six queues, each `send` and `retry` queue with two consumers of which one is active. A campaign is started on the page, or through the API, see "A campaign by hand" below.

```bash
make hooks
```

```bash
make test
```

```bash
make check
```

`make hooks` installs the commit hook and is needed once per clone. `make test` runs the checks of `backend/` and `frontend/` and needs only Docker: it installs the npm packages inside a container, and starts a RabbitMQ and a PostgreSQL of its own for the Go tests, without a port on the host, and removes them afterwards. Several runs can go at the same time. `make check` adds hygiene and the secret scan, and fails until `make hooks` has been run.

## The page

Open http://localhost:8080. The language is Turkish.

1. Write a brief, or take one of the examples: one for each thing that can happen to a brief. "Terk edilen sepet" is the brief of the task.
2. The brief is shown with what each part of it became. A part that waits for a decision is red. Next to it is the rule, in the words that are written from the rule itself, with how many customers each condition leaves out. Values, channels and the offer can be changed; a condition can be taken out and none can be added.
3. The two texts are written while you watch. Each can be edited, or written by hand from the start. What a text says otherwise than the offer is told.
4. "Önizle ve onayla" shows who gets what, and everything that has to have been seen. When a customer takes their consent back in the meantime (`make withdraw-consent ADDRESS=...`), the approval is refused, with the name, and nothing is sent.
5. After the approval the page tells every second how far the sending is. It can be closed: the sending does not depend on it.

Three pictures, with the mock in the place of Claude. While the provider is down, every message waits for its next try:

![A campaign during an outage: 119 SMS and 129 e-mails wait to be tried again](docs/images/outage.jpg)

The queues at the same time. An earlier campaign of 22 messages has used up its tries and waits in the two `dlq` queues; the messages of this one are held in `retry` until they are due:

![The six queues in the management UI of RabbitMQ](docs/images/queues.jpg)

And an approval that was refused, because a customer took their consent back while the review was open:

![The dialog says that nothing was sent and names the customer](docs/images/refused.jpg)

To work on the page with changes that show at once, start the stack and then Vite in `frontend/`, with Node 22 on your machine: `npm ci`, `npm run dev`. It passes the calls on to the API on port 8080.

## A campaign by hand

The commands follow one another, on a stack without campaigns: each names a campaign by its number.

The same way without the page. A campaign is a brief, the audience that is read from it, a text for each channel, and an approval:

```bash
curl -X POST localhost:8080/api/campaigns -d '{"brief": "Bursa'"'"'daki gold üyelerimize %20 indirim yapalım. Kod BURSA20, son gün 10 Ocak."}'
```

```bash
curl -X POST localhost:8080/api/campaigns/1/audience -d '{}'
```

The answer has the rule in words, every phrase of the brief with what it became, the offer, and warnings: what no phrase used, a number the brief does not say, a part of the offer that may name people. Its `outcome` is `ready`, or `needs_decision` when a phrase about the audience cannot be a condition, or when a phrase that names a city, a tier or "VIP" right in front of people ("gold üyelere", "Bursa'dakiler") was taken for a part of the offer, the tone or the channel and the rule does not select those people. Such a phrase stops the campaign until somebody writes the brief anew (`PUT /api/campaigns/1/brief`) or goes on without the phrase, which is named by its place in `criteria`, counted from 0, and by the `version` that was looked at:

```bash
curl -X POST localhost:8080/api/campaigns -d '{"brief": "İzmir'"'"'deki podcast dinleyen müşterilere %10 indirim, kod SES10."}'
```

```bash
curl -X POST localhost:8080/api/campaigns/2/audience -d '{}'
```

```bash
curl -X POST localhost:8080/api/campaigns/2/phrases/1/drop -d '{"version": 2}'
```

The rule can also be written or changed by hand, with the phrases, the offer and the warnings going along. A phrase whose condition is gone, or is another one now, waits for a decision again, and so does a part of the offer that names people who are not all of the audience any more ("gold üyelere %20" when silver members are added). In a campaign of its own:

```bash
curl -X POST localhost:8080/api/campaigns -d '{"brief": "İstanbul için, kuralı elle yazılan bir kampanya"}'
```

```bash
curl -X PUT localhost:8080/api/campaigns/3/segment -d '{"scope": "filtered", "rule": {"match": "all", "conditions": [{"id": "c1", "type": "attribute", "field": "city", "operator": "in", "values": ["İstanbul"]}]}, "channels": ["sms", "email"]}'
```

A text for each channel is written by the model, and arrives while it is written (`-N` shows it as it comes):

```bash
curl -N -X POST localhost:8080/api/campaigns/1/content/sms/generate
```

```bash
curl -N -X POST localhost:8080/api/campaigns/1/content/email/generate
```

The events are `delta`, letters that were added; `repair`, with the reasons why what was sent is void and the text is written again; and at the end `final`, the text as it was stored, with what it says otherwise than the offer. A short SMS can arrive in one piece. The text is written to its end also when nobody listens, and `GET` shows it as being written, ready or failed. It can also be written or changed by hand:

```bash
curl -X PUT localhost:8080/api/campaigns/1/content/sms -d '{"body": "Merhaba {{first_name}}, %20 indirim sizi bekliyor. Kodunuz: BURSA20."}'
```

How many people the rule has, on each channel and for each of its conditions:

```bash
curl localhost:8080/api/campaigns/1/reach
```

The approval has two steps. The first works out what would be sent at this moment and shows it:

```bash
curl -X POST localhost:8080/api/campaigns/1/review -d '{}'
```

Its answer has the rule with its dates, the phrases of the brief, how many people of each channel have no address, no consent or an address that another of them has too, a message of middle length and the longest one, how many customers there are, and `to_accept`: everything a person has to have seen, such as a part of the brief that nothing used, a number that nobody said, a text that was written for another rule, or an offer that the text leaves out. A review can be approved for 30 minutes, and only the newest one of a campaign. `{"everyone": true}` is needed when the audience is every customer there is, or at least nine in ten of them: by the scope `everyone`, or by a rule that leaves hardly anybody out, such as "language is tr or en". Those who match are counted, not those who can be reached. `everyone` in the answer of `reach` says so beforehand, with `matched` and `customers`. `version` may go along and names the audience that was looked at: when the campaign has another one by now, the answer is a 409, `moved`, so that the word is never taken for an audience it was not said about. `most_parts` of a channel is the most that an SMS to anybody is charged as, which need not be the longest one. While a text is being written there is no review.

The second step approves that review and accepts its list:

```bash
curl -X POST localhost:8080/api/campaigns/1/approve -d '{"review": 1, "accepted": true}'
```

It works everything out once more, for the moment of the review and with the consent, the names and the addresses of now. When anything is different nothing is sent, and the answer is a 409 that says which messages would not go out any more and which are new, by the name of who gets them, how many people would get another text, whether something was saved again, and whether the audience has become nearly every customer or is not any more. To see it, open a review, take one consent back with `make withdraw-consent ADDRESS=...`, and approve. What customers do after the review was opened is not looked at. Consent is read once more right before each message is sent.

```bash
curl localhost:8080/api/campaigns/1
```

This one says how many rows are in which state. With the seeded customers and the two cities İstanbul and Ankara, an approval wrote 3,543 messages, and 39 seconds later 3,526 were sent and 17 had failed with the permanent errors the mock provider injects.

A second approval of the same review changes nothing. Its answer has `"already": true` and, for each channel of the campaign, how many messages there are. An approval of another review than the one that was approved is answered with a 409, `approved_other`: what went out may not be what that review showed. A text stays with its campaign when the rule or the offer changes. It is `stale` then, and can be sent when that is accepted. Once a campaign is approved, the rule that `GET` shows has the dates of the review.

A refusal has a status, a sentence in `error`, and in `code` one word that a program can go by, such as `changed`, `review_over` or `nobody`. For a path or a method that the API does not have, Go's router answers by itself, in plain text.

The API takes no request that changes something from a page of another site: a browser marks such a request, and it is answered with 403. `curl` sends no mark. It also answers only under a name it has: `localhost`, `127.0.0.1`, `::1`, and the names in `API_HOSTS`, separated by commas. A request that was sent to another name gets 403, whatever it asks for, except `/healthz`, `/readyz` and the files of the page, which hold no data: under such a name the page opens and says why it can show nothing.

### What a text may hold

One function decides about a text of the model, one of a person and one that is about to be sent.

- An SMS has 160 letters at most and the subject of an e-mail 80, counted in letters as each recipient gets them, with their name and the line below.
- `{{first_name}}` is the one variable. "Değerli müşterimiz" stands in its place for a customer without a first name, and for an address that several customers have.
- No link, no HTML, no line break in a subject.
- The system ends every SMS with "SMS iptal: RET yaz 0000" and every e-mail with the link of the shop. The number and the shop are made up.
- A percentage, an amount, a code or a day that stands only in the text or only in the offer is told and stops nothing: "%100 pamuk" is a right text. So are an offer without a number, such as "ücretsiz kargo", when the text does not mention it, another year or another hour than the one that the offer names for its last day, a promise in a few words that only one of the two has ("ücretsiz", "bedava", "kargo bizden", "yarı fiyat", "hediyeniz", "3 al 2 öde"), and a telephone number in the text. Free shipping and free fitting are the same promise to it. A gift that is the discount itself, "250 TL hediye ediyoruz", is none; "size bir hediyemiz var" is told also when it only means the discount, and a second gift behind a comma, "hediyemiz: 250 TL, kupa", is not.

### Who reads the brief and writes the texts

`LLM_MODE` says it. By default it is `mock`, and the service `llm-mock` answers in the place of Claude, without a key and without cost. With `LLM_MODE=real` and `ANTHROPIC_API_KEY`, in the shell or in `.env`, Claude does, and each new brief costs money: `claude-opus-5-6` for the audience and `claude-sonnet-5-6` for each text, both with the effort `medium`. `CLAUDE_AUDIENCE_MODEL`, `CLAUDE_AUDIENCE_EFFORT`, `CLAUDE_TEXT_MODEL` and `CLAUDE_TEXT_EFFORT` change that, for the API and for `make eval`. A key alone changes nothing, and `real` without a key does not start. `GET /api/mode` says which one it is, and whether there is a key.

The mock speaks the same HTTP, so the real client and all the checks run, and it understands nothing. It finds these words, also in capitals and without the Turkish letters:

- a city or a tier of the catalogue, one or several, also with "hariç" or "olmayan" behind them: "Konya ve Adana'da yaşayan müşterilere", "gümüş ya da platin üyelere", "Kayseri'dekiler hariç", "gold olmayan üyelere"
- "son N gün, hafta ya da ay", "en az N kez" and "hiç" before "alışveriş yapan/yapmayan", "satın alan/almayan", "siteye giren/girmeyen" and "sitemizi ziyaret eden/etmeyen"
- "sepetini doldurup almayan", "sepetine ürün ekleyip alışveriş yapmayan", "sepetinde ürün bırakan"
- "N yaş üstü", "N yaş altı", "en fazla N yaşında", "N yaşından büyük", "N yaşından küçük", "en az N TL harcayan", "N TL'den fazla harcayan", "N TL'den az harcayan"
- "bütün müşteriler", "herkes"
- "%N indirim", "N TL indirim", "kod ABC20", "son gün 10 Ocak"; "SMS", "e-posta"; "samimi bir dille", "samimi ama kısa olsun"

A group of people it does not know is unsupported when it is named like one: "podcast dinleyen müşteriler", "podcast dinleyenlere". So is what stands right next to a group it knows and says more about it: "Samsun'daki" in front of "gold üyelere", "Diyarbakır ve" in front of "İzmir'deki", "öğrencilere" behind "Bursa'daki" or "Bursalı". Whatever else it does not know is reported as text that nobody used, and the campaign goes on without it. That rule looks at one word on each side and at a name before "ve", and is kept that short on purpose. Of 300 briefs by agents who had seen a list like this one and not the code (`backend/internal/mockclaude/testdata/briefs.tsv`), half had to stop. Nine of those go on: with a product in front of "satın alan" ("ayakkabı satın alan müşterilere"), a second group behind the first ("Gümüş üyelere ve çocuklu ailelere"), or somebody named in a form it does not see ("gold üye kadınlara"). "Samsunlu gold üyelere", "Samsun, İzmir'deki", "Samsun İzmir ve Bursa'daki", "hem Samsun hem İzmir'deki", and a name before "ve" in small letters ("diyarbakır ve izmir'deki") are more of that kind. In a brief in capitals every word has the capital of a name, so there it asks about any word before "VE" ("KIŞ İNDİRİMİ BAŞLADI VE GOLD ÜYELERE"), and about the first word of a sentence ("Hazırla ve gold üyelere gönder"). Ten of the other half stop for nothing, most because a word like "baskı yapmayan" or "bu üç şehirdeki" looks like people, and each costs a click. So do "Bursalı olanlara", and something that an offer is not for when the mock does not know the word ("hediye kartları hariç"). A verb in another form ("alışveriş yapmaya", "harcamayan"), "en az N kez" in front of a verb that says no, a phrase with a "hariç", "değil" or "-mayan" behind it ("30 yaş üstü hariç", "Gold değil"), two words that say no ("gold olmayanlar hariç"), a "hariç" that can be about two phrases ("Bursa'daki gold üyeler hariç"), "itibaren" in front of a group, which can be an age, a tier or a day ("18 yaşından itibaren", "yarından itibaren"), and a cart with "hiç" or a second "-mayan" before the last verb, it asks about. So it does about a group with a verb behind it that says no ("gold üyelere göndermiyoruz", "platin üyeler almasın"), unless that is good for the group ("kaçırmasın"). Of 204 sentences about who gets a message, by three agents who had not seen the code (`backend/internal/mockclaude/testdata/verbs.tsv`), 14 name a group that gets nothing and go on: with the verb in front of the group ("Göndermeyin gold üyelere bu mesajı"), with a "no" in no such verb ("ne gold üyelere ne gümüş üyelere", "listeden çıkaralım") or behind a comma, or with "onlara" in the place of the group. So does a short command with a word behind it ("gold üyelere duyuru yapma lütfen"). 18 stop for nothing: most because of a "no" about something else ("leke tutmayan koltuk", "gönderelim ama mesaj çok uzun olmasın"), or two that make a yes ("göndermemek olmaz").

`mock:ret`, `mock:kesik`, `mock:sema`, `mock:mesgul`, `mock:anahtar` and `mock:kopuk` in a brief make it decline, be cut off, miss the form of the answer, have no room, refuse the key, or break off. `mock:uzun` makes a text too long until it is corrected, and `mock:hepuzun` also afterwards. The texts of the mock say the offer and nothing else. Their pieces come 120 ms apart, so that a text can be seen while it is written.

Four briefs to try with it. The first is the one of the task, word for word:

- "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun." is ready at once.
- "Bursa'daki gold üyelerimize %20 indirim yapalım. Kod BURSA20, son gün 10 Ocak." is ready at once.
- "Son 14 günde sepetini doldurup almayan müşterilere SMS ile hatırlatma yapalım." is for people who left a cart, by one channel.
- "İzmir'deki podcast dinleyen müşterilere %10 indirim, kod SES10." needs a decision about the podcast.

An answer of Claude is kept and used again for the same brief, as long as the model, the prompt, the catalogue and the code that checks an answer are the same; `{"fresh": true}` asks anew. The mock is asked every time. What it answered is stored as the mock's and is never given out as an answer of Claude.

## What exists

- `compose.yaml`: PostgreSQL and RabbitMQ, each pinned by digest and with a healthcheck. RabbitMQ has a fixed host name and a volume, so its queues outlive the container.
- `backend/internal/broker`: `Declare` creates two exchanges and, for each of the channels `sms` and `email`, three quorum queues: `send`, `retry` and `dlq`. It can be run again. `DeliverAt` builds the header that makes a queue hold a message until a point in time. `Dial` connects with a time limit of ten seconds on every write, which the client does not set by itself.
- `backend/internal/broker/broker_test.go`: `Declare` twice, and every routing key reaches its queue. The broker holds every exchange and queue with the designed arguments. Then the three things the sending design relies on: a message published for three seconds later does not arrive earlier, on a queue with a single active consumer; a message a consumer rejects reaches the dead-letter queue; the delivery time arrives as a 64-bit number.
- `backend/internal/store`: the schema as SQL files in `migrations/`, and `Migrate`, which applies each file once, in order, and refuses a file that was changed after it was applied. The first file has the tables for customers, consent, campaigns, segment and content versions, reviews and model calls, and the view `channel_reach`: for every customer and channel the address, and why it cannot be used, or nothing when it can.
- `backend/internal/address`: the one form in which an e-mail address or a phone number is stored. The database checks the shape of that form on its side, as a second net: it does not catch everything the code would.
- `backend/internal/catalog`: the values an attribute or an event can have, and the other names a brief may use for them, listed below.
- `backend/internal/segment`: the language in which an audience is described, see "The rule language". `Check` says what is wrong with a rule, `Compile` builds its query from fixed pieces with every value as an argument, `Audience` runs that query as a database role that can only read, and `Sentence` writes in Turkish what the rule selects.
- `backend/internal/seed`: 5,000 made-up customers with their consent and about 25,000 events, the same rows on every run. Only the dates of the events follow the day of the seed. On purpose there are customers without a first name, a city, a phone or an e-mail address, a few very long names, 38 phones that more than one customer has, and three groups for the rule "added to the cart and did not buy": 146 customers who bought and then filled the cart again, 268 who filled the cart and bought afterwards, and 378 who filled the cart and bought nothing.
- `backend/internal/delivery`: the states of a message and the steps between them, each one transaction in PostgreSQL: the approval writes a row and its first message for every recipient, a worker claims a row, writes the result of its call, and a sweeper ends attempts whose lease ran out and completes campaigns. `docs/delivery-states.md` has the table of the transitions. A redrive and the asking for overdue rows are steps of their own.
- `backend/internal/relay`: moves the rows of the outbox into RabbitMQ. A round takes the oldest rows that are not published yet, at most 100, publishes them as messages that survive a restart of the broker, waits for the broker to confirm each one, and marks the ones it took. A row stays when the broker refuses the message, when no confirmation comes within five seconds, and when the message comes back because no queue is bound for it. A round has fifteen seconds in all, also for the database. Three things end the relay, each with an error: a message that came back, because a queue or a binding is missing then, a channel that is closed, and a broker that no longer answers. A row that stays is not taken again before the relay has been through the rest of the outbox, so a queue that is full does not hold up the messages for the others. A repeat is published at once, with the time it is due, and the broker holds it. The worker runs it.
- `backend/internal/testdb` and `backend/internal/testbroker`: a database and a RabbitMQ virtual host of its own for each test, because the tests of different packages run at the same time.
- `backend/internal/provider`: the mock of the SMS and e-mail provider, see "The mock provider". It is written against `docs/provider-contract.md`.
- `frontend/`: the page, in React with TypeScript and Material UI. No store: each page asks the API for what it shows, and asks again after a change. `src/routes.ts` has the addresses, `src/api.ts` the calls and the stream of a text, `src/types/` the names of the API's JSON and the other types, and `src/words.ts` the words. A component has a file of its own, and that file exports nothing else; the linter refuses it otherwise. `backend/Dockerfile` builds it into the image.
- `backend/internal/web`: serves the files of the page next to the API, with a policy that lets the page load nothing from another place.
- `backend/internal/campaign`: what happens to a campaign before it is sent. A draft has its brief read, or gets a rule by hand, and a text for each channel, each as a new version. No lock is held while the model answers, and a late answer does not take the place of what a person wrote in the meantime. A review works out who would get which message at one moment and keeps it, with a hash in the place of each text; a phrase about the audience that waits for a decision, a channel without a text and an empty audience stop it. The approval is one transaction: it works the same out again, compares, and writes a row and its first message for everybody, or nothing. An address that several of the customers have gets one message; the first name is put into the text, or "Değerli müşterimiz" when the customer has none or shares the address with somebody. A second approval changes nothing, and an approved campaign cannot be changed. A rule or a text that arrives while the approval is under way waits for it and is then refused.
- `backend/internal/llm`: one question to Claude and its answer, through the official Go SDK. It says how an answer ended, and an answer that stopped before its end is an error.
- `backend/internal/mockclaude`: stands in for the Claude API in the tests. It speaks its HTTP and its stream, and refuses what the real one refuses.
- `backend/internal/audience`: turns a brief into a rule with that. It holds the prompt, the schema of the answer and the checks: every phrase stands in the brief, every condition has a phrase, every value is one of the catalogue, and what no phrase uses, what a condition assumes and what an offer adds is told. A phrase of the offer, the tone or the channel with a city, a tier or "VIP" right in front of people is asked about unless everybody in the rule is one of them; one that may name people in other words is told. An answer with a mistake is corrected once, and the correction may change nothing but the mistake.
- `backend/internal/content`: the rules of a text, and the one place where a text becomes a message.
- `backend/internal/writer`: has a text written, shows it while it arrives, and has it corrected once when it breaks a rule. It tells the model how long the longest name is, and no name.
- `backend/internal/eval` and `backend/internal/evalrun`: the measuring of the model, which [docs/eval.md](docs/eval.md) describes. Ten briefs in Turkish, a twin for each of the four that fail on one phrase, and 25 customers; for every brief the customers it means, or the words that have to be marked. `make eval` has each brief read three times and writes a report; without a key the mock answers, which says nothing about Claude. In [the first run with Claude](docs/eval.md#the-first-run-with-claude) the ten briefs and the four twins were read right all three times, which is less than it sounds: they are few, and they were written by the hands that wrote the prompt. The 139 rules one step away from the right ones each select other customers.
- `backend/internal/api`: the HTTP API over that, and `/healthz` and `/readyz`. Ready means that the database has the schema of this build and that the broker has the queues as they are designed; asking puts back a binding that is missing. A request that would change something and that a browser sends from a page of another site is refused.
- `backend/internal/sender`: the call to the provider, and what its answer means for a delivery: accepted, retryable, permanent, rate limited with the wait the provider asks for, or unknown when no answer came and the provider may have the message. It is written against `docs/provider-contract.md`, and tested against the mock.
- `backend/internal/metrics`: the numbers of a process in the text format of Prometheus, and those that PostgreSQL has.
- `backend/internal/reconcile`: compares a campaign with the record of the provider. It is the only code outside of the mock that reads it.
- `backend/internal/system`: tests of the binary with every part in a process of its own: two workers of which one is killed, an outage, and a database that is gone for a while.
- `backend/internal/sweeper`: the two rules that no message triggers, in every worker process every two seconds: an attempt whose lease ran out is ended, and a campaign without an open row is completed.
- `backend/internal/deadletter`: clears a dead letter queue of the messages whose rows are not dead any more, after `make dlq-redrive`.
- `backend/internal/worker`: the consumers of the `send` and `retry` queues. For every message six steps: look at the row, take a turn at the rate limit, claim the row, call the provider, write the result, acknowledge. The calls go out one after the other, also when the database has held up their claims and answers them all at once. A queue of first attempts makes 65 calls a second and a queue of repeats 20, for a provider that takes 100. A 429 pauses its channel for as long as the provider asks. A worker that is told to stop takes no new message, lets the calls that are on their way write their results, and puts back what it had not claimed. Every write to the database has five seconds, and a write that fails is tried again until it is too late for it.
- `backend/cmd/scc` and `backend/Dockerfile`: the one binary, in an image that holds it, the page and the certificates of the authorities. Its first argument chooses what it does: `migrate` and `seed` run once; `api`, `worker`, `provider` and `llm-mock` keep running; `outage`, `throttle`, `dlq-redrive`, `republish-overdue`, `withdraw-consent`, `reconcile`, `eval` and `eval-cases` stand behind the `make` commands of the same names; `api-health`, `worker-health` and `provider-health` are the healthchecks. `docker compose exec api /scc` without a command prints them all. `worker` runs the relay and the consumers together, and ends when one of the two cannot go on; compose starts it again. A worker that ends does not wait for ever for a write that is stuck or for a broker that no longer answers: it is gone eight seconds after it was told to stop, at the latest after twelve when the broker is silent, and after fourteen when a write to the database is stuck as well.

## The catalogue

The seed writes only these values, and a rule that selects an audience is refused when it names another one.

| Attribute | Values |
| :- | :- |
| City | İstanbul, Ankara, İzmir, Bursa, Antalya, Adana, Konya, Gaziantep, Kayseri, Eskişehir |
| Category of an event | elektronik, giyim, ayakkabı, ev ve yaşam, kozmetik, spor |
| Loyalty tier | standard, silver, gold, platinum |
| Language | tr, en |

A value is also found in another case and without its Turkish letters (`istanbul`, `ESKISEHIR`), and under these other names: Antep for Gaziantep; teknoloji for elektronik; kıyafet and giysi for giyim; ev & yaşam and ev yaşam for ev ve yaşam; standart, gümüş, altın and platin for the four tiers; Türkçe and İngilizce for the two languages. A label that could mean a value without naming it is not a name: "sadık müşteri" is no tier.

One audience is kept small on purpose, for a demonstration that should stay small: silver members in Ankara and İzmir reach 295 addresses by SMS and 332 by e-mail.

## The rule language

A rule is a list of at most 15 conditions joined by one `all` or one `any`; there are no groups inside groups. "Everyone" is not a rule but a scope of its own, so it cannot come about by a rule losing its last condition. Consent is not part of the language.

| Condition | Says |
| :- | :- |
| `attribute` | city, language or loyalty tier is `in` or `not_in` a list of values. A customer without a city is in neither. |
| `number` | age or lifetime spend is `at_least` or `at_most` a value, which is included, or `more_than` or `less_than` it, which is not. An age is whole years on the day of the count. |
| `event` | a visit, an addition to the cart or a purchase `happened` or `not_happened` in the last N days. With `happened` it can ask for a least number of times. An addition to the cart and a purchase can be narrowed to one category. A visit is stored without one, so a rule that asks for the category of a visit is refused. |
| `cart_abandoned` | in the last N days something was added to the cart, and nothing was bought at or after the last time. An older purchase does not count against it. |

"The last N days" are whole days in Turkey: the window starts with the first moment of the day N days back and ends at the moment the audience is counted for. A condition that names no window gets 30 days and a mark, and the sentence says that the system assumed them.

## The mock provider

The provider stands in for a third party. It has a PostgreSQL server of its own, the service `provider-db`, with a user that no service of the application is given, so the application cannot write to the provider's record. The two workers send it what the queues hold.

It takes `POST /v1/messages` with the header `Idempotency-Key` and decides in this order: an outage, then a key it has accepted before, then a throttle, an injected fault and its own limit of 100 acceptances in any second for each channel. It writes every request into its table `requests`, with the moment the request arrived and one of these words:

| Word | Answer | Means |
| :- | :- | :- |
| `accepted` | 200 | the provider took the message |
| `replayed` | 200, the same body | a key it had taken before; nothing is sent again |
| `outage` | 503 | closed by `make outage`; the key is not looked at |
| `rate_limited` | 429 with `Retry-After` | its own limit |
| `throttled` | 429 with `Retry-After` | `make throttle`, or an injected 429 |
| `retryable_error` | 500 | injected |
| `permanent_error` | 400 | injected, or a request it cannot read |
| `conflict` | 422 | a key it had taken before, with other content |

A line with `accepted` can also say `lost_response`: the provider took the message and closed the connection without an answer.

```bash
make outage CHANNEL=sms SECONDS=180
```

```bash
make throttle CHANNEL=sms SECONDS=30
```

Both act on the provider of the running stack. Without `CHANNEL` they apply to both channels, and `SECONDS=0` ends them. By default the provider injects a few faults: 2% retryable errors, 0.5% permanent errors, 0.1% 429s, 0.2% lost answers, an answer after 5.5 seconds in 0.1% of the cases, and 20 to 150 ms for every other answer. `PROVIDER_FAULTS=off docker compose up` switches all of that off; each rate also has a variable of its own (`PROVIDER_RETRYABLE_RATE`, `PROVIDER_PERMANENT_RATE`, `PROVIDER_THROTTLE_RATE`, `PROVIDER_LOST_RATE`, `PROVIDER_SLOW_RATE`), and `PROVIDER_RETRY_AFTER` chooses `seconds`, `date` or `mixed`. The rates of a 429, a retryable and a permanent error may add up to 1 at most, because one roll of the dice decides between them; with more the provider refuses to start and says so in its log. A rate of 1 for one of them therefore needs `PROVIDER_FAULTS=off` next to it, which sets the other two to 0.

### When messages are left over

A message whose six calls all failed is `dead`: its row says so, and a message for it lies in the dead letter queue of its channel. Nothing takes it from there by itself. When the provider is back:

```bash
make dlq-redrive CAMPAIGN=1
```

Every dead row of the campaign goes out again with six more calls and under the same key, so that a message the provider did take the first time is not sent twice. Consent is read again before the call. Then the command clears the dead letter queues of messages that say nothing any more; those of other campaigns stay. A message that RabbitMQ put there by itself, because it had handed it out too often, is dropped too. Its row is still open, and the next command asks for it again.

When RabbitMQ loses a message, its row stays open and its campaign is not completed. This asks again for every row that has been due for longer than 300 seconds:

```bash
make republish-overdue CAMPAIGN=1 OLDER_THAN=300
```

It does no harm when nothing was lost: of two messages for one attempt one wins, and the other is dropped without a call.

A customer takes back their consent. From then on no message goes to that address, except one whose call is on its way:

```bash
make withdraw-consent ADDRESS=905321112233
```

The three need the stack to run.

### How far a campaign is, and whether it is right

`GET /api/campaigns/{id}/progress` is for a page that asks every second. For each channel it has how many messages were planned and how many are in which state, how many were sent in each of the last ten seconds, until when the provider has asked for a break, how many got an error of the provider just now, how many may have arrived although they are not `sent`, and for how long the oldest open message has been due.

```bash
make reconcile CAMPAIGN=1
```

compares a campaign that has ended with the record of the provider, as a login that can only read it. It waits up to 30 seconds for the campaign to end, and fails when one of these is not true: every planned message has ended; every message that is `sent` was accepted with the same words to the same address; every message that was accepted is `sent` or marked as one that may have arrived; no address got two; nothing that is due waits in the outbox; the dead letter queues have a message for every dead row; and every message that the provider accepted while the campaign was sent belongs to a row here, of this campaign or of another one. The last one finds a message that went out under a key of its own. It cannot say which campaign it comes from, so a message that somebody sends to the mock by hand fails the comparison of every campaign that is sent at that moment, and of one that ended before and is redriven after it. It also says how many requests reached the provider in the busiest second.

### What was tried by hand

Each in the whole stack, with 7,751 messages to all customers, the provider's usual faults, and `make reconcile` at the end, which agreed every time. Without a disturbance such a campaign takes 76 seconds.

| In the middle of the campaign | The campaign took | Dead letters |
| :- | :- | :- |
| RabbitMQ was started again after 15 seconds (`docker compose restart rabbitmq`) | 81 seconds | none |
| PostgreSQL was stopped after 15 seconds and started 30 seconds later | 104 seconds | none |

With a restart of the broker the workers lose their connection, end, and are started again by compose; the messages were in quorum queues and are still there. While the database is gone the workers keep their messages and ask again every second.

### Numbers for Prometheus

The API has `/metrics` next to `/healthz` and `/readyz`. Each worker has `/healthz` and `/metrics` on a port of its own, which this tells:

```bash
docker compose port --index 1 worker 8081
```

| Where | Metric | Says |
| :- | :- | :- |
| API | `scc_deliveries{channel,state}` | messages of all campaigns, open and ended |
| API | `scc_deliveries_oldest_due_seconds{channel}` | for how long the oldest open message has been due. It also grows while a long queue is worked off, while the channel is paused and while the provider is down. When it grows in a channel that is not paused, and `scc_provider_answers_total` stands still, the broker lost a message or no worker runs |
| API | `scc_channel_paused_seconds{channel}` | how long a pause after a 429 still lasts |
| API | `scc_outbox_unpublished`, `scc_outbox_oldest_seconds` | messages that wait for the broker |
| API | `scc_llm_calls{model,step,stop_reason}` | calls to Claude, or to the mock |
| worker | `scc_provider_answers_total{channel,kind}` | what the provider answered to this worker |
| worker | `scc_dead_letter_queue_messages{channel}` | the depth of the dead letter queues |
| worker | `scc_early_messages_total` | messages that came before they were due |

The API counts in the database when it is asked, so its numbers are right after a restart. How full the `send` and `retry` queues are is in `scc_deliveries`: the broker's own "ready" leaves out the messages that wait for their time.

## Known limits

- The words and the numbers of an offer are compared with the brief one by one, and another ending makes no other word, except "-siz": "ücretsiz" is not "ücret". A new meaning that is made of words the brief has is not told, and neither is a word that only looks like one of them: "erkek" for "erken".
- The image holds the binary, the page, the certificates of the authorities and nothing else: no time zone data. The rule language needs none: it counts days in Turkey with a fixed offset of three hours.
- The audience query runs as the role `scc_audience_reader`. The application's database user has to be allowed to become it; in `compose.yaml` it is. The role exists once for the whole PostgreSQL server, not once per database.
- The rate limit of a worker is exact for the moment a call goes out and not for the moment it arrives: when one takes longer on its way than those behind it, they come closer together. In a test with a limit of 200 a second, a second once held 202 calls. The 15 calls a second between what a channel sends and what the provider takes are for this. Up to 20 calls of a queue can stand in line for their moment, for a third of a second, and a 429 that comes in that time does not stop them.
- The checks of a brief see whether the model quoted it and used all of it. They do not see a phrase that was put onto the wrong condition. Nor do they see one phrase that holds several demands and became one condition: "Konya'daki iPhone kullanan kadın gold üyelere" as Konya alone. The rule in words is shown for that, and reading it is a weak assurance. A group of people that is taken for a part of the offer stops the campaign only when a city, a tier or "VIP" stands right in front of the people. Any other words in front of müşteriler, üyeler, kullanıcılar, aboneler or kişiler, a city or a tier that stands elsewhere, and "herkese" are a warning that has to be accepted: "30 yaş üstü müşterilere" as well as "yeni koleksiyonu müşterilerimize tanıtalım", which means nobody else. "Kadınlara özel", "podcast dinleyenlere", "VIPlere" without an apostrophe, and "öğrenci" alone are not seen at all: "yazlıklara %30" ends the same way.
- An amount in a rule is a whole number of lira. What somebody spent is not: "10.000 TL'den fazla" takes a customer with 10,000.50, and not one with 10,000.
- A brief has at most 2,000 characters. The page says so while it is written, and the API refuses a longer one.
- The mock has no answers of the real Claude to give. The plan (section 8) wanted three briefs of the page answered with recorded ones. They can only be recorded with a key and after the prompt is frozen, and none has been so far, so what the mock answers says nothing about Claude. The answers of the first run with Claude are in `docs/eval`, for the briefs of the eval, and the mock does not use them.
- The conditions of the mock are joined with "all". It asks about one that has an "or" in front of it in the same part of the sentence, when another group stands before that, also when the "or" is about something else: "telefondan ya da bilgisayardan siteye girenlere" behind "gold üyelere".
- Outside of the phrases, these words of a brief are not reported as unused: ve, veya, ya da, ile, ama, ayrıca, de, da, ki, bu, bir, için, olarak, lütfen, the forms of gönder, yolla, at, ilet, duyur, bildir, haber ver, yap, yaz and tanıt that ask for the campaign, olsun, olan, olanlar, istiyoruz, istiyorum, kampanya, mesaj, and müşteri, kullanıcı and üye in the forms that address them. `smallWords` in `internal/audience` is the list.
- The line about the words of an offer has an exception: a word of three or four letters with a longer ending counts as another word there, and is told although it is the same, as "karta" for "kartına" or "3 günlük" for "3 gün". Numbers in words are read up to 999, without an ending, and not in a percentage or an amount of lira. So "yüzde beş" for "%5" is told although it is right. And a wrong number can pass when the brief has "bin" or an ending: "beş yüz puan" for "bin beş yüz puan", or "iki taksit" for "on ikiye varan taksit". "Yüz" and "altı" count as 100 and 6 also where they mean a face or "under". And "indirim" is told when the brief says "%20" only.
- Which word of a brief is a code is a guess: capitals with a number, or what stands right behind "kod". "HOSGELDIN koduyla" and "yaz20 koduyla" are not seen, and neither is "kod 20YIL" without a colon, which looks like a length of time. When the offer leaves such a code out, nothing says so.
- The API checks nobody: whoever reaches its port can approve a campaign. Compose binds the port to this machine only. That keeps out other machines and not the pages a browser on this machine shows, so a request that changes something is refused when the browser says that it comes from another site, or from another port of this machine. A page that is to use the API therefore has to come from the API's own address, as the page here does, or be named in `internal/api` as a trusted origin. A browser from before 2023 that sends neither `Sec-Fetch-Site` nor `Origin` is taken for a program. A page whose own name is pointed at this machine after it was loaded is kept out by the names the API answers under, and by nothing else.
- A readiness check that meets a broker which takes the connection and then says nothing gives up after five seconds, but its connection stays until the client's own limit for the handshake, thirty seconds, is over. The healthcheck asks every five seconds, so a handful of such connections can be open at once.
- When Claude declines a text, the page says so only until it is loaded again. After that it says that the text was not written.
- A message that the broker lost is not asked for again by itself. Its row stays open and its campaign is not completed until somebody runs `make republish-overdue`. No rule does it, because a row that waits in a long queue looks the same as one whose message is gone.
- A worker counts the messages that arrive before their row is due, and waits for the rest of the time. The broker's clock is not exactly the worker's, so the number is not zero on a healthy system; `scc_early_messages_total` has it.
- Compose waits ten seconds before it kills a container that was told to stop. A worker whose broker no longer answers needs twelve to give up on it, and fourteen when a write to the database is stuck as well, and is killed first; nothing is lost by that, its messages come back and the rows decide. A worker that is told to stop while it still connects to a broker that does not answer waits for the end of that attempt, thirty seconds at the most; it has taken no message by then.
- A pause of more than half an hour ends the worker: its handlers keep their messages unacknowledged while they wait, and the broker cancels a consumer that keeps a message that long and takes its messages back. The worker starts again and waits again. That does not count as a failed delivery, by the documentation of RabbitMQ and in an independent run with 23 such rounds, so it can go on for as long as the pause lasts. What counts is a channel or a connection that closes while messages are in hand: after twenty of those the broker puts a message into the dead letter queue although its row is open. The mock never asks for more than a minute.
- A row can stay in `sending` although its worker is alive: when PostgreSQL does not answer until the lease is over, the worker gives the result up and acknowledges the message. The sweeper then ends the attempt like one whose worker is gone, with `maybe_delivered`, and the repeat has the same key, so the provider does not send it twice.
- The provider may ask for any wait in its `Retry-After`, and the worker obeys. What the broker does with a message that is to be held for years was not tried; the mock never asks for more than a minute.
- The two rates of a worker can be set with `WORKER_SEND_RATE` and `WORKER_RETRY_RATE`. Nothing checks that two workers with different settings do not run together.
- A message can be in a queue twice: the relay publishes first and marks afterwards, and when it stops in between, or a confirmation comes too late, it publishes the row again. A message only asks for an attempt, and one claim of it wins, so the second copy does nothing.
- The relay looks at the outbox every 200 ms when it has nothing to do, so a message waits up to that long before it is published.
- A broker that is short of memory or disk stops reading from the connections that publish. The relay then publishes nothing, and ends: a write that waits fails after ten seconds and closes the connection, and when what it wrote still fitted into the buffers, no confirmation comes, and no answer to its request for a new channel within five seconds more. The process that runs it has to start again. Nothing is lost, the rows wait in the outbox. Both were tested with a stand-in that stops reading, not with a broker under an alarm.
- The length limit of a quorum queue is not exact. In a test a queue with a limit of one message took four that were published in one go, and refused the next ones. The limit of 100,000 on the real queues is a net against a broker that fills up, not a number to count on.
- One RabbitMQ node keeps its messages on disk, but it is not highly available.
- The queue arguments are tested by letting the broker compare them with the designed ones. What most of them do is not tested yet: no test fills a queue with the real limit, or drives a message past its delivery limit.
- What keeps the application out of the provider's record is a second PostgreSQL server and a password that no application service is given. That password is a development default in `compose.yaml`, like the others.
- The mock provider checks nobody: whoever reaches it can send a message or switch on an outage. It publishes no port, so that is the other containers of the stack. It keeps the last second of its limit in memory, so right after a restart it can accept more than 100 in one second. The rates of its faults are the agent's numbers, not measured ones.
- The credentials in `compose.yaml` are development defaults. PostgreSQL publishes no port, and RabbitMQ only its management UI on 127.0.0.1.
- The percentages, the amounts and the code of an offer are compared with the brief in both directions. Its last day and its other words, such as free shipping, are compared in one: what the brief does not have is told, and what the offer leaves out is not. The plan leaves the last day to whoever reads the offer.

## How it is built

With coding agents, inside a harness of check commands, reviewer agents and working rules that was prepared before the case started. `docs/harness.md` describes it, including where the record of that preparation is. `DECISIONS.md` has the choices that shape the project, how a brief that gives orders is handled, and where the agent was wrong, on two pages; `docs/decision-log.md` has every choice. `CLAUDE.md` has the rules for agents. `docs/provider-contract.md`, `docs/delivery-states.md` and `docs/guard-tests.md` are drafts for the sending path, written by the agent from the plan; their first lines say what is known of the developer's view of them. `docs/design-plan.md` is the design plan the work started from, in Turkish; it is not kept up to date, and its first lines say where it comes from.
