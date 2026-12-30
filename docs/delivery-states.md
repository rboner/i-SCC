# The states of a delivery

**Draft, written by the agent.** Section 15 of the plan reserves this document for the developer, to be written before any agent writes sending code. On 2026-12-30 the developer asked the agent to write it from the plan and said they would correct it afterwards (`docs/decision-log.md`, "From step 2 on"). The developer has not said that they read the whole of it. On the evening of 2026-12-30 the session that wrote the plan passed on that the developer had agreed to its proposals for four open points of the three drafts: two are in this document, that a row whose consent is gone is skipped at once, also on a paused channel, and that `maybe_delivered` is not set when no connection came about. Everything here is taken from section 11 of `docs/design-plan.md`; where the plan leaves a gap, the line says "agent's reading".

A delivery is one message of one campaign to one address on one channel: a row in `deliveries`. Its id is also the idempotency key. PostgreSQL holds the state and decides; a message in RabbitMQ is only a request, "make attempt N of this row".

## States

| State | Means | Final |
| :- | :- | :- |
| `queued` | waits for its first attempt, or for the first one after a redrive | no |
| `sending` | a worker has claimed the row and may be calling the provider; it holds a lease | no |
| `retry_wait` | an attempt failed and another one is due at `next_attempt_at` | no |
| `sent` | the provider accepted the message. It does not mean "delivered" | yes |
| `failed` | a permanent error. Not tried again, not in the dead letter queue | yes |
| `dead` | six calls were used up. A message for the row lies in the dead letter queue | yes, until a redrive |
| `skipped` | at a claim, `channel_reach` no longer allowed the address, and no further call is made. Earlier attempts may have called: `attempts` and `maybe_delivered` say so | yes |

Open rows are `queued`, `sending` and `retry_wait`. A campaign is complete when it has none; `dead` rows do not keep it open.

## Three counters

| Counter | Goes up | Goes back to zero | Decides |
| :- | :- | :- | :- |
| `attempts` | with every call that has an outcome, a 429 and an expired lease included | at a redrive | at 6 the row becomes `dead` |
| `attempt_no` | with every new request for an attempt: a repeat, a redrive | never | which message is stale |
| the broker's delivery count | when a channel or connection closes before the message is acknowledged | when the message is acknowledged | above 20 the broker dead-letters the message itself |

## Transitions

Each line is one transaction. A change that needs a message writes its `outbox` row in the same transaction.

| From | When | To | What else is written |
| :- | :- | :- | :- |
| (no row) | the campaign is approved | `queued` | `attempt_no = 1`, `attempts = 0`, `next_attempt_at = now`; outbox row for `send.<channel>` |
| `queued`, `retry_wait` | a worker claims the row: the message has the row's `attempt_no`, `channel_reach` allows the address, the channel is not paused, and the row is due. They are looked at in this order: consent comes first, before the pause and the time | `sending` | a new lease token, `lease_until = now + 20 s`, `last_attempt_at` |
| `queued`, `retry_wait` | the same claim, but `channel_reach` no longer allows the address; also while the channel is paused or the row is not due yet | `skipped` | `finished_at`, and `last_error` says why: `no_consent`, the view's word, or `address_changed` when the address is not the customer's any more |
| `sending` | 2xx, or `replayed` for the same key | `sent` | `attempts + 1`, `finished_at` |
| `sending` | a permanent error, in whichever attempt | `failed` | `attempts + 1`, `last_error`, `finished_at` |
| `sending` | a retryable error (5xx, or no connection: it was refused, or was not there before the time of the call was over), and `attempts` is then at most 5 | `retry_wait` | `attempts + 1`, `attempt_no + 1`, `next_attempt_at = now + wait`, `last_error`; outbox row for `retry.<channel>` with the delivery time |
| `sending` | a timeout or a lost answer once there was a connection, or an answer that the contract does not have, and `attempts` is then at most 5 | `retry_wait` | as above, and `maybe_delivered` is set |
| `sending` | a 429, and `attempts` is then at most 5 | `retry_wait` | as above; the wait is the larger of the one below this table and `Retry-After`, which counts as one second when it is missing, cannot be read or is over. The channel is paused in a write of its own |
| `sending` | the lease ran out (the sweeper finds the row) | `retry_wait` | as for a timeout: the token is cleared, `maybe_delivered` is set, the attempt counts |
| `sending` | any of the four lines above, and `attempts` is then 6 | `dead` | `attempts + 1`, `last_error`, `finished_at`; outbox row for `dlq.<channel>` on `notifications.dlx`. `maybe_delivered` and the pause of the channel are as in those lines |
| `dead` | `make dlq-redrive` for its campaign | `queued` | `attempt_no + 1`, `attempts = 0`, `next_attempt_at = now`, `finished_at` cleared, `maybe_delivered` kept; outbox row for `send.<channel>`. An outbox row for the dead letter queue that belongs to the row and is not published yet is marked as published, so that no stale message goes there later |

