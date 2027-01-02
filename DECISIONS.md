# Decisions

The choices that shape this project: what else there was, why it is this way, what it costs, and the test that falls without it, where a test can. Every smaller choice, what each review found and how it was checked is in `docs/decision-log.md`. The developer decided on the stack, the queues and the plan (`docs/design-plan.md`, in Turkish); an agent wrote the code and this page, and the developer decides at each merge.

**The model proposes a rule, and code decides.** Claude turns a brief into JSON of a small rule language. Code checks it against a catalogue and builds the query from fixed pieces, with every value as an argument, and a role that can only read runs it. Instead of: SQL from the model, which nobody could check. Price: what the language cannot say, no campaign can have. `TestNoValueOfARuleIsInTheTextOfTheQuery`, `TestTheReaderRoleCannotWrite`.

**What cannot be said in a rule stops the campaign.** Every phrase of a brief is accounted for. "Podcast dinleyenler" waits until a person changes the brief or goes on without it, and so does a guess. So does a city, a tier or "VIP" that the model took for a part of the offer ("gold üyelere"); other words there that may mean people are shown to whoever approves. "Everyone" needs a word of its own, also when a rule happens to select nine in ten. Instead of: the closest match and a warning, which reaches the wrong people without anyone noticing. Price: more questions; "podcast dinleyenlere %10", taken for an offer, is not seen; and one phrase that holds three demands and became one condition is not seen by the code, only by whoever reads the rule. `TestAPhraseStopsTheCampaignUntilSomebodyDecides`, `TestPeopleCalledSomethingElse`, `TestARuleThatSelectsNearlyEverybody`.

**An approval sends exactly what the review showed, or nothing.** The review keeps a fingerprint of who gets which text. When it is another one at the approval, the answer is a 409 that names who has left or come. Whoever approves an older review than the one that was approved is told so, and not "done". Instead of: sending to whoever matches by then. `TestAnApprovalOfSomethingElse`, `TestAnApprovalOfAnotherReview`.

**RabbitMQ and not a queue in PostgreSQL.** A table with `for update skip locked` would be simpler at this size: one commit for the state and the message. RabbitMQ was chosen because waiting, repeating and giving up are queues that can be looked at, and because the broker itself holds a message until its time. Price: two systems cannot commit together, so there is an outbox, a relay that publishes it and a sweeper for what a dead worker leaves. PostgreSQL stays the truth: a message only asks for an attempt, and the row decides. `TestDelayedMessageDoesNotArriveEarly`, `TestTheDatabaseIsGoneForAWhile`.

**One consumer per queue keeps the rate.** The provider takes 100 requests a second per channel. Each queue is read by one worker at a time and the next takes over; new messages go at 65 a second, repeats at 20. Instead of: a counter that all workers share, which is one more thing that can fail in the middle of a call. Price: a second worker adds safety and no speed. `TestTwoWorkersOneOfWhichIsKilled`; without the guard up to 172 requests arrive in one second (`docs/guard-tests.md`).

**At least once, with a key.** When the provider accepts a message and the answer is lost, nobody can know. The message goes again with the same key, the id of its row, and the provider recognises it. That holds for as long as the provider keeps its keys: one that forgets them after a day would send again after a late redrive (`docs/provider-contract.md`). The row says that it may have arrived. Instead of: never repeating, which loses messages, or a promise of "exactly once", which cannot be kept. `TestALostAnswerOutlivesTheDeadLetterQueue`, and `make reconcile` compares with the provider's own record.

**Consent is read right before the call.** Also at the review and at the approval, but the last look counts, for every repeat too. Instead of: once, at the approval. `TestConsentIsReadAtTheClaim`, `TestConsentWithdrawnBeforeARepeat`.

**Six calls, and a 429 stops the channel.** A failed call is repeated up to five times, after 2, 4, 8, 16 and 32 seconds at most, half of each left to chance. Then the message waits in a dead letter queue for `make dlq-redrive`. A 429 pauses all of its channel for as long as `Retry-After` says, in seconds or as a date. An error that will not go away is not repeated. Instead of: repeating without an end, with which a campaign never completes. `TestSixFailedCallsEndInTheDeadLetterQueue`, `TestAPausedChannelIsWaitedFor`.

**A text is measured with the names of those who get it.** 160 letters hold for the longest name in the audience and with the line for opting out. A Turkish letter is not replaced to save money; the page says what an SMS is charged as. Instead of: counting the template. `TestTheLengthIsMeasuredForEveryRecipient`.

**The stand-ins speak HTTP.** Without a key a small server answers in the place of Claude, behind the real client, so that streaming, refusals and cut answers are tested. Instead of: a fake inside the Go code, with which the client's own reading of an answer would never run. `TestTheMockRefusesWhatTheRealAPIRefuses`. It shows that the parts fit and says nothing about Claude. The eval does, ten briefs and four twins with the answers that are right for them. In its first run Opus read all of them right and the texts of Sonnet kept the rules (`docs/eval.md`). So Opus was enough for reading this small set. Whether the texts of Sonnet fit in tone and meaning, nobody has judged yet. No other model was measured, so the choice between models is still a start, and not a result.

**React and not Vue.** The case page names Vue, the official mail leaves the choice open, and the developer chose React with Material UI. One image serves the page and the API.

## Prompt injection

A brief is untrusted. Four things keep it from doing more than a brief may:

1. It stands between marks, as data, and cannot close them (`TestABriefStaysInsideItsMarks`, `TestWordsOfABriefStayInsideTheirMarks`). The instructions say that text in it which gives orders is no order.
2. The answer can only be JSON of the schema. None of it becomes SQL, and what the checks do not know is refused (`TestAnswersThatTryMore`).
3. A brief cannot reach consent, limits, the rate or the confirmation for everyone: they are code, and the model is not asked about them.
4. HTML, another variable, and a link that is recognised as one stop a text from being sent (`TestWhatStopsAText`). A percentage, an amount, a code, a day, a telephone number or one of a few words of a promise ("ücretsiz", "hediyeniz") that the offer does not have is shown to the person who approves.

What is left: a sentence in a brief can bend what a text says or how, or lead to a rule that is valid and wrong. "Yüzde elli" in words or "12 taksit" gets no warning, because only a few kinds of numbers and words are looked for, and "ornek.news" is no link to the code, because its ending is not on the list. Neither is "Ornek.Net" with one capital and nothing behind it, which looks like the start of a sentence. So the rule is shown in words with its numbers, next to the phrases it came from, the messages are shown as customers get them, and nothing goes out before a person has approved it.

## Where the agent was wrong

Each has an entry in the log, with what prevents it now. The ones with a lesson:

- Its tests of the page answered with what it believed the API says, so 50 of them passed while a campaign by SMS only showed an empty card for e-mail. Reviewers found it by reading the Go code.
- It broke the guards of the page on purpose and reported all as caught. The copies could not be written, so every test failed. A run now has to pass before anything is broken.
- It committed after a failed check, because the `&&` tested a filter behind it.
- It recommended a fix for two test runs that removed each other's broker, and showed by a run that the fix could not work.
- It let the presence of a key decide whether Claude is asked, where the plan has a setting. A key exported for another program would have made `docker compose up` cost money. Both reviewers found it.
