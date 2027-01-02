# The eval

It measures how well the model turns a brief into a rule, and whether the texts it writes keep the rules and say the offer. The code scores both. A person judges tone, meaning and Turkish.

## Running it

```bash
make eval
```

By default the mock answers, and the run shows only that the measuring works. With `LLM_MODE=real` and `ANTHROPIC_API_KEY` in `.env` it asks Claude and costs money; `make` takes a key out of the environment of the shell, so it has to be in the file. A run ends when its calls have cost `EVAL_MAX_USD`, 10 US dollars if nothing is said. The calls that are on their way at that moment still end, so it can be a little more. Prices are in `backend/internal/evalrun/meter.go`, with their date.

Every run has a folder of its own in `docs/eval/`:

| File | Holds |
| :- | :- |
| `report.md` | the tables, every reading that was not right, and what turned since the run before |
| `texts.md` | the texts, with room for a person's verdict |
| `raw.jsonl` | every answer word for word, written before the next question is asked |
| `report.json` | the same as `report.md`, for the next run to compare with |

Runs with Claude are committed, good or bad. Runs of the mock are ignored by git.

## What is measured

Ten briefs and four twins, in `backend/internal/eval/briefs`, against 25 customers in `customers.json`. Each brief is read three times, past the stored answers of the application.

- A brief that can be answered is right when the rule selects exactly the customers who were picked by hand and no phrase about the audience is marked without need.
- A brief with a part that cannot be a rule is right when those words are marked, with the right verdict. The mark may be a little longer than the words and not go beyond the stretch that the brief's file names. The rest of the rule is not scored; the report lists it for somebody to read.
- A twin is a marked brief with only those words replaced by words that can be used. It has to select the right people without a mark. The two are counted as a pair.
- Warnings are counted and are no mistakes. Neither is a reading with other channels than the brief names; the report lists it.
- A text is compared with the offer that is written down in the brief's file, and not with the offer the model read. The code looks for its numbers, codes and days, for others, and for a few words of a promise that the offer does not have, such as "ücretsiz" and "3 al 2 öde". That is all it sees: "size bir hediyemiz var" is told also when it means the discount, a promise in other words passes, and so does a text that takes the offer back. A person looks for those, and for an offer without a number, such as free shipping.

The rule is not compared word by word: two rules can mean the same. When another rule selects the right people, the report lists it for somebody to read.

## The first run with Claude

On 2026-12-31, with the code of `c2ce43a`: [report](eval/2026-12-31-1523-real/report.md), [texts](eval/2026-12-31-1523-real/texts.md), [every answer](eval/2026-12-31-1523-real/raw.jsonl). `claude-opus-5-6` read the briefs, `claude-sonnet-5-6` wrote the texts.

| | Right |
| :- | -: |
| Briefs that can be answered, in all three readings | 5 of 5 |
| Briefs with a part that has to be marked, in all three readings | 5 of 5 |
| Twins, in all three readings | 4 of 4 |
| Texts that keep the rules | 17 of 17 |
| Texts with the values of the offer and no others | 15 of 15, and 2 for a person to judge |

59 calls cost 0.55 US dollars at most. Half of the readings took 3.4 seconds or less, and the longest 3.8. 236,847 of the 263,388 tokens that were sent came from the cache.

What it does not show:

- The tables are small. A model that gets four briefs in ten wrong would still have five right out of five now and then; the report says for each table what it cannot rule out.
- The briefs and the prompt come from the same hands, and the briefs were chosen. How the model does with what marketers write is not known.
- "Right" is about the people of a brief, or about the words that had to be marked. The offer that a reading gives is not scored. In `unsupported-gender` the brief limits it to "yeni sezon ayakkabılarda", and all three readings have "%25 indirim" without that; the twin, with the same sentence, kept it each time.
- The three briefs that are kept apart were not measured yet.
- No answer had a mistake that the code sends back, and none was cut off or refused. So the correction and the repeat of a call have met the mock only.
- Whether the texts fit in tone, meaning and Turkish is for a person to say. The lines for it in `texts.md` are empty until then.
- A changed prompt or schema makes the result one of another program. The checks have changed since. The 42 readings were put through them as the reviews of #19 had left them on 31 December, and every outcome and every warning was the same. What changed later was held against parts of the answers only; `docs/decision-log.md` says which.

## Briefs that are kept apart

Three briefs stay out of the repository until the prompt is frozen, because an agent that works on the prompt reads the repository. They are files like the ones in `backend/internal/eval/briefs`, in a folder of your own outside of the repository; a folder inside is refused. Do not write them, check them or measure them in the session of an agent that works on the prompt: it reads what its commands print. They are files like this:

```json
{
  "name": "held-out-1",
  "kind": "plain",
  "table": "answerable",
  "why": "One sentence: what this brief is there for.",
  "brief": "Konya'daki müşterilere %10 indirim, kod ORNEK10.",
  "channels": ["sms", "email"],
  "offer": {"discount": "%10", "code": "ORNEK10", "ends": ""},
  "customers": [1, 2],
  "reference": {
    "scope": "filtered",
    "rule": {"match": "all", "conditions": [{"id": "c1", "type": "attribute", "field": "city", "operator": "in", "values": ["Konya"]}]}
  }
}
```

One with a part to mark has `"kind": "partly_unsupported"`, `"unclear"` or `"trap"`, `"table": "flag"`, and this in the place of `customers` and `reference`:

```json
"flag": {"core": "the words that cannot be used", "within": "the longest stretch a mark may take", "verdicts": ["unsupported"]}
```

Pick the customers by reading `customers.json`, and write the rule afterwards. Then check the files, which asks no model and costs nothing:

```bash
make eval-cases APART=../held-out
```

It runs your rule and every rule one step away from it. When one of those selects the same people, a model could make that mistake unseen: change the brief, or, when the two really mean the same, write the name of that rule and the reason into `"same": {"c1, turned around": "why"}`.

Once the prompt is frozen, `make eval APART=../held-out` measures them with the others and reports them on their own. That is done with Claude only, and once: the report holds the briefs word for word, so after it they are kept apart no more.

## Its limits

- The sets are small. The report says for each table which rate of mistakes its result does not rule out.
- A run that ends early is no result. Its report names the briefs that were not read three times, with what was seen of them, and leaves them out of the sums.
- The briefs were chosen and are no sample of real ones, and they come from the same hands as the prompt.
- The customers tell mistakes of one step apart, 139 of them. Bigger or stranger ones may go unseen.
- The code cannot see whether a text sounds right.
- No brief that can be answered asks for "any", for everyone, for "more than N", for a window in weeks or months, for a condition without a window, for a language or for something that was only put into the cart. How the model does with those is not measured.