The wait before repeat n is between 2^n / 2 and 2^n seconds: half of it fixed, half random. Five repeats follow the first call, so a row has at most six calls before a redrive.

## Rules that hold in every state

1. **A claim is the only way into `sending`**, and it is one short transaction in which nothing waits. It locks the row and checks again what was read without a lock.
2. **A result is written only by the holder of the lease**: `where state = 'sending' and lease_token = ...`. When no row changes, the lease was lost and nothing is written.
3. **A stale message is acknowledged and dropped**: its `attempt_no` is not the row's, or the row is not `queued` or `retry_wait`, or the row does not exist. One that is stale when the worker looks costs no rate token; one that becomes stale before its claim has taken one. So a message that is published or delivered twice does no harm.
4. **Consent is read at the claim**, right before the call. Withdrawn before the claim: `skipped`, no call. Withdrawn after it: the message goes.
5. **`maybe_delivered` is set and never cleared**, not by a redrive either. It means "we cannot rule it out". It comes from a timeout or a lost answer once there was a connection, from an answer that the contract does not have, and from a lease that ran out in `sending`. Without a connection the request never went out, and the mark is not set. It is independent of the final state.
6. **A final state is set by one function**, which writes `finished_at`. Nothing leaves `sent`, `failed` or `skipped`. `dead` is left only by a redrive.
7. **`attempt_no` never goes down, and `attempts` never passes 6.**
8. **One row per campaign, channel and address**: `unique (campaign_id, channel, address)`.
9. **A `dead` row is never processed by itself.** A message the broker lost is not repaired automatically either: the row stays open, a metric shows its age, and `make republish-overdue` publishes the same `attempt_no` again.

## The campaign

| From | When | To |
| :- | :- | :- |
| `draft` | a review is approved; the delivery rows are written in the same transaction | `sending` |
| `sending` | the sweeper finds no open row. It locks the campaign row first and reads the state again | `completed` |
| `completed` | a redrive puts `dead` rows back to `queued` | `sending` |

## What is not a transition

These are in the plan. They are listed because a reader of the table may look for them there:

- A claim that finds the channel paused, or the row not yet due, changes nothing in the row. The worker keeps the message unacknowledged until then and starts again from the first step.
- A call that is not made because less than 6 seconds of the lease are left changes nothing either. The sweeper then counts it as an attempt without a call.

## Agent's reading, for the developer to confirm or change

- An answer that the contract does not have, a redirect for example, is treated like a lost answer and sets `maybe_delivered`. The plan names only a timeout, a lost answer and a lease that ran out.
- "`attempts` is then at most 5" is counted after the failed call was added: the first call that fails makes it 1 and leads to the first repeat; the sixth makes it 6 and leads to `dead`. The plan's example agrees: after six failed calls `attempts` is 6 and `attempt_no` is 6.
- An address without consent never gets a row, and there are two ways to that. Without consent when the review is opened, the address is not among the review's recipients. With consent then and without it at the approval, the address is among them, the fingerprint no longer matches, the approval answers 409, and no row is written for anyone.
