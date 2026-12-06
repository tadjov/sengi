# Judging

`bench judge <track> --strategy <S>` grades every `(query, doc)` pair of the pool into `trec/annotations.<set>.yaml`. Flags, resume, carry-over and the LLM judge's request details are in [bench.md](bench.md). This page says how each judge decides a grade.

## Scale

| Grade | Meaning |
|------:|---------|
| 3 | Highly relevant: centrally about the topic |
| 2 | Relevant: clearly covers the topic |
| 1 | Marginal: mentioned, not the focus |
| 0 | Not relevant |
| -1 | Unjudged: a placeholder a judge writes when it could not grade |

NDCG uses the grade itself. Precision, recall, MAP and MRR count a doc as relevant at `spec.metrics.relevance_threshold` and above.

## Judges

| `--strategy` | Set name | Grades | Needs |
|---|---|---|---|
| `llm` | `claude-cli`, `claude-api` or `codex-cli` (the `--provider`) | one doc per request | `claude` login, an API key, or `codex` on a ChatGPT login |
| `jev` | `jev` | one doc per request | `TYPESAFE_API_KEY` |
| `keyword` | `keyword` | one doc at a time | nothing |
| `bm25` | `bm25` | the query's whole pool | nothing |
| `vector` | `vector` | the query's whole pool | Postgres, query vectors |
| `hybrid` | `hybrid` | the query's whole pool | Postgres, query vectors |
| `manual` | `manual` | writes `-1` placeholders to fill by hand | nothing |

The set name is what `--judgments`, `spec.defaults.judgments` and the annotations filename use.

The LLM judge is the primary judge on every cc-news track. The others are cross-checks: compare them with `bench diff judgments`.

## What a grader reads

`llm`, `jev` and `bench grade` show an article's title and description in full and its content up to `judging.content_runes` runes in `spec.yaml`, then `...`, or the whole content when the spec sets none. They cut at the same rune, so a hand grade and a model grade compared by `bench diff judgments` judged the same text; `bench grade` refuses an llm or jev `--against` judge, or hand grades already in the file, read at another cut.

```yaml
judging:
  content_runes: 12000
```

## Narratives

A query's text is a few words, which leaves each grader to guess what the user meant. Every suite query carries a `narrative`, as a TREC topic does: what an article must be about for grade 3, what makes it 2, what only earns 1, and what is 0 although it shares the query's words. `llm` and `jev` grade against it and `bench grade` shows it under the query, so the model judges and a hand grader apply one standard.

```yaml
- id: kw-equifax-breach
  text: equifax breach
  narrative: >-
    Grade 3: the article is mainly about the 2017 Equifax data breach, ... Grade 2: the breach is a
    substantial part of a broader article on data breaches, ... Grade 1: the breach is only mentioned
    in passing, ... Grade 0: the article is about other data breaches, or about Equifax without
    anything on the breach.
```

A narrative is written from the query's intent and description before any run, never from retrieved articles. A misspelt fuzzy query's narrative describes the words it was meant to spell. A phrase or boolean query's describes the topic, and the gate and the constraint note keep the constraint. No narrative favours exact words over paraphrase or the reverse.

The cc-news narratives live in `scripts/narratives/cc_news_fts.yaml`, `cc_news_fuzzy.yaml` and `cc_news_hybrid.yaml`, one mapping of query id to narrative per track, for the suite generators to write into each `suite.yaml`. A test checks that each file holds every query of its committed suite and nothing else.

`bench judge` with `llm` or `jev` reads the narratives from the suites the spec's jobs run, not from the pool, and refuses a suite in which any query has none, naming the first few. The other judges read none. Neither the pool nor the judge block records a narrative, so `--resume`, `--carry-over` and `bench run` don't notice one edited after grading: after editing a narrative, judge the track again without them.

## The gate

