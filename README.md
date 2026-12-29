# Smart Campaign Composer

A marketer writes a campaign request in plain language. The system is meant to turn it into an audience and into SMS and e-mail texts with Claude, wait for a person to approve them, send the messages through a queue to a mock provider, and show the state of every message.

**State on 2026-12-30: three steps.** What exists is the two services, the database schema for customers, consent, campaigns and reviews, a seed of 5,000 made-up customers, the queues in the broker, and tests against a real PostgreSQL and a real RabbitMQ. There is no API, no worker, no mock provider and no frontend yet.

## Run

Needs Docker with Compose, GNU Make and git. No `.env` file is needed. It was run with Docker Compose v5.3.1. `make test` needs a Compose that knows the tag `!reset`, which `compose.test.yaml` uses, and says so when it does not; `docker compose up` does not read that file.

```bash
docker compose up
```

Starts PostgreSQL 18.7 and RabbitMQ 4.4.2, builds the image of the backend (on every start, from cached layers), and runs two of its commands once: `migrate` creates the schema, and `seed` fills an empty database with 5,000 made-up customers. On a later start `seed` finds the customers and adds nothing. RabbitMQ's management UI is at http://localhost:15672, user `guest`, password `guest`. It shows no queues yet: a process declares them when it starts, and so far only the tests do.

```bash
make hooks
```

```bash
make test
```

```bash
make check
```

`make hooks` installs the commit hook and is needed once per clone. `make test` runs the checks of `backend/` and needs only Docker: it starts a RabbitMQ and a PostgreSQL of its own for the Go tests, without a port on the host, and removes them afterwards. Several runs can go at the same time. `make check` adds hygiene and the secret scan, and fails until `make hooks` has been run.

## What exists

- `compose.yaml`: PostgreSQL and RabbitMQ, each pinned by digest and with a healthcheck. RabbitMQ has a fixed host name and a volume, so its queues outlive the container.
- `backend/internal/broker`: `Declare` creates two exchanges and, for each of the channels `sms` and `email`, three quorum queues: `send`, `retry` and `dlq`. It can be run again. `DeliverAt` builds the header that makes a queue hold a message until a point in time.
- `backend/internal/broker/broker_test.go`: `Declare` twice, and every routing key reaches its queue. The broker holds every exchange and queue with the designed arguments. Then the three things the sending design relies on: a message published for three seconds later does not arrive earlier, on a queue with a single active consumer; a message a consumer rejects reaches the dead-letter queue; the delivery time arrives as a 64-bit number.
- `backend/internal/store`: the schema as SQL files in `migrations/`, and `Migrate`, which applies each file once, in order, and refuses a file that was changed after it was applied. The first file has the tables for customers, consent, campaigns, segment and content versions, reviews and model calls, and the view `channel_reach`: for every customer and channel the address, and why it cannot be used, or nothing when it can.
- `backend/internal/address`: the one form in which an e-mail address or a phone number is stored. The database checks the shape of that form on its side, as a second net: it does not catch everything the code would.
- `backend/internal/catalog`: the values an attribute or an event can have, and the other names a brief may use for them, listed below.
- `backend/internal/segment`: the language in which an audience is described, see "The rule language". `Check` says what is wrong with a rule, `Compile` builds its query from fixed pieces with every value as an argument, `Audience` runs that query as a database role that can only read, and `Sentence` writes in Turkish what the rule selects.
- `backend/internal/seed`: 5,000 made-up customers with their consent and about 25,000 events, the same rows on every run. Only the dates of the events follow the day of the seed. On purpose there are customers without a first name, a city, a phone or an e-mail address, a few very long names, 38 phones that more than one customer has, and three groups for the rule "added to the cart and did not buy": 146 customers who bought and then filled the cart again, 268 who filled the cart and bought afterwards, and 378 who filled the cart and bought nothing.
- `backend/cmd/scc` and `backend/Dockerfile`: the one binary, with the commands `migrate` and `seed`, in an image that holds nothing else.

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
| `number` | age or lifetime spend is `at_least` or `at_most` a value. The bound is included. An age is whole years on the day of the count. |
| `event` | a visit, an addition to the cart or a purchase `happened` or `not_happened` in the last N days. With `happened` it can ask for a least number of times. Both can be narrowed to one category. |
| `cart_abandoned` | in the last N days something was added to the cart, and nothing was bought at or after the last time. An older purchase does not count against it. |

"The last N days" are whole days in Turkey: the window starts with the first moment of the day N days back and ends at the moment the audience is counted for. A condition that names no window gets 30 days and a mark, and the sentence says that the system assumed them.

## Known limits

- `docker compose up --wait` ends with an error although everything started: `seed` is a service that exits, and no service depends on it yet. Plain `docker compose up` and `docker compose up --detach` are not affected.
- The image holds the binary and nothing else: no certificates and no time zone data. Certificates come with the first code that needs them. The rule language needs no zone data: it counts days in Turkey with a fixed offset of three hours.
- A rule selects customers. Who of them may be written to, and the numbers per channel, come with the review step.
- The audience query runs as the role `scc_audience_reader`. The application's database user has to be allowed to become it; in `compose.yaml` it is. The role exists once for the whole PostgreSQL server, not once per database.
- The schema has eight of the eleven planned tables. The three of the sending path come with the sending step.
- One RabbitMQ node keeps its messages on disk, but it is not highly available.
- The queue arguments are tested by letting the broker compare them with the designed ones. What most of them do is not tested yet: no test puts two consumers on one queue, fills a queue, or drives a message past its delivery limit.
- The credentials in `compose.yaml` are development defaults. PostgreSQL publishes no port, and RabbitMQ only its management UI on 127.0.0.1.

## How it is built

With coding agents, inside a harness of check commands, reviewer agents and working rules that was prepared before the case started. `docs/harness.md` describes it, including where the record of that preparation is. `DECISIONS.md` has the choices and their alternatives, `CLAUDE.md` the rules for agents. `docs/provider-contract.md`, `docs/delivery-states.md` and `docs/guard-tests.md` are drafts for the sending path, written by the agent from the plan and not read by the developer yet. `docs/design-plan.md` is the design plan the work started from, in Turkish; it is not kept up to date, and its first lines say where it comes from.
