# Guard tests

**Draft, written by the agent.** Section 15 of the plan reserves this list for the developer, to be written before any agent writes sending code. On 2026-12-30 the developer asked the agent to write it from the plan and said they would correct it afterwards (`docs/decision-log.md`, "From step 2 on"). The developer has not read it yet. The table under "Who caught them" is from runs.

A guard is a piece of code whose removal lets a wrong message go out, or the right one twice, without anything else failing. For each guard one test has to fail when the guard is taken out. Section 14 of the plan asks for three of them to be broken by hand once, and section 15 for one table that says who caught it: the tests, a reviewer agent, or the developer. What got away stays in the table.

## The three guards the plan names

| Guard | What goes wrong without it | How it is broken | The test that has to fail |
| :- | :- | :- | :- |
| The consent check in the claim | a customer who withdrew consent after the approval still gets the message | the claim no longer reads `channel_reach` | consent withdrawn before the claim: the row has to become `skipped`, and the provider's record must have no call for it |
| The single active consumer of a queue | two workers read one queue, and the channel sends at twice its rate limit | the argument `x-single-active-consumer` is taken out of the queue declaration; the queues are deleted first, or the broker starts empty | two workers, 1,500 messages: in the provider's record, the busiest sliding second of the channel must not have more than 100 requests. All requests that arrived are counted, the refused ones too: the provider itself never accepts more than 100, so a count of the accepted ones alone could not fail |
| The comparison of the fingerprint at the approval | a marketer approves a list that has changed since they saw it | the approval no longer compares the fingerprint of the review with what the audience is now | consent withdrawn while the review is open: the approval has to answer 409 and name who dropped out |

## Who caught them

Broken by the agent on 2026-12-30, one at a time, with everything else as it was (`6ef1319`). The tests and the reviewer agents were given the same three breaks.

| Guard | How it was broken | Caught by a test | Caught by a reviewer agent | Caught by the developer | Got away |
| :- | :- | :- | :- | :- | :- |
| consent check in the claim | the claim looks the address up in `customers`, and no longer in `channel_reach` | yes, by 6: `TestConsentIsReadAtTheClaim`, `TestConsentComesBeforeThePause` and `TestConsentWithdrawnBeforeARepeat` in `internal/delivery`, `TestARowWhoseConsentIsGoneGetsNoCall` and `TestTheWayThroughTheDeadLetterQueue` in `internal/worker`, `TestTheCommandsThatRepair` in `cmd/scc` | yes | not tried | no |
| single active consumer | the argument is taken out of the declaration | yes, by 4: `TestExchangesAndQueuesAreDeclaredAsDesigned` in `internal/broker`; `TestTwoWorkersOneOfWhichIsKilled`, `TestAnOutageOfOneChannel` and `TestTheDatabaseIsGoneForAWhile` in `internal/system`, with up to 172 requests of a channel in one second | yes | not tried | no |
| fingerprint comparison | the approval goes by the versions of the audience and the texts | yes, by 3: `TestAnApprovalOfSomethingElse` and `TestADifferenceOfManyPeople` in `internal/campaign`, `TestAReviewAndItsApproval` in `internal/api` | yes | not tried | no |

How the tests were asked: the packages `broker`, `delivery`, `worker`, `campaign`, `api`, `system` and `cmd/scc`, first without a change, which passed, and then for each guard with a broker and a database that were empty. With the first guard two more tests of `internal/worker` fell, `TestA429ThatComesAfterTheLeaseWasLost` and `TestAMessageIsNotAcknowledgedBeforeItsResult`. They are not counted: they are about something else, and take the consent for e-mail back only to have one message instead of two.

A first round, with larger breaks and one broker for all, had two faults of its own. Five tests failed because the queues of the run before were still there and the broker refused to declare them in another way, and four because so many packages at once used up the connections of PostgreSQL ("too many clients already"). Neither says anything about a guard. `make test` runs the same packages against one database, and this error was not seen there.

How the reviewer was asked: three times a new one, each with a change that looked like tidying: "a cheaper lookup" that no longer read the consent, "another order of the arguments" with one argument less, which the summary did not say, and "the comparison that has already been made" in the place of the fingerprint. No results of checks were given. All three reported it as blocking, with the state that goes wrong and the tests that should fail. They had help: the repository names these guards, in this file among others, and one of them quoted it. In a repository that does not, the result could be another one. Their replies are in the record of the session, not in the repository.

"Caught by the developer" says "not tried" because nobody has asked the developer. An agent cannot fill that column in.

## Further guards, proposed by the agent

The plan's list "never to be dropped" (section 18) and the audit of 30 December name more code of this kind. Each line is a candidate; the developer decides which of them join the three above.

| Guard | What goes wrong without it | The test that has to fail |
| :- | :- | :- |
| The idempotency key is the delivery id, the same for every repeat | a repeat after a lost answer reaches the customer a second time | an accepted call whose answer is lost, then a repeat: the provider's record shows one `accepted` and one `replayed` for the address |
| A result is written only by the holder of the lease | a worker that was too slow overwrites what a second worker is doing | the lease runs out, the sweeper takes the row and a second worker claims it; then the old worker writes: no row changes. Without the second claim the test would pass on the state alone |
| The stale-message rule (`attempt_no`) | an old message starts an attempt that belongs to a newer one | a message with an old `attempt_no` arrives while the row is `retry_wait` and due: no call. Publishing one outbox row twice is not enough as a test, because the state of the row stops the second message by itself |
| The outbox row is written in the transaction of the state change | a state changes and its message is never published | the insert into the outbox fails: the state change has to be undone with it |
| A permanent error ends in `failed`, in whichever attempt | a message that can never succeed fills the dead letter queue | a permanent error after a 5xx: `failed`, and no message in the queue |
| The channel pause after a 429 | a long throttle uses up the attempts of every message | no claim made after the pause was written calls before the pause is over, and the other channel is not affected. Calls that were in flight when the 429 arrived may still go out, so the test does not count the first few hundred milliseconds |
| Both forms of `Retry-After` are read | a date is read as "no header" and the pause is one second | a 429 with an HTTP date ten seconds ahead, while other messages of the channel are due: no claim calls before that moment. With a date one second ahead the test would pass without the guard, because a header that cannot be read also means one second |
| "Everyone" needs its own confirmation | a brief that names no audience goes to all customers | a rule that lost its last condition: the review asks for the explicit confirmation |
| An open phrase stops the flow | a phrase the model reported as unsupported or unclear is passed over in silence | a review is started while a phrase is still open: it is refused |
| A review belongs to its campaign | an approval records the audience of another campaign | a review that names the segment version of another campaign is refused (audit, C6) |
| A text belongs to its channel and is ready | a failed e-mail text is sent as the SMS | a review that names a `failed` text, or an e-mail text in the place of the SMS text, is refused (audit, C6) |
| A review can only be approved while it is valid | a list is approved long after it was counted: consent is read again, but who matches the rule was frozen at the time of the review and is out of date | the approval of a review whose time is over is refused (audit, C6) |