`llm`, `jev`, `keyword` and `bm25` share one gate, decided in code before any grading. A doc that breaks the query's phrase, its boolean expression or a declared filter grades 0. `vector` and `hybrid` apply no gate.

Every judge grades the query's `text`. A query whose text leaves no usable terms fails for the term judges and leaves its docs unjudged.

## How each judge grades

**`llm`** sends the query text, its narrative and the article (title and description in full, content up to the spec's `judging.content_runes`, then `...`) with one rubric: grade the article against the narrative and the 0 to 3 scale, by what it is about, pick the lower grade when in doubt, a passing mention is 1 at most. The default model is `claude-sonnet-5-5` at effort `low`. A reply without a usable grade leaves the doc unjudged.

**`jev`** reads the article as `llm` does, asks one question carrying the query text and its narrative, with the four grade levels as criteria, and takes the most probable level, the lower one on a tie. The model is pinned (`jev-1.14.0` by default) and a reply from another model is an error.

**`keyword`** counts how many query terms the doc holds:

| Condition | Grade |
|---|---|
| half of the terms or more are in the title | 3 |
| half or more are anywhere in title, description or content | 2 |
| a quarter or more are anywhere | 1 |
| otherwise | 0 |

**`bm25`** scores each doc with Okapi BM25 over the query's pool and divides by the score's upper bound for that query:

| Normalised score | Grade | Roughly |
|---|---|---|
| 0.50 and above | 3 | every term twice |
| 0.30 and above | 2 | every term once |
| 0.15 and above | 1 | half of the terms once |
| below | 0 | |

**`vector`** grades the pool's N docs nearest the query by cosine 3 and the rest 0, N the spec's largest `metrics.k_values`. On the semantic track this measures recall@N against exact search, not topical relevance, so `bench run` refuses to score these grades at a K deeper than N.

**`hybrid`** adds half the doc's BM25 score, divided by the pool's best, to half its cosine (a negative cosine counts as 0):

| Combined | Grade |
|---|---|
| 0.66 and above | 3 |
| 0.40 and above | 2 |
| 0.15 and above | 1 |
| below | 0 |

A doc with no stored vector stays unjudged.

## The judge block

Every annotations file records who graded it, and `--resume` refuses a file whose block differs from the judge being run:

```yaml
meta:
  judge:
    strategy: llm
    provider: claude-cli
    model: claude-sonnet-5-5
    prompt_version: v4
    effort: low
    max_output_tokens: 16000
    gate_version: v1
    content_runes: 12000
```

The deterministic judges record a `rubric_version`, bumped when their thresholds change, `jev` the `rubric_version` of its question, and the gated ones the `gate_version`. `llm` and `jev` record the `content_runes` they read and `vector` its `relevant_depth`, so `--resume` refuses a file graded at another cut or depth, and `--carry-over` one graded at another cut. Bump `PromptVersion` (`internal/bench/judgment/prompt.go`) whenever the rubric or the prompt changes in a way that can move a grade, and `jevRubricVersion` (`jev.go`) whenever jev's question does; a golden test pins each.

`codex-cli` records `serving_model: unverified` and no `max_output_tokens`: `codex exec` neither names the model that answered nor takes an output budget.

Beside the judge block, `meta.sessions` lists every run that graded the file, the first and each `--resume`, with its start and end, the CLI version where the judge runs one, and the grades it added:

```yaml
meta:
  sessions:
    - started_at: 2026-12-06T05:47:07Z
      ended_at: 2026-12-06T05:47:12Z
      cli_version: codex-cli 0.146.0
      grades: 3
```

Prompt `v4` adds the narrative: the request carries it after the query, and the rubric tells the model to grade against it and the 0 to 3 scale. Jev's question carries it too, as `rubric_version: v2`. `--resume` and `--carry-over` refuse grades from `v3` and from jev's `v1`, which never saw a narrative.

## Circularity

A term judge rewards the docs a term engine retrieves. Never use `keyword` or `bm25` as the primary judge of a semantic or hybrid track.
