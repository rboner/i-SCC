# Provider contract

**Draft, written by the agent.** Section 15 of the plan reserves this document for the developer, to be written before any agent writes sending code. On 2026-12-30 the developer asked the agent to write it from the plan and said they would correct it afterwards (`docs/decision-log.md`, "From step 2 on"). The developer has not said that they read the whole of it. On the evening of 2026-12-30 the session that wrote the plan passed on that the developer had agreed to its proposals for four open points of the three drafts: one is in this document, that the limit of 100 a second is one for each channel. The rules are those of section 11 of `docs/design-plan.md`, "Sağlayıcı sözleşmesi"; what the agent added is marked as such.

The provider is the third party that takes an SMS or an e-mail and delivers it. In this project it is a mock that we write ourselves, with a database of its own. The sending code may rely on what stands here and on nothing else about the provider.

## Request

One request sends one message to one address.

- It carries the channel (`sms` or `email`), the address in its normal form, and the text.
- The header `Idempotency-Key` carries the id of the delivery. It is the same for every repeat of that delivery, also after it was taken out of the dead letter queue.

## What the provider decides, in this order

1. **Outage.** During an outage the provider is closed. It does not read the key, and a key it accepted earlier also gets 503.
2. **Key.** Without an outage, a key that was accepted before gets the first 2xx answer again, before the limit and before any injected error. The provider records that request as `replayed`.
3. **Limit and injected errors.** Only then the rate limit, the throttle and the injected errors apply.

## Acceptance

- Accepting means inserting the key, and it happens after the decisions about errors. A 5xx, a 4xx and a 429 leave no key behind.
- The key is unique in the provider's database. Of two requests that arrive at the same moment with one key, the one that loses the insert gets the first 2xx answer, recorded as `replayed`.
- The same key with another text gets 422.
- The mock keeps a key without a time limit. That a repeat does not reach the customer a second time depends on this: a provider that forgets its keys would send again after a redrive some days later.

## Answers

| Answer | Means | The sender may |
| :- | :- | :- |
| 2xx | accepted; recorded as `accepted`, or `replayed` for a key seen before | stop: the provider has the message |
| 5xx, or no connection came about: it was refused, or was not there before the time of the call was over | this request was not accepted. It says nothing about earlier requests with the same key | try again |
| 4xx other than 429 | permanent, for example an address that is not valid, or the 422 above. Not accepted, and a repeat does not change it. Not remembered per key | not try again |
| 429 | the rate limit. It always carries `Retry-After` | try again, not before the header says |
| no answer in time although there was a connection, or the answer is lost | unknown: the provider may have accepted the message | try again with the same key; that is what the key is for |
| an answer that is none of these, a redirect for example | not part of this contract, so nobody can say (agent's reading) | treat it like a lost answer |

- `Retry-After` comes as a number of seconds or as an HTTP date. The mock produces both (a setting chooses, the default is a mix) and rounds an HTTP date up to the next full second, so that the date has not passed when it arrives, but never past the 60 seconds.
- The mock never asks for more than 60 seconds, also during a throttle that lasts longer. The sender holds its message unacknowledged for the time of a pause, and the broker cancels a consumer that does so for more than 30 minutes.

## What the provider records, and its limit

- Every request, also one it refuses, with its time and its result. The time is that of the wall clock, which can be set back by some milliseconds. The limit counts by a clock that cannot, so a second of the record can hold a few acceptances more than the limit.
- Its own limit is 100 acceptances in any sliding second, for each channel: an SMS does not use up room of an e-mail. The decision about the limit, and the recorded time, are those of the moment the request **arrives**, before any injected delay.

## What can be set on the mock

- The rates of: a retryable error, a permanent error, a 429, a delay (for example 20 to 150 ms, and now and then more than 5 seconds), and "accepted, but the answer is lost".
- An injected 429 has a default rate of one in a thousand and a `Retry-After` of 1 second. Every 429 stops the whole channel, so a rate that looks small is expensive.
- Two commands. `make outage CHANNEL=sms SECONDS=180` answers 503 at once for that time. `make throttle CHANNEL=sms SECONDS=30` answers 429 for that time. Without a channel both apply to both channels. A throttle has the place of the limit in the order above: a key that was accepted before still gets `replayed`.

## The agent's additions, for the developer to confirm or change

The plan does not fix these, and the mock needs them:

- The request is `POST /v1/messages` with a JSON body `{"channel": "...", "address": "...", "text": "..."}`. An e-mail also carries `"subject"`. The plan names channel, address and text only; a subject is added because `content_versions` has one.
- "The same key with another text" compares channel, address, subject and text together: any difference gets 422, as long as the request can be read. Without a text, an address or a known channel, and as an e-mail without a subject, it gets 400 before the key is looked at.
- A body has 1 MiB at most. The provider does not read a longer one: it gets 400, also in an outage, because the provider does not know its channel then.
- A value that is not text gets 400: a NUL, a byte that is not UTF-8, or half of a pair of `\u` escapes. The mock recognises both by the sign that a decoder puts in their place, U+FFFD, so a text that holds that sign on purpose gets 400 too.
- A key has 255 bytes at most; the id of a delivery has 36. A longer key gets 400, and the record keeps its first 255 bytes.
- An answer that is not a 2xx has the body `{"error": "<word>"}`, with the word the provider writes into its record. The sender keeps it as the text of the last error and decides nothing by it: what an answer means is its status. The exception is a 500 when the provider's own database fails: it is plain text, and may leave no line in the record.
- A 2xx answer is `200` with `{"status": "accepted"}`. A key that was accepted before gets that same answer again, as the order above says; that it was a repeat stands only in the provider's record, as `replayed`.
- The words the provider writes into its record: `accepted`, `replayed`, `outage` (503), `rate_limited` (429 by its own limit), `throttled` (429 by the command or injected), `retryable_error` (injected 5xx), `permanent_error` (4xx), `conflict` (422), and `lost_response` next to `accepted` when the answer was dropped on purpose.
