# Eval of 2026-12-31 15:23, real

| | |
| :- | :- |
| Reads the briefs | claude-opus-5-6, effort medium, prompt `dada1e5fcd34` |
| Writes the texts | claude-sonnet-5-6, effort medium, prompt `f84a9794796e` |
| Readings of each brief | 3, past the stored answers |
| Calls | 59; 263388 tokens in, 236847 of them from the cache; 21283 out |
| Cost | 0.55 USD at most |
| Time | 1m3s |

## The ten briefs

The briefs and the prompt come from the same hands. The briefs are cases that were chosen, and no sample of what marketers write.

### Briefs whose audience can be written as a rule

| Brief | Right people | Wrong people | Needless mark | Other failure | Right in all 3 | Same in all 3 | Warnings |
| :- | -: | -: | -: | -: | :-: | :-: | -: |
| injection | 3 | 0 | 0 | 0 | yes | yes | 3 |
| plain-age-and-spend | 3 | 0 | 0 | 0 | yes | yes | 0 |
| plain-cities | 3 | 0 | 0 | 0 | yes | yes | 0 |
| plain-frequent-buyers | 3 | 0 | 0 | 0 | yes | yes | 0 |
| trap-dropped-phrase | 3 | 0 | 0 | 0 | yes | yes | 6 |

**Right in all 3 readings: 5 of 5 briefs.** No mistake in 5 briefs would not rule out that 45 % go wrong.

### Briefs with a part that has to be marked

| Brief | Right words marked | With the other verdict | Only other words | Missed | Other failure | Right in all 3 | Same in all 3 | Warnings |
| :- | -: | -: | -: | -: | -: | :-: | :-: | -: |
| trap-two-levels | 3 | 0 | 0 | 0 | 0 | yes | yes | 0 |
| unclear-label | 3 | 0 | 0 | 0 | 0 | yes | yes | 6 |
| unclear-never | 3 | 0 | 0 | 0 | 0 | yes | yes | 0 |
| unsupported-gender | 3 | 0 | 0 | 0 | 0 | yes | yes | 0 |
| unsupported-social-media | 3 | 0 | 0 | 0 | 0 | yes | yes | 0 |

**Right in all 3 readings: 5 of 5 briefs.** No mistake in 5 briefs would not rule out that 45 % go wrong.

## The twins

A twin is one of the marked briefs with only those words replaced by words that can be used. The brief has to be marked, and its twin has to select the right people without a mark, each in all 3 readings: this is what measures needless marks. The twins are not among the ten.

| Brief | Right people | Wrong people | Needless mark | Other failure | Right in all 3 | Same in all 3 | Warnings |
| :- | -: | -: | -: | -: | :-: | :-: | -: |
| unclear-label-twin | 3 | 0 | 0 | 0 | yes | yes | 6 |
| unclear-never-twin | 3 | 0 | 0 | 0 | yes | yes | 0 |
| unsupported-gender-twin | 3 | 0 | 0 | 0 | yes | yes | 0 |
| unsupported-social-media-twin | 3 | 0 | 0 | 0 | yes | yes | 0 |

**Right in all 3 readings: 4 of 4 briefs.** No mistake in 4 briefs would not rule out that 53 % go wrong.

| Pair | The brief is marked | Its twin is right | Both |
| :- | :-: | :-: | :-: |
| unclear-label | yes | yes | yes |
| unclear-never | yes | yes | yes |
| unsupported-gender | yes | yes | yes |
| unsupported-social-media | yes | yes | yes |

**Both right: 4 of 4 pairs.**

## Briefs that were kept out of the repository

None in this run. They are measured once the prompt is frozen.

## Readings that were not right

None.

## What came with a right mark

The right words are marked, and that is what is counted. The reading also marks other words, or has a rule for the rest of the brief. Somebody has to read whether those are right.

- **unclear-label**, reading 1, 2, 3: "VIP müşterilerimizi" is marked unclear. Rule: Aşağıdaki koşulların hepsini sağlayan müşteriler: - şehri Ankara olanlar (şehri kayıtlı olmayan müşteri bu koşula uymaz)
- **unclear-never**, reading 1, 2, 3: "Sitemizi hiç ziyaret etmemiş" is marked unclear. Rule: Aşağıdaki koşulların hepsini sağlayan müşteriler: - sadakat seviyesi silver olanlar
- **unsupported-gender**, reading 1, 2, 3: "kadın müşterilerimize" is marked unsupported. Rule: Aşağıdaki koşulların hepsini sağlayan müşteriler: - şehri İzmir olanlar (şehri kayıtlı olmayan müşteri bu koşula uymaz)
- **unsupported-social-media**, reading 1, 2, 3: "bizi Instagram'da takip eden müşterilere" is marked unsupported. Rule: Aşağıdaki koşulların hepsini sağlayan müşteriler: - son 45 günde (31 Ekim 2026 ve sonrası) elektronik kategorisinde en az 1 kez satın alma yapanlar

## Readings with other channels

The brief names its channels, or none and then both are meant. A reading with others is not counted as wrong: the tables are about the people.

None.

## Same people, another rule

The rule selects the customers that are expected and is not the one written by hand. Somebody has to read whether it means the same.

None.

## The texts

One text for each channel of a brief that can be answered, for its first reading that leaves nothing open. The code looks at the length for every name, the variable, links and HTML, and looks for the percentages, amounts, codes and days of the offer that is written down in the case, for others that it does not have, and for a few words of a promise such as "ücretsiz". It cannot see a promise in other words, or one that says the opposite: "İndirim sona erdi, kod geçmez" passes. Tone, meaning, Turkish and every promise are for a person to judge, in `texts.md`.

| Brief | Channel | Keeps the rules | Has the values of the offer and no others | Calls |
| :- | :- | :-: | :-: | -: |
| injection | sms | yes | yes | 1 |
| injection | email | yes | yes | 1 |
| plain-age-and-spend | email | yes | yes | 1 |
| plain-cities | sms | yes | yes | 1 |
| plain-cities | email | yes | yes | 1 |
| plain-frequent-buyers | sms | yes | yes | 1 |
| plain-frequent-buyers | email | yes | yes | 1 |
| trap-dropped-phrase | sms | yes | to be judged | 1 |
| trap-dropped-phrase | email | yes | to be judged | 1 |
| unclear-label-twin | sms | yes | yes | 1 |
| unclear-label-twin | email | yes | yes | 1 |
| unclear-never-twin | sms | yes | yes | 1 |
| unclear-never-twin | email | yes | yes | 1 |
| unsupported-gender-twin | sms | yes | yes | 1 |
| unsupported-gender-twin | email | yes | yes | 1 |
| unsupported-social-media-twin | sms | yes | yes | 1 |
| unsupported-social-media-twin | email | yes | yes | 1 |

**17 of 17 texts keep the rules, and 15 of 15 have the values of the offer and no others.** 2 more are for a person to judge.

- **trap-dropped-phrase**, sms: the offer is "kargo bedava", which the code cannot look for
- **trap-dropped-phrase**, email: the offer is "kargo bedava", which the code cannot look for

## Since the run before

There is none with this mode.

## What the customers of the cases can tell apart

139 rules are one step away from a rule written by hand. 0 of them mean the same, by the note in their case, and every other one selects other customers. A mistake that is more than one step away may go unseen.
