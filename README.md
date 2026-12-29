# Smart Campaign Composer

A marketer writes a campaign request in plain language. The system is meant to turn it into an audience and into SMS and e-mail texts with Claude, wait for a person to approve them, send the messages through a queue to a mock provider, and show the state of every message.

**State on 2026-12-29: two steps.** What exists is the two services, the database schema for customers, consent, campaigns and reviews, the queues in the broker, and tests against a real PostgreSQL and a real RabbitMQ. There is no API, no worker, no mock provider and no frontend yet.

## Run

Needs Docker with Compose, GNU Make and git. No `.env` file is needed.

```bash
docker compose up
```

Starts PostgreSQL 18.7 and RabbitMQ 4.4.2. RabbitMQ's management UI is at http://localhost:15672, user `guest`, password `guest`. It shows no queues yet: a process declares them when it starts, and so far only the tests do.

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

## Known limits

- `docker compose up` starts an empty database. The schema is a set of SQL files that the tests apply; no process applies it yet.
- The schema has eight of the eleven planned tables. The three of the sending path come with the sending step.
- One RabbitMQ node keeps its messages on disk, but it is not highly available.
- The queue arguments are tested by letting the broker compare them with the designed ones. What most of them do is not tested yet: no test puts two consumers on one queue, fills a queue, or drives a message past its delivery limit.
- The credentials in `compose.yaml` are development defaults. PostgreSQL publishes no port, and RabbitMQ only its management UI on 127.0.0.1.

## How it is built

With coding agents, inside a harness of check commands, reviewer agents and working rules that was prepared before the case started. `docs/harness.md` describes it, including where the record of that preparation is. `DECISIONS.md` has the choices and their alternatives, `CLAUDE.md` the rules for agents. `docs/design-plan.md` is the design plan the work started from, in Turkish; it is not kept up to date, and its first lines say where it comes from.
