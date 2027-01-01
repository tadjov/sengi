# bench — IR Benchmark CLI

`bench` evaluates full-text, vector, and hybrid search queries against multiple engines (PostgreSQL variants, Elasticsearch, the sengi API), computes IR quality metrics and latency statistics, and writes self-attesting JSON and HTML reports.

## Track convention

Everything lives in a self-contained **track folder**:

```
tracks/<name>/
  spec.yaml                         # engines, jobs, metrics config, defaults
  suite.yaml                        # queries and per-engine SQL/JSON templates
  trec/
    pool.yaml                       # candidate docs (bench pool output)
    annotations.<strategy>.yaml     # relevance grades (bench judge output)
    qrels.<strategy>.tsv            # TREC qrels (bench export --format qrels)
  reports/
    <run_id>.json                   # one per bench run
    latest.json                     # pointer to most recent report
    <run_id>.html                   # optional HTML (bench export --format html)
    <run_id>.md                     # optional Markdown (bench export --format markdown)
```

One track, multiple judgment strategies living side by side.  
Switch strategies with `--judgments <name>` on `bench run` — no YAML editing required.

### Track kind

`spec.yaml` may declare the IR paradigm via `kind: fts | structured | fuzzy | semantic | hybrid`.
It is primarily a taxonomy/provenance label (one per track); requirements are *derived*
from it rather than declared separately. `kind` is **optional**, but omitting it emits a
load-time warning.

`semantic` and `hybrid` derive `RequiresEmbedder = true`: their queries take the reserved
`query_vector` arg, so `validate`/`pool`/`run` need a live query embedder
(`EMBEDDING_BASE_URL` + a postgres engine). Without one, **`bench validate` fails up front**
for these kinds instead of stubbing a fake vector and reporting a misleading OK.

### Judging input

`judging.content_runes` in `spec.yaml` is how many runes of an article's content every grader
reads, then `...`: the LLM judge's prompt, Jev's `state` and the `bench grade` screen cut at the
same rune, so `bench diff judgments` compares graders on the same text. Title and description
are always shown whole, and without the key so is the content.

```yaml
judging:
  content_runes: 12000
```

The LLM and Jev judge blocks record it as `content_runes`, so `--resume` and `--carry-over`
refuse a file graded at another cut, and `bench grade` refuses an llm or jev `--against` judge
or existing hand grades read at another cut. The cc-news tracks set the p99 body length of their
canonical package, so 99% of bodies reach the grader whole.

### Corpus

A suite's `corpus` block (`name`) is a label for the reader; nothing checks it. The corpus
record is the pool's `meta.canonical`, the canonical package its engines had loaded, and each
engine's load record. Packages are compared by `resource_hash`, never by version, since a
package can be republished under its version.

### Query categories

A suite query may carry `category:`, one of `keyword`, `phrase`, `boolean`, `multi-field`,
`single-field`, `question`, `descriptive`, `typo` or `hard-typo`; any other value fails the suite
load, naming the query. `question` is a query phrased as a question and `descriptive` one that
describes its topic without the words articles about it usually use; the semantic and hybrid tracks
use them. `typo` has one word misspelt by one insertion, deletion or substitution, and `hard-typo`
two misspelt words, two swapped letters or two edits in one word; the fuzzy track uses them. When a job's queries span more than one category, `bench run`
prints the aggregated table per category alongside the overall one. Category tables are descriptive: no test runs per category, which holds too few queries for one.

Result-list length is the reason. A strict phrase query legitimately matches two documents
where a keyword query matches thousands, and AP, recall and the NDCG ideal all normalise
against the full judged relevant set, so an engine returning the correct two scores as
though it missed forty. One mean over both measures list length as much as ranking quality.

The tag also reaches the judge: `bench pool` copies it into `pool.yaml`, and `keyword`,
`bm25` and the LLM judge check `phrase` and `boolean` in code, so an on-topic article that
fails the constraint grades 0.

### Query origin

A suite query may carry `origin:`, where it came from: `editorial`, written for the track, or `orcas`, drawn from ORCAS, Bing's click log. A query without one is `editorial`; any other value fails the suite load, naming the query.

A job may carry `origin:` too. It then runs only its suite's queries of that origin, and `bench validate`, `bench pool` and `bench run` follow it: the job needs an engine block only for those queries, scores only them, and tests its engine pairs on them as a Holm family of its own ([Statistics](#statistics)). A job without `origin` runs every query. An unknown origin fails the spec load, and a job whose origin matches no query of its suite fails before any query runs; both name the job.

```yaml
jobs:
  - {name: all, suite: suite.yaml, engines: [pg-gin, elasticsearch]}
  - {name: editorial, suite: suite.yaml, origin: editorial, engines: [pg-gin, elasticsearch]}
  - {name: real, suite: suite.yaml, origin: orcas, engines: [pg-gin, elasticsearch]}
```

A report records each job's `Origin` (absent when it ran every query) and `QueryCount`, the queries it ran.

### Cross-job comparisons

`comparisons:` pairs cells of different jobs, such as one engine under two query constructions. Each side is `<job>/<engine>`, a declared job and one of its engines; an unknown job, an engine the job does not run or a cell compared with itself fails the spec load. `bench run` tests them as it tests a job's engine pairs, on the judged queries both cells answered ([Statistics](#statistics)).

```yaml
comparisons:
  - {a: all-words/tiger, b: any-word/tiger}
```

### Duplicate groups

`metrics.duplicate_groups` names a file of `id<TAB>group` lines, relative to the spec's folder, that `bench run` reads before measuring. With it every report scores a novelty nDCG beside the standard one; without it the report has no novelty column. An id the file leaves out is a group of its own. A malformed line, an id that is not a UUID, an empty group or an id listed twice fails the run. The report records the file under `analysis.duplicate_groups`.

```yaml
metrics:
  k_values: [3, 5, 10]
  relevance_threshold: 2
  duplicate_groups: ../../../datasets/cc-news/syndication-groups.tsv
```

`scripts/cc_news_syndication_groups.sql` writes it for cc-news: articles sharing their whitespace-collapsed title and body, both non-empty, on two or more publisher domains; the group is its members' smallest id.

```bash
CANONICAL=datasets/cc-news/canonical/v1 OUTPUT=datasets/cc-news/syndication-groups.tsv \
  duckdb -bail -f scripts/cc_news_syndication_groups.sql
```

### Engine connection settings

A postgres engine may pin GUCs that hold for every connection it opens:

```yaml
engines:
  pgvector-cosine:
    type: postgres
    connection: "postgresql://…"
    connection_settings:
      hnsw.ef_search: "200"
```

They are applied in `AfterConnect`, once per connection, and a setting that will not apply
fails the run. Per-statement `SET LOCAL` is not an option: the pool runs each query as its
own implicit transaction on whichever connection is free.

`hnsw.ef_search` fixes the ANN operating point, which decides how many candidates a vector
scan considers and so both its recall and its latency. Turning the planner's index access
off gives an unindexed arm to compare against: `enable_indexscan` plus `enable_bitmapscan`
for the GIN A/B in the fts track, `enable_indexscan` alone for the exact-scan vector
baseline in `news_semantic`.

`hnsw.ef_search` is only the query-time half of that knob. The build-time half, `m` and
`ef_construction`, is fixed when the index is created and cannot be set per connection, so it
is not a spec setting: Postgres declares it in the `CREATE INDEX` of each engine's
`db/migrations/<engine>/indexes.sql`, and Elasticsearch in the `index_options` of
its `dense_vector` mapping, both at the values in `internal/storage/vector.go`. Left undeclared
the products disagree (pgvector builds at `ef_construction = 64`, Elasticsearch at `100`),
which puts part of any recall gap in the graph rather than the engine. Both are held to 64,
pgvector's default, so the loaded Postgres graphs stand as built. Changing the value rebuilds
the graph and is therefore a new run.

### Query templates

A suite query reaches each engine through that engine's own parameter mechanism. The bench
routes values to it and never edits query text. Each engine type has one dialect, the syntax
its blocks are written in: `postgres` is positional (`$1 … $n`), `elasticsearch` is Mustache,
and `api` is literal. `validate`, `pool` and `run` check every block a job engine runs against
its dialect before any query runs, and a template read by engines of two dialects fails too.

**Postgres.** A template is plain SQL with `$1 … $n`, as in a prepared statement, plus an
`args` list naming the param behind each position:

```yaml
templates:
  - id: pg_idx_multi_field
    args: [terms, rank_norm, limit]
    query: |
      SELECT id FROM articles
      WHERE search_vector @@ plainto_tsquery('english', $1)
      ORDER BY ts_rank(search_vector, plainto_tsquery('english', $1), $2::int) DESC
      LIMIT $3::int
queries:
  - id: qs-climate
    engines:
      pg-gin:
        template: pg_idx_multi_field
        params: { terms: "climate change", limit: 100 }
```

The bench builds the arguments in `args` order from the query's params, the engine's params
and the run's query vector. Every value is sent as text, so the SQL casts where it needs
another type (`$3::int`); a `null` param binds as SQL NULL, and a list or map param is
rejected because a placeholder binds one value. The statement reads as it runs and can be pasted into psql:
`PREPARE q AS …; EXECUTE q('climate change', 0, 100);`. An inline or `file:` Postgres query
follows the same rule, with `args` beside `query`, or is fully literal SQL with no params.

Postgres binds values, not identifiers, so a shape that differs by a column, a field list or a
function name is its own template rather than a param.

`args` must name exactly `$1 … $n`: a statement that uses more placeholders than `args`
names, fewer, or skips one fails the check. A suite fails to load when a query gives a param
that none of its args uses, and the check also fails when no layer supplies an arg an
engine's queries take.

**Elasticsearch.** A template is the Mustache source of a native search template:

```yaml
templates:
  - id: es_hybrid
    args: [terms, query_vector]
    query: |
      {
        "query": {"multi_match": {"query": "{{terms}}", "fields": ["title^3", "description^2", "content"]}},
        "knn": {"field": "embedding", "query_vector": {{#toJson}}query_vector{{/toJson}}, "k": 50, "num_candidates": 200},
        "size": 50
      }
```

`validate`, `pool` and `run` first store every template an Elasticsearch engine's queries use
with `PUT _scripts/<spec id>-<template id>`, then send each query to `_search/template` with
its params. Two different templates that would land on one stored id fail the command before
anything is stored.

Quote a string param inside the JSON, as in `"{{terms}}"`: Elasticsearch escapes quotes and
backslashes in the value, so `Ukraine's voters don't trust the "election"` arrives intact. Use
`{{#toJson}}…{{/toJson}}` for the query vector, which has to arrive as an array. On a string
it renders the text without quotes and breaks the body.

`args` lists the params the template reads, in any order. Mustache renders a name it is not
given as empty text, so the check fails when the source reads a name outside every section
that `args` leaves out, or when `args` names one the source never reads. A name inside a
section may be a field of each list element, so it need not be an arg.

An inline or `file:` Elasticsearch block is plain Query DSL, runs through `_search` as written
and takes no args or `{{…}}` names. An API block is a literal request descriptor the same way:
the values are typed into it, and it takes no args or `{{…}}` names.

**The query vector.** `query_vector` is a reserved arg. The run embeds the query and fills it,
as pgvector text for Postgres (`$2::vector`) and as a float array for a search template. A
query needs the vector exactly when one of its statements lists `query_vector` in `args`, and
a query may not set it in its own `params`.

A bound value still reaches the engine's own query language wherever a function parses it as
query syntax. `to_tsquery` rejects input its syntax doesn't allow, such as a stray double quote
inside a phrase. ParadeDB's `field @@@ $1` and `paradedb.parse($1)` fail on an apostrophe, so
ParadeDB templates take text through its operators `&&&`, `|||` and `###`, which tokenize it as
plain text. Cast every use of a ParadeDB parameter from text (`$1::text`,
`$1::text::pdb.boost(3)`): a parameter takes the type of its first cast, and a `pdb.boost` read
back as text no longer holds the words, so the clause matches far fewer documents and nothing
errors.

Binding changes how Postgres plans the query. Every query that uses a template shares one
prepared statement per connection, and after five executions the planner may switch it to a
generic plan, so a query's latency would depend on where it sits in the suite. Every postgres
engine therefore sets `plan_cache_mode: force_custom_plan` in its `connection_settings`, which
plans each execution for its own values. Latency from before query text was bound is not
comparable with latency after it.

### Query behaviour

What a cc-news query asks every engine is declared once, as data, per category in its
generator (`scripts/cc_news_{fts,fuzzy,hybrid}_suite.py`), before any run, and each query
records it under `behaviour:`:

```yaml
behaviour: {match: all, scope: any-field, fields: {title: 3, description: 2, content: 1}}
```

- `match`: `all` words, `any` word, `phrase`, or `boolean`, the query's own AND, OR and NOT.
- `scope: any-field`: each word may match in any of the fields, as in Postgres's one tsvector
  over every field; not every word in one field.
- `fields`: the fields searched and their boosts; `{title: 1}` searches the title alone.
- `slop`: a phrase's slop. Only 0 is declared: Postgres's `<N>` is an exact distance, so no
  other slop means the same on every engine.
- `fuzziness: {budget: auto, swap_cost: 1, max_expansions: 50}`: Elasticsearch's fuzziness AUTO
  (no edit up to 2 letters, one up to 5, two above), a swap of two neighbouring letters as one
  edit, at most 50 words a query word expands to.

The bench records the block and never reads it. On the three cc-news tracks, keyword,
multi-field, typo and hard-typo queries declare `all` words, each in any field, and single-field
queries all words in the title; phrase is slop 0 and boolean runs as written. Question and
descriptive queries declare `any` word: the engines' stoplists differ, so requiring every word
would turn a stoplist into a filter. A hybrid's keyword leg follows its keyword engine's
behaviour per query. The fuzzy track's exact engines run the same behaviour without fuzziness.
A behaviour the engines cannot implement alike (slop above 0, another field set, another
fuzziness) fails the generator.

Each query also carries its `narrative`, which the generator takes from
`scripts/narratives/cc_news_{fts,fuzzy,hybrid}.yaml` and refuses to write without. The
generators need PyYAML: `uv run --with pyyaml python scripts/cc_news_fts_suite.py`.

#### Template library

`scripts/query_adapters.py` holds one adapter per engine, the templates the generators write
into the suites, each commented with the documentation or default it follows. A query whose
words each have to match in any field is one clause per word on ParadeDB and on fuzzy
Elasticsearch, so those blocks are written per query.

| Behaviour | native (`pg-gin`) | tiger | ParadeDB 0.26 | Elasticsearch 9.5 |
|---|---|---|---|---|
| all words, any field | `plainto_tsquery` | the same `@@ plainto_tsquery` filter in a CTE, then `<@>` BM25 | one clause per word: `&&&` in each field with `pdb.boost` | `combined_fields`, `operator: and` |
| any word | plainto's lexemes ORed | `ORDER BY <@> LIMIT`, the README's top-k | `\|\|\|` in each field | `combined_fields`, `operator: or` |
| title, all words | `ts_filter(search_vector, '{a}')` | `title @@ plainto_tsquery`, title bm25 index | `title &&& $1` | `match` on title, `operator: and` |
| phrase, slop 0 | `phraseto_tsquery` | the same filter, BM25 over the words | `###` in each field | `multi_match` type phrase |
| boolean | `to_tsquery` | the same filter, BM25 over the positive words | `&&&` per word in each field, `NOT` | `bool` of a `multi_match` per word |
| fuzzy, all words | `fuzzy_tsquery` | the same expansions as a post-filter on the ordered BM25 scan | `::pdb.fuzzy(n, f, t)` per word, `n` from the stem | `bool.must` of a fuzzy `multi_match` per word |
| fuzzy, any word | every expansion ORed | `fuzzy_words` as one BM25 query | the same clauses ORed | `multi_match`, `fuzziness: AUTO` |
| fuzzy, all words, unstemmed twins (`paradedb-fuzzy-plain`, `es-fuzzy-plain`) | | | the same clauses on `<field>::pdb.alias('<field>_plain')`, `n` from the word as typed | the same `multi_match` on `title.plain^3`, `description.plain^2`, `content.plain` |

Where the engines still differ, by their own design:

- Boosts: ParadeDB and Elasticsearch apply title 3, description 2, content 1, and native passes
  `ts_rank` the weights `{0.1, 0.2, 0.4, 0.6}` (D, C, B, A), the same 3:2:1. tiger indexes one
  column of every field, so it has no field boosts. Boosts move ranking only, never the match
  set. Elasticsearch scores any word and all words alike, BM25F through `combined_fields`, so the
  match behaviour changes only its operator.
- Analysis: each engine keeps its own tokenizer and stopwords (Postgres's 127, Lucene's 33 on
  Elasticsearch and ParadeDB). An all-words query over words Postgres drops as stopwords and
  the others keep (`why`, `did`, `us`) requires those words on Elasticsearch and ParadeDB.
- Fuzzy budget: Elasticsearch and ParadeDB fuzz the analysed, stemmed term, so the budget comes
  from the stem; native and tiger expand the word as typed against the corpus's words and stem
  afterwards. ParadeDB has no expansion cap.
- Unstemmed twins: a typo that changes the stem (`chemcial wepons`) is out of reach of the
  stemmed term. ParadeDB and Elasticsearch therefore index `title`, `description` and `content`
  a second time through the field's own analysis without its stemmer: an aliased tokenizer
  `<field>_plain` in ParadeDB's bm25 index (Tokenizers, Multiple Tokenizers Per Field) and a
  `plain` multi-field analysed by `english_plain_analyzer` on Elasticsearch (Mapping,
  Multi-fields). `paradedb-fuzzy-plain` and `es-fuzzy-plain` search only the twins, with the
  same boosts and the budget from the word as typed; `paradedb-fuzzy` and `es-fuzzy` stay on
  the stemmed fields. Neither vendor documents an unstemmed field as its setup for typo search;
  their fuzzy examples run on default, unstemmed analysis.
- ParadeDB drops its stopwords from an all-words query before writing a clause per word: a
  stopword's clause would match nothing. The generators read each word's tokens from
  `scripts/paradedb_tokens.json`, the twins' from `scripts/paradedb_plain_tokens.json`, and a
  word not in the file from the live `pg-parade-news`.
- tiger's bm25 index serves `@@` for at most 64 terms, which two expanded words can pass, so
  its fuzzy all-words query post-filters the ordered BM25 scan instead (README, Pre-filtering
  and Post-filtering).

#### Conformance

`bench validate <track> --match-counts` counts, after validating, every document each job
engine's statement matches and prints a table per job: query, behaviour, a count per engine and
whether they are equal. A Postgres statement runs as `SELECT count(*) FROM (…)` with its
`limit` bound to NULL, which Postgres reads as no limit, so it needs a `limit` arg; an
Elasticsearch block's rendered `query` goes to `_count`, which neither `size` nor
`track_total_hits` caps. A vector or fusion engine ranks the whole corpus and is not counted.
`--count-timeout` bounds one count (default the spec's `query_timeout`); tiger's fuzzy
post-filter walks every candidate unbounded, about 90 s a query on cc-news.

Engines that claim one behaviour with one analysis must count the same: native and tiger run
the same tsquery over the same fields, and any gap between them is a bug. Elasticsearch and
ParadeDB analyse differently, and each of their gaps is explained by its tokens. An any-word
count is not comparable across stoplists: a word one engine stops and another keeps adds every
article holding it.

What counts cannot isolate is checked on test containers by
`internal/bench/engine/conformance_test.go`: the committed suites run on a fixture corpus loaded
through each engine's own loader, and every engine must match a word in any field, a
single-field query only in the title, a phrase only adjacent and in order, and a fuzzy word one
swap away within its budget but not one two edits away. A typo that changes the stem must be
found on the unstemmed twins and missed on the stemmed fields.

### Engine params and shared query blocks

An engine may declare template params of its own, and may take its per-query block from
another engine:

```yaml
engines:
  pg-gin:
    type: postgres
    connection: "postgresql://…"
    params:
      rank_norm: "0"
  pg-gin-norm:
    type: postgres
    connection: "postgresql://…"
    queries_from: pg-gin
    params:
      rank_norm: "1"
```

Params merge widest first, engine defaults and then the query's own `params:`, so an engine
default fills what a query omits and never overrides what it states. The run's query vector
fills `query_vector`, which neither layer may set.

`queries_from` is why the two arms above stay comparable. Written out per query, an arm that
differs only in a ranking argument is 30 duplicated blocks, and the first one edited on its
own stops isolating the argument under test without anything erroring. Aliasing is one level
deep: an alias must name a real engine of its own type that is not itself an alias, and the
spec fails to load otherwise. `bench validate` still dry-runs every engine separately, so both arms are
checked even though one block backs them.

An alias borrows the query block, not the params — it contributes only what it declares
itself, which is what lets `pg-gin-norm` set `rank_norm` without inheriting `pg-gin`'s. So an
alias states the full set it needs; omitting one the template requires fails the load rather
than falling back.

An arm has to exist before `bench pool`, not just before `bench run`. Each engine contributes
its own top-K to the pool; added afterwards, the documents only it ranks highly come back
Unjudged and its NDCG reads low for a reason that has nothing to do with its ranking.

#### Fusion engines

An engine of type `fusion` answers a query by running each of its legs' own queries, one leg
after the other, and merging their rankings on the client:

```yaml
engines:
  es-rrf:
    type: fusion
    fusion:
      method: rrf
      rank_constant: 60
      window: 100
      legs: [elasticsearch, es-knn]
```

`rrf` is Reciprocal Rank Fusion: each leg's ranking is cut to `window`, and a doc scores the sum
of `1 / (rank_constant + rank)` over the legs that return it, rank counting from 1. Equal scores
order by id, as Postgres orders uuids, and the merged ranking is cut to `window` as the SQL
fusions' `LIMIT` cuts theirs, so a fusion engine and an SQL fusion over the same leg statements
return the same ranking. Its latency is the wall time of every leg plus the merge.

A fusion engine has no block of its own and takes no connection, params or `queries_from`. Its
legs must be declared engines, two or more, none of them a fusion engine; they need not run in
any job of their own, but every query needs a block for each. `validate`, `pool` and `run`
check those blocks, store their templates and validate each leg on its own executor. The run
records the merge settings with the legs' requests, so changing `rank_constant` or `window`
changes the request digest. Having no index of its own, a fusion engine records the legs it
fuses as its [index provenance](#index-provenance).

Elasticsearch refuses its own RRF on the basic licence, so a fusion engine is how the
hybrid track fuses Elasticsearch with the same RRF the Postgres engines run in SQL.

#### `embedding_model`

`embedding_model` is the param a vector track has to declare:

```yaml
engines:
  pgvector-cosine:
    type: postgres
    connection: "postgresql://…"
    params:
      embedding_model: "qwen3-embedding:0.6b@512"
```

The value is the tag stored vectors carry: the model with its width. `article_embeddings` is
keyed `(article_id, model_name)`, so vectors from two models coexist in it by design, and the
vector templates take `embedding_model` as an arg and filter on it (`WHERE model_name = $1`)
rather than ranking across both spaces. Before `validate`, `pool` or `run` sends a query, the
declared value is checked against the tag of the query vectors and against the `ModelTag` of
the engine's latest load record. A disagreement fails, naming the engine, the declared tag and
the loaded one, and so does an engine that declares a model but records no load or whose index
could not be read, the read error named: comparing
vectors from two models is arithmetic that succeeds and ranks nothing. A fusion engine, which
holds no index of its own, and an engine that cannot describe its index are skipped.

#### Query vectors

A track that holds a query-vectors package at `trec/query-vectors/` is served from it, with no
query embedder running; this is how the bench gets query vectors from the same runtime as the
documents. `scripts/embed_queries.py` writes the package. The bench refuses it when:

- its resource no longer matches the descriptor's hash
- a query in the `suite.yaml` the jobs run has no row, or its row's `text` differs from the query's `text`; the error names the query id. Edits that leave every `text` as it was, descriptions included, don't need re-embedding
- its `embedding.tag` differs from the engines' `embedding_model`, or no engine declares one

A query whose text the package doesn't hold fails with the text in the error. Without a
package, queries are embedded through Ollama (`EMBEDDING_BASE_URL`, and `EMBEDDING_MODEL`
defaulting to `qwen3-embedding:0.6b`) at width `EMBEDDING_DIM`, default 512, tagged `qwen3-embedding:0.6b@512`.

The Elasticsearch arm needs no such filter — its vector is a `dense_vector` field on the
article document, so re-embedding overwrites rather than accumulates — but it declares
`embedding_model` too, so the spec records what every arm was measured against.

## Pipeline

```
bench init    <name>               1. scaffold tracks/<name>/
bench validate [<name>]            2. dry-run all queries through each engine
bench pool     [<name>] [--depth N]
                                   3. gather candidate docs → trec/pool.yaml
bench judge    [<name>] --strategy <S>
                                   4. grade pool → trec/annotations.<S>.yaml
bench run      [<name>]            5. execute suite + compute metrics → reports/
bench export   [<name>] --format <F>
                                   6. export HTML / Markdown / TREC qrels
```

Inspect at any point:

```
bench status [<name>]              one-glance pipeline state
bench show   report|pool|judgments|spec [<name>]
bench diff runs [<name>]           compare latest two runs
bench diff judgments [<name>] --judgments <set,...>
                                   compare judgment sets
bench clean  [<name>]              remove old report files
```

Every command takes the track as its one positional arg (`bench run tracks/cc-news/fts`), and resolves it from the current directory when you `cd` into a track and pass none. Everything else is a flag. Relative paths start at `--track-root` / `BENCH_TRACK_ROOT` — see [Track resolution](#track-resolution--the-track-root).

## Strategy taxonomy

| Strategy     | Class     | Status   | Description                                              |
|--------------|-----------|----------|----------------------------------------------------------|
| `keyword`    | Heuristic | ✅        | Token-overlap baseline — fast, deterministic, no network |
| `bm25`       | Heuristic | ✅        | Pool-local Okapi BM25 over its score bound → grade       |
| `vector`     | Heuristic | ✅        | The pool's N docs nearest the query grade 3, N the largest K |
| `hybrid`     | Heuristic | ✅        | Weighted BM25 + vector fusion → grade                    |
| `claude-cli` | LLM       | ✅        | `claude -p` subprocess, one doc per request              |
| `claude-api` | LLM       | ✅        | Anthropic Messages API, one doc per request              |
| `codex-cli`  | LLM       | ✅        | `codex exec` subprocess on a ChatGPT login, one doc per request |
| `jev`        | Model     | ✅        | TypeSafe's Jev, one Score question per doc, cross-judge  |
| `manual`     | Human     | ✅        | Emits `grade: -1` placeholders for hand-grading          |

The LLM judge (`--strategy llm`, filed as `claude-cli`, `claude-api` or `codex-cli`) is the primary
relevance judge on every cc-news track. `keyword`, `bm25`, `vector` and `hybrid` are
cross-checks. The semantic track reports both the LLM judge's relevance and the `vector`
judge's recall at the largest K against exact search. Self-agreement and a second model on a
stratified sample validate the LLM judge; `bench grade` remains for a hand-graded check.

```bash
bench judge <track> --strategy llm --provider claude-cli
```

- Phrase, boolean and filter constraints are decided in code before the model is asked. A
  doc that breaks the query's phrase, its boolean expression or a declared filter grades 0
  without a request, through the same gates `keyword` and `bm25` use. The prompt tells the
  model the doc satisfies the constraint and asks how well it answers the query. The
  `keyword`, `bm25` and LLM judge blocks all record the gates' `gate_version`, so `--resume`
  refuses a file graded under other gates and a gate change needs one bump.
- The prompt carries the query's `text` exactly as the pool stores it, then its `narrative`
  from the suite (see [judging.md](judging.md#narratives)); a suite with a query without one is
  refused. `description` never reaches the model.
- One doc per request, so what a request holds depends on the query and the doc alone,
  never on pool order or on which engine found the doc. On `claude-api` the request is
  byte-identical; `claude-cli` and `codex-cli` add their own blocks, below.
- Every request carries one rubric and shows the doc's title and description in full and
  its content up to the spec's `judging.content_runes` (see [Judging input](#judging-input)).
- `--model` defaults to `claude-sonnet-5-5` and takes a lowercase `claude-` model id or
  `haiku`, `sonnet`, `opus` or `fable` for the current generation; `--model haiku` is the cheap option for trial runs. An explicit empty
  `--model ""` fails naming the flag. Ids the CLI would answer under another name
  (`sonnet[1m]`, `opusplan`, `Claude-Sonnet-5-5`) are refused. `--effort` sets how much the model
  thinks before it grades (`low` by default). The judge block records the resolved model,
  the effort, the output budget (16,000 tokens a doc, room for thinking at any effort and
  below the ~21,333 a request may ask for without streaming) and the prompt version (`v4`).
  `codex-cli` has no default and no shorthand: `--model` names a Codex model id as given
  (`gpt-5.6-luna`), and an omitted `--model` or a `claude-` id fails naming the flag.
- A reply without a grade, a null grade, a refused request, or a `claude-cli` answer whose
  `modelUsage` names any model but the pinned one leaves the doc unjudged for `--resume` to
  retry. So does a `codex-cli` turn that fails, reports an error or ends without a message.
  It never grades 0.
- `claude-cli` runs `claude -p` from an empty temp directory with `--safe-mode
  --setting-sources "" --strict-mcp-config --tools "" --disable-slash-commands
  --no-session-persistence`, `CLAUDE_CODE_DISABLE_ADVISOR_TOOL=1` and
  `CLAUDE_CODE_MAX_OUTPUT_TOKENS` set to the judge's budget, and without any inherited
  effort, thinking or request-body variable (`CLAUDE_CODE_EFFORT_LEVEL`,
  `MAX_THINKING_TOKENS`, `CLAUDE_CODE_EXTRA_BODY`). No settings,
  CLAUDE.md, MCP server, tool, skill or advisor reaches the grade, and the rubric goes in
  through `--system-prompt`. It signs in with the operator's claude.ai login (`--bare` would
  need `ANTHROPIC_API_KEY`). The judge block's `invocation` records what `claude --version`
  reports and the exact flags, not where the binary is installed, so `--resume` refuses a
  file graded by another CLI version. The binary is resolved once, through `PATH` and its
  symlink, and every grade of the run uses that file, so an auto-update mid-run does not
  change the CLI. The
  CLI still adds the date, the OS version, a `cc_version` billing block and an Agent SDK
  preamble ahead of the rubric, the model name and its knowledge cutoff, and a reminder with
  the account email before the request, which the claude.ai login cannot turn off
  (`CLAUDE_CODE_SIMPLE` is `--bare`), so the two providers do not grade under one system
  prompt. Graded the same day on the same 1,338
  pairs, the two agree at binary κ 0.92 to 0.95
  ([experiments/judge-route](../experiments/judge-route/README.md)), closer than
  `claude-cli` agrees with itself eight days apart. It runs from a directory named after the
  request, the model and the effort, since the CLI also tells the model its working
  directory and two judges may grade one pool side by side.
- `codex-cli` runs `codex exec --json` on the operator's ChatGPT login, for a judge from
  another vendor (`--model gpt-5.6-luna`). It starts only when `codex login status` reports
  a ChatGPT login, the model is in the catalog `codex debug models` prints and the effort is
  among the levels the catalog lists for it. `CODEX_API_KEY` and `OPENAI_API_KEY` are kept
  from the CLI, which would grade on them ahead of the login. The version and the binary
  are read once, as for `claude-cli`, and the judge block's `invocation` records both the
  version and the flags. Each call runs from an empty directory of its own, the rubric in a
  file outside it passed as `-c model_instructions_file=…`, the request on stdin (`-`), with
  `--ignore-user-config --ignore-rules --ephemeral --skip-git-repo-check -s read-only`,
  `-c model_reasoning_effort` at the effort, and these off:
  `include_permissions_instructions`, `include_apps_instructions`,
  `include_collaboration_mode_instructions`, `include_environment_context`,
  `project_doc_max_bytes=0`, `agents.enabled`, `web_search="disabled"`,
  `skills.include_instructions`, `skills.bundled.enabled`, `cloud.skills.enabled`,
  `tools.experimental_request_user_input.enabled`, `tools.update_plan.enabled`, and the
  features `shell_tool unified_exec apps browser_use computer_use image_generation
  multi_agent plugins skill_search tool_suggest goals hooks code_mode_host code_mode
  in_app_browser personality remote_plugin workspace_dependencies shell_snapshot`.
  - What reaches the model, captured on codex-cli 0.146.0: the rubric as a developer
    message, the request as the user message, and the definitions of the code-mode `exec`
    and `wait` tools. The two tools come from the model's catalog entry
    (`tool_mode: code_mode_only`), which wins over the feature flags, so no switch removes
    them. Claude grades with `--tools ""`.
  - A turn whose stream shows a tool call (a command, an MCP call, a web search, any item
    that is not a message or reasoning) leaves the doc unjudged, and the run ends by
    printing how many did. On 0.146.0 a code-mode `exec` call leaves no item in the stream,
    so a grade made after one is not caught.
  - The stream names no model, so the judge block says `serving_model: unverified`. The one
    thing it does report, a notice that the request was rerouted to another model, leaves
    the doc unjudged.
  - `codex exec` has no output budget setting, so the judge block records no
    `max_output_tokens`.
  - The stream gives the plan's usage limit no type or code, only a message. Five turns
    failing in a row stop the run, with the grades made so far kept: rerun with `--resume`
    after the reset.
- `claude-api` sends `output_config.effort` and leaves out `temperature`, `top_p` and
  `top_k`, which current models reject, and `thinking`, since Opus 5.5 rejects it
  `disabled`, so the model thinks adaptively at the effort. It sends no server-side
  fallbacks, which would grade with a model the judge block does not name.

Every suite query carries `text`, the query as a user would type it (`climate change`,
`climate AND NOT politics`, or the phrase itself). `keyword` and `bm25` tokenize it,
`vector` and `hybrid` look its vector up by it, the same string the engines' query vector
comes from, and the LLM judge shows it to the model. `narrative` says what an article must be
about for each grade, for the llm and jev judges and `bench grade`. `description` only explains
the query to a reader. `bench pool` copies `text`
into each pool entry beside the description and refuses a query without one, and so does
`bench judge` for every strategy except `manual`. A text made only of stopwords (`The Who`)
has no term to grade: `keyword`, `bm25`, `hybrid` and the LLM judge leave that query
unjudged and fail the run, so give each query's text at least one word outside
`english.stop`. `bench grade` shows the text first, then the
query's narrative, description and filters, with each article's publisher domain beside its name and
each filter bound in UTC, the instant the judges compare.

`keyword` and `bm25` read query and document through one analysis chain: lowercase runs of
Unicode letters and digits of any length, so `US` and the `D` of `vitamin D` are terms, each
stemmed with Snowball English (Porter2), so `elections` matches `election`. The judges stem
with kljensen/snowball, which predates Snowball's 2023 undoubling change: it gives `added` →
`ad` where every engine gives `add` (`experiments/analysis-chains/recheck-2026-12`). Stopwords are Postgres 18's `english.stop`, kept verbatim in
`internal/bench/judgment/english.stop`: Snowball's 127-word English list, which holds the 33
words of Lucene's `_english_` that Elasticsearch and ParadeDB stop. A stopword is never a
term of the query or of a document, so it neither scores nor counts toward a document's bm25
length, and it blanks its position in the gate terms of both. The word is skipped, not its
stem, so `Downing` never matches the stopword `down`. A phrase made only of stopwords
(`will not`) has nothing to grade, as its `phraseto_tsquery` is empty.

Both apply the query's category as a gate before scoring. A `phrase` query grades 0 unless
one field holds its stemmed words at the phrase's positions. Gate terms are analysed as
Postgres analyses a phrase: a stopword leaves the phrase at either end, and inside it keeps
its position and matches any word, so `war of words` needs `war`, any one word, then
`words`, as `'war' <2> 'word'` does. The gate reads one field at a time, as Elasticsearch's
`match_phrase` and the native API's per-band `ts_filter` do. A Postgres phrase template must
match each field on its own to agree with the judge: one matched against a concatenated
tsvector (`title || ' ' || description`, or `search_vector`) also matches across a field
boundary, and those hits grade 0.

The judges split a word at every character that is not a letter or digit, so forms Postgres
18 keeps as one token are a known difference: floats (`52.6`), hosts (`others.Sivini`,
`pic.twitter.com`), file-like forms (`9/11`, `AR/VR`, `3/18/2018`), urls and emails, dotted
forms (`U.S.`, `No.10`), and a signed number after a hyphen (`COVID-19`, `F-35` and `G-20`
give Postgres `covid` and `-19`, `f` and `-35`, `g` and `-20`). A hyphenated compound of
words (`e-mail`) Postgres indexes whole beside its parts, which the judges hold too. The
suite load refuses a dotted form, a word joined to the next by a dot (`U.S.`, `No.10`,
`news.com`), in a `phrase` or `boolean` query's text, naming the query: write an initialism
without dots (`US`), anything else as separate words, or drop it.

A `boolean` query's text is parsed with `internal/token`'s grammar: `AND`, `OR`, `NOT` in any
case, parentheses, quoted phrases, `AND` between adjacent operands, `NOT` binding tighter
than `AND` and `AND` tighter than `OR`. A document for which the expression is false grades
0, and negated operands never score. An operand holding only stopwords drops out of the
expression, as `to_tsquery` drops a stopword. A single letter that is not a stopword stays a
term, as it does in Postgres and Elasticsearch: `vitamin D AND deficiency` needs the `d`. A
quoted operand is a phrase, read one field at a time like a `phrase` query; the native
boolean API matches it with `search_vector @@ to_tsquery`, across title, description and
content, and the hits that span a field boundary grade 0. Scoring ranks only the documents that pass,
and `bm25` still counts every pooled document in its term statistics. A boolean text that
does not parse fails the suite load, naming the query, so `bench validate` and `bench pool`
refuse it; in a pool written before, the judges leave that query unjudged, as they do a
query without terms. Elasticsearch's `query_string` reads lowercase operators as
terms, ORs adjacent terms, and applies no AND-before-OR precedence, so an Elasticsearch
boolean template matches the judge only with uppercase operators, an explicit `AND` or
`default_operator: AND`, and parentheses wherever it mixes operators.

A query that filters declares it engine-neutrally, and every engine's statement for it
applies the same filters:

```yaml
filters:
  publisher_domain: reuters.com
  published_after: 2024-01-01            # a date or an RFC 3339 time
  published_before: 2024-07-01T00:00:00Z
```

`publisher_domain` is the lowercase eTLD+1 an article's url derives to (`reuters.com`, never
`www.reuters.com` or `uk.reuters.com`); any other spelling fails the suite load, naming the
query. `published_after` admits an article published at or after it and `published_before`
one published strictly before it, so consecutive ranges neither overlap nor leave a gap; an
article without a publication date fails either, as a comparison against a NULL
`published_at` does. Engine templates must compare the same way to agree with the judges:
`published_at >= $after AND published_at < $before` in Postgres, `gte` and `lt` in an
Elasticsearch `range`. `bench pool` copies the
filters into the pool entry, and `keyword` and `bm25` grade an article that violates one 0,
the same gate as the category's. `vector` and `hybrid` do not read them.

`vector` grades the semantic track as recall against exact search. Every vector engine
searches the same model's vectors, so the question is how much of exact search's top N each
engine finds, N the spec's largest `metrics.k_values` (the loader's default when it sets none).
The judge grades the N pooled documents nearest the query by cosine 3, ties broken by the
lower id, and every other pooled document 0; it reads the whole pool of a query at once, and
its judge block records N as `relevant_depth`, so `--resume` refuses a file graded at another
depth and `bench run` refuses to score it at a K deeper than N. The semantic track pools the exact pgvector arm at depth ≥ N, so the pool's top N is
the exact top N, and `R@N` in the report is recall@N against exact search. A pooled document
without a stored vector stays unjudged. `hybrid` keeps its graded fusion.

`bm25` divides a document's score by Σ (k1 + 1)·idf(t) over the query's scoring terms, the
bound each term's contribution stays under, so the norm lies in [0, 1) and a grade depends on
the query and the pool's term statistics (N, df, avgdl), never on another document's score:
adding an engine to the pool does not regrade what the others found. At average length a
document holding every term tf times has the norm tf/(tf + k1) with k1 = 1.5, so the grades
are pinned as

| norm   | grade | anchor case at average length              |
|--------|-------|--------------------------------------------|
| ≥ 0.50 | 3     | every term twice: 0.57                     |
| ≥ 0.30 | 2     | every term once: 0.40                      |
| ≥ 0.15 | 1     | one of two equally rare terms once: 0.20   |
| < 0.15 | 0     | one of three equally rare terms once: 0.13 |

These judges cross-check the LLM judge, and three of their limits are disclosed rather than
fixed:

- Every scoring term counts toward the bm25 bound, `OR` alternatives included, so `OR`
  queries grade lower: at average length a document holding one of two equally rare
  alternatives once normalises to 0.20, against 0.40 for one holding both.
- `hybrid`'s text half is still the bm25 score divided by the pool's best, with hybrid's own
  thresholds, so adding an engine to the pool can still regrade a hybrid document.
- `hybrid` applies no phrase or boolean gate, and scores every word of a boolean text,
  negated ones included.

`vector`/`hybrid` are storage-agnostic: document vectors are read from a
`storage.VectorStore` (Postgres `article_embeddings` today, ES later — PG takes
precedence), and they never re-embed documents. Configure with `--pg`/`PG_CONNECTION_STRING`.
`judge`, `validate`, `pool` and `run` all take query vectors from the track's package when
it has one, from Ollama otherwise (`--embedding-base`/`EMBEDDING_BASE_URL`, + optional
`EMBEDDING_MODEL`); vector queries get them as the reserved `query_vector` arg. `bm25` computes
term statistics over each query's candidate pool, so it runs with no external
services.

File convention: `trec/annotations.<strategy>.yaml`, `trec/qrels.<strategy>.tsv`.

## Schema v1

Every produced artifact carries `schema_version: 1` and a `meta:` block. The meta block records `run_id`, `tool`, `generated_at`, and artifact-specific provenance (spec_id, strategy, judge_model, judge_prompt_version, sources).

Loading any artifact without `schema_version: 1` is a hard error — there is no silent tolerance.

## Command reference

### `bench init <name>`

Scaffolds `tracks/<name>/` with `spec.yaml`, `suite.yaml`, `trec/`, `reports/`, and `README.md`.

### `bench validate [<name>]`

Dry-runs every query through every engine using the engine's native validation endpoint: PostgreSQL `EXPLAIN` with the ordered args, and for Elasticsearch `_validate/query` on the body, rendered first with `_render/template` when the query is a search template. Reports per-query pass/fail with colored status. No documents are written; the search templates are stored, as they are before `pool` and `run`.

`--match-counts` then counts each job engine's whole match set per query; see [Conformance](#conformance).

For `semantic`/`hybrid` kinds it first requires an embedder (fails fast if `EMBEDDING_BASE_URL` is unset) and embeds each query for real, so dimension mismatches surface here. It also warns when the declared `kind` and the queries' use of `query_vector` disagree.

### `bench pool [<name>] [--depth N] [--concurrency N]`

Runs every query once per engine, however many jobs on the suite run it (a failed execution is tried again by the next job that has it), `--concurrency` executions at a time (default 4), gathers the top-N results per engine, deduplicates by doc ID, and writes `trec/pool.yaml`. Default depth is from `spec.defaults.pool_depth`.

Each pool entry records, under `request_digests`, a sha256 per engine of the request that engine was sent: the statement or body, its args, its params (the query vector included) and a stored template's source. The stored template's id is left out. Warmup, iterations, timeout and K are not part of a request, so changing them needs no re-pool.

### `bench judge [<name>] --strategy <S>`

Grades every `(query, doc)` pair in the pool using the chosen strategy. Output: `trec/annotations.<S>.yaml`, with `graded_count` and `unjudged_count` in its meta block. The command writes the file and then exits non-zero when any pooled doc is left unjudged (`manual` excepted).

The meta block also lists the file's `sessions`, the first run and each `--resume`: when it started and ended, the CLI version for `claude-cli` and `codex-cli`, and how many grades it added. A set graded over several runs mixes days, and the same judge drifted between days ([experiments/judge-route](../experiments/judge-route/README.md)). `bench show judgments` prints them; a run without `--resume` starts the list over.

Key flags:
- `--resume`: skip docs already graded (errors naming each field of the judge block that changed). `bm25`, `vector` and `hybrid` skip only fully graded queries and regrade any other query whole, since they grade the whole pool at once
- `--model M`: the LLM judge's model, a full id or `haiku`, `sonnet`, `opus`, `fable` (default `claude-sonnet-5-5`; `haiku` for cheap trial runs). For `codex-cli`, a Codex model id such as `gpt-5.6-luna`, with no default. For `jev`, a pinned `jev-<major>.<minor>.<patch>` (default `jev-1.14.0`)
- `--effort E`: the LLM judge's effort, `low` (default), `medium`, `high`, `xhigh` or `max`; `codex-cli` takes the levels its catalog lists for the model
- `--provider P`: the LLM judge's endpoint, `claude-cli` (default), `claude-api` or `codex-cli`. Any other strategy refuses it
- `--cli-binary PATH`: the `claude` or `codex` binary, when it is not the one on `PATH`
- `--concurrency N`: parallel Grade calls, for the judges that grade one doc per request
- `--allow-unjudged`: exit 0 even when some pooled docs are left unjudged. A query with no usable terms still fails the run
- `--force`: for `manual` only, rewrite the placeholders from scratch. Without it, `manual` keeps every existing hand grade, adds `-1` placeholders for new pool docs, and refuses a file another judge wrote
- `--carry-over <annotations> --carry-over-pool <pool>`: after a re-pool, reuse the old grades and grade only new docs. A grade is reused when the judge and the query's text, category and filters are unchanged. A pool records the canonical package its engines had loaded under `meta.canonical`, and carry-over refuses when the two pools' hashes differ. Take the old pool from git (`git show <commit>:<track>/trec/pool.yaml`). `bm25`, `vector` and `hybrid` refuse it. The new file records where its grades came from under `carried_over`
- `--api-base URL`: the API `claude-api` or `jev` calls (defaults `https://api.anthropic.com`, `https://api.typesafe.ai`)

`--strategy jev` grades with TypeSafe's Jev (`POST /v1/systemone`), a non-Anthropic cross-judge of the LLM judge, so it must grade exactly what the LLM judge graded:

- `bench` loads `cmd/bench/.env` at startup, a path relative to the working directory, so run it from the repo root or name the file in `ENV_PATHS` (copy `cmd/bench/.env.example`; a variable already set wins). Each vendor reads its own key from the environment, `TYPESAFE_API_KEY` for jev and `ANTHROPIC_API_KEY` for `claude-api`; without it the run fails before anything is graded. The file holds no `ANTHROPIC_API_KEY`: `claude -p` inherits the environment and would bill the API instead of the claude.ai login.
- The model is pinned: `jev-1.14.0` unless `--model` names another `jev-<major>.<minor>.<patch>`. `jev-latest`, `jev-preview` and claude ids are refused. A reply naming any other model leaves the doc unjudged, since the judge block names the pin.
- Jev sees what the LLM judge sees. The phrase, boolean and filter gates run first, and a doc they refuse grades 0 without a request. The request's `state` is the article as the LLM prompt shows it, content cut at `judging.content_runes`, and its one `score` question carries the query text, its narrative, the constraint note and the four levels 0 to 3.
- The grade is the most probable level, a tie going to the lower grade, as the instructions ask; never the rounded `score`. Probabilities that are not one per level 0 to 3, each between 0 and 1 and summing to 1 within 0.05, leave the doc unjudged.
- The judge block records `model`, `rubric_version` (the question's wording and the grade rule), `gate_version` and, in `invocation`, the endpoint and model.
- A 408, 429 or 5xx, or a request that got no response, is retried through `pkg/resilience`: 5 attempts, waiting what `Retry-After` asks (seconds or an HTTP date), else 0.5 s doubling up to 5 s less up to 25% jitter. Each attempt times out after 30 s. Any other status fails the doc with its status, body and `x-typesafe-request-id`, and `--resume` retries it.
- Jev is not deterministic: the same request can return other probabilities, so a rerun may grade a borderline doc differently. The same doc always sends the same bytes.

### `bench grade [<name>] --against <S|path> [--sample N] [--seed S] [--pg <dsn>]`

Grades pool pairs by hand into `trec/annotations.manual.yaml`, sampled from the `--against` judge's grades. It creates or merges the manual file as `bench judge --strategy manual` does, so hand grades are kept per (query, doc) across re-pools, and it refuses an `--against` file graded against another pool.

Each screen shows progress, the query from the pool and its narrative from the suite, and the article's title, publisher, date, description and content up to `judging.content_runes` (whole when the spec sets none), cut where the judges cut it and shown on one line (from Postgres, `--pg` / `PG_CONNECTION_STRING`). The manual file records that cut as `content_runes`, and the command refuses an llm or jev `--against` judge, or hand grades already in the file, read at another cut. The judge's grade and the engines that retrieved the doc are not shown. Answer `0`–`3`, `s` to skip, `u` to undo the last grade, `q` to quit. Each grade is saved before the next pair shows, so rerunning the command resumes.

- `--sample N` — walk N pairs drawn from the pairs the judge graded, an equal share per judge grade; a grade with fewer pairs than its share gives the shortfall to the others. Without it, every ungraded pool pair is walked
- `--seed S` — fixes the sample and the order of docs within each query (default 1). The same pool, judge file and seed give the same walk every session; pairs already graded by hand are skipped

A session ends with progress only (`graded 37 of 150; rerun to continue`), never the agreement: seeing the judge's grades for the pairs just graded would calibrate the rest of the sample. Once the walk is graded, the hand grades are the `manual` judgment set, and `bench diff judgments <name> --judgments manual,<S> --reference manual` measures the agreement over the pairs graded in both: their count, exact agreement, Cohen's κ and the 4×4 table of hand grade against judge grade. A sampled κ weights high grades more than the pool does, because each grade gets an equal share.

### `bench run [<name>] [--judgments <S|path>] [--jobs <name,...>]`

Executes the suite against all engines, computes IR metrics and latency, prints a styled table with per-engine NDCG/MAP/MRR/Bpref + latency percentiles + statistical significance, then writes `reports/<run_id>.json`.

The report is always written. A run fails, exits non-zero and leaves `reports/latest.json` alone when:
- a (query, engine) execution errored
- a (query, engine) cell ranked differently in a later measured iteration than in the first; the error names the cells and the iterations (`fts:q07/es (iteration 2, 3)`). A deterministic engine returns the same ranking every time, so a difference is an unstable tie or a corpus that changed under the run. The rankings are compared as stored: cut at the pool depth, or whole in a `--latency-only` run
- it measured a (query, engine) cell the pool dropped (`bench pool --allow-partial`)
- it ran a query the pool holds no entry for
- it measured an engine the pool never saw
- a (query, engine) cell's request differs from the one the pool recorded, or the pool records none, as after editing a template, a declared param or a query's params; the error names the cells (`q07/pg`). `--latency-only` skips this check
- a query's `text`, `category` or `filters` differ from its pool entry, which is what the judges graded; the error names the queries. Editing only a description passes. `--latency-only` skips this check
- the judgments leave pooled docs unjudged
- an engine ranks a doc with no grade within the pool depth (`meta.pool_depth`). With requests unchanged this happens only when the corpus changed or a rank tie broke differently; the error counts the docs and names the cells

`latest.json` also stays put, with exit 0, unless the run took every spec job at the spec's warmup, iterations and K, from the track's own `spec.yaml` and `spec.defaults.judgments`. Every reason a run is not the track's result is listed under `settings.incomplete` in its report.

Judgments resolution order:
1. `--judgments <strategy|path>` (CLI flag)
2. `spec.defaults.judgments` (per-track default; a relative path starts at the spec file's folder, like the spec's suite paths)
3. None → the run fails before measuring anything

A suite query without `text` fails the run before measuring, as it fails `bench pool`; the
run reads the suites once, before measuring, so editing one mid-run changes nothing. A
judgments file that does not exist fails the run the same way, as do judgments whose `pool_run_id` is not the current pool's `run_id`, and an engine whose load record names another canonical `resource_hash` than the pool's `meta.canonical`; the error lists each such engine and its package. When the pool or an engine records no canonical package, or an engine's index could not be read, the run warns and goes on, as carry-over does. Judgments from the `vector` judge fail the run when it would score at a K deeper than their `relevant_depth`. `--latency-only` skips that check: it measures latency without judgments; its report is marked `settings.latency_only` and never becomes `latest.json`. A report's `provenance.unjudged_count` is the number of pooled docs the run found ungraded, not the judge's own count. `provenance.pool_run_id` and `provenance.judgments_run_id` name the pool and the judgments it scored against. When the judgments reused grades through `bench judge --carry-over`, `provenance.carried_over` names the judgments and pool they came from and how many there were.

Flags:
- `--jobs pg,es` — run only the named job(s) from the spec (useful during development)
- `--k 3,5,10` — NDCG/P cut-off values; each must be positive, distinct and no deeper than the pool's `meta.pool_depth`, or the run fails before measuring. The spec loader holds `metrics.k_values` to the same rule against `defaults.pool_depth` when that is set
- `--warmup N`, `--iterations N` — override spec settings
- `--latency-only` — measure latency without judgments

Retrieval depth is the suite's own `limit` param (or ES `size`); there is no run flag for it. Every ranking is cut at the pool's `meta.pool_depth` before it is scored and stored, so MAP and bpref count only docs the pool could have judged, and the run files `bench export --format run` writes hold the rankings bench scored. A `--latency-only` run keeps the rankings whole.

Elapsed time is printed after the results table.

#### Measurement

Every engine is measured under the same rules, so a latency or a failure means the same thing whichever engine produced it.

Each execution, warmup and measured alike, runs under one deadline: `runs.query_timeout` in the spec, 30 s when unset, for every engine type. The runner sets it and no engine client carries a timeout of its own, so a postgres query that runs past it fails the same way an elasticsearch one does. Each report records it as `settings.query_timeout`. Storing the suite's search templates on an engine is bounded by the same deadline. `bench validate` checks each query under the same deadline. Elasticsearch calls made with no deadline, such as the corpus count, stop at the 30 s default.

```yaml
runs:
  warmup: 1
  iterations: 3
  query_timeout: 30s
```

`bench pool` keeps at most `--concurrency` executions in flight (default 4) across a job's queries and engines, and they may all land on one postgres engine. Waiting for a pool connection counts against the deadline, so a postgres engine queues there only when `--concurrency` exceeds its `pool_max_conns` (pgx default: 4 or the CPU count, whichever is larger); otherwise a pool timeout means the query itself ran past `query_timeout`.

The clock covers sending the query and receiving the whole result. For postgres that means reading every row; for elasticsearch and the API it means reading the full response body. Decoding the result into document ids happens after the clock stops, on every engine.

One failed measured iteration fails the query with that iteration's error, so a timeout can never vanish from p95, p99 and max behind the iterations that succeeded. A failed warmup does not fail the query; it is logged with the query and the engine.

Elasticsearch also reports the time it spent on each search, `took`, in whole milliseconds, without the transport or the client decoding the response. The runner keeps it for every measured iteration beside the client latency, and the report gives its p50, p95, p99 and mean as the server time (`ServerLatency`) of every engine that reports one, over the same queries as the client latency. A search under a millisecond reads 0. Postgres and the API report none, so they have no server time rather than an invented one.

Every engine ships the same payload: document ids only. Postgres templates `SELECT id`, so elasticsearch templates set `"_source": false`. Without it each hit carries the full article and its 512-dim embedding, and a `size: 100` search times shipping a hundred articles against postgres shipping a hundred ids. The executor reads the id from `hit._id`, which the indexer sets to the article id, and falls back to `_source.id` only when `_id` is not a UUID.

```json
{"query": {"multi_match": {"query": "{{terms}}", "fields": ["title^3", "description^2", "content"]}}, "size": 100, "_source": false, "track_total_hits": false}
```

Every engine in a job answers every query of its suite. If an engine has no block for one of them (its own, or the one its `queries_from` names), `bench validate`, `bench pool` and `bench run` reject the track when its suites load, before any template is stored or query runs, and name the query and the engine.

Measured elasticsearch templates should set `"track_total_hits": false` until its cost has been measured. By default elasticsearch counts matches up to 10,000 to fill `hits.total`, which delays its early termination of a top-k search, while postgres reports no total at all. Leaving it on makes elasticsearch do work postgres does not, by an amount nobody has sized yet. With it off, elasticsearch omits `hits.total` and `corpus_matches` is left empty for those queries.

#### Engine order

`bench run` measures one execution at a time and interleaves a query's engines. For each query it first runs every engine's `runs.warmup` executions, then measured iteration 1 on every engine, then iteration 2, and so on through `runs.iterations`, so a slow stretch of the host spreads over the engines instead of landing on whichever runs first. Each pass, warmup or measured, runs the engines in a random permutation drawn from the run's seed, the query id and the pass. The seed is drawn per run and recorded as `settings.seed`, so the order of every pass can be drawn again from the report. A fusion engine is one execution like any other, its legs running back to back inside it. A cell that fails an iteration stops there, as above, while the other engines carry on. `bench pool` keeps running engines side by side.

Reports whose `settings.seed` is 0 ran each engine's warmup and iterations back to back, in whatever order the Go scheduler picked, which put the last-declared engine first for nearly every query, so their latency carries another position bias than reports made since.

Each per-query entry keeps its cell's latency over every iteration under `Latency`, `median` included, and engine latency is p50 to p99 over every sample of the queries every engine answered.

#### Index provenance

Before the first query, `bench run` reads from each live engine how it indexed the corpus and records it under `environment.engines.<name>.index` in the report. It also fills `version`.

| Engine        | Recorded                                                                                                                                                                                                                                        |
|---------------|-------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| postgres      | `server_version`, which is `version()`; every installed extension with its version; `indexdef` and `reloptions` of every index on `articles` and `article_embeddings`; the live value of each `connection_settings` entry |
| elasticsearch | the version from `GET /`; the concrete index the spec's `index` resolves to; its `settings.index.analysis`; analyzer, `index_options`, dims and similarity of every text and `dense_vector` field                                                      |
| fusion        | `fusion.legs`: the leg engines it fuses, in leg order; a fusion engine has no index of its own                                                                                                                                                         |

Both families also record the engine's latest corpus load record, and `bench diff runs` names a change in its canonical version or `resource_hash`, embeddings version or model tag.

Provenance is metadata, so a failed read does not fail the run by itself: it prints a warning and the block carries `error` instead. An engine that declares `embedding_model` still fails the model check, since what it loaded is unknown. An `api` engine cannot describe its index, so its block carries only that error. Reports written before provenance was recorded have no `index` block and still load.

#### Engine environment

The same read records what each engine ran with, in the same block, each fact once:

| Engine        | Recorded                                                                                                                                                                                                                                                                                                 |
|---------------|----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| postgres      | `settings`: each `connection_settings` entry as `SHOW` reads it back once applied, so `8192kB` reads `8MB`; `server_settings`: every other `pg_settings` row whose `source` is not `default` (name, setting, unit, source), so a `-c` flag reads `command line`; `cgroup_limits`: the container's `cpu.max` and `memory.max`, read through `pg_read_file` |
| elasticsearch | `nodes`: each node's heap max and cgroup memory limit, from `_nodes/stats/os,jvm`                                                                                                                                                                                                                       |

A read of the server settings, cgroup limits or node stats that fails, as `pg_read_file` does for a role that may not read server files, is listed under `unreadable` with its error, and the rest of the block stands.

`bench show report` prints one line per engine summarising the block. `bench diff runs` lists every provenance field that differs between the two runs before the metric deltas: each setting, extension, index, limit and node. The analysis block is compared as one field and shown as a digest.

### `bench export [<name>] --format <F>`

| Format               | Output                  | Description                                                                          |
|----------------------|-------------------------|--------------------------------------------------------------------------------------|
| `qrels`              | `trec/qrels.<S>.tsv`    | TREC qrels TSV for `trec_eval`, R, pytrec_eval                                       |
| `html`               | `reports/<run_id>.html` | Self-contained HTML with sortable tables, SVG charts, significance table, provenance |
| `markdown`           | `reports/<run_id>.md`   | GitHub-Flavored Markdown tables for thesis writing and PRs                           |
| `run`                | `reports/<run_id>.run/` | TREC run files, one per job and engine (`<job>.<engine>.run`), for `trec_eval`        |

Examples:
```bash
bench export tracks/cc-news/fts --format qrels
bench export tracks/cc-news/fts --format qrels --judgments claude-cli
bench export tracks/cc-news/fts --format html
bench export tracks/cc-news/fts --format markdown
bench export tracks/cc-news/fts --format markdown --output /tmp/results.md
```

### `bench status [<name>]`

Prints a one-glance dashboard showing which artifacts exist, when they were last generated, and what the natural next step is — like `git status` for the pipeline.

### `bench diff runs [<name>]`

Compares the report `latest.json` points at with the newest earlier complete report: judged metrics, no failed queries and nothing in `settings.incomplete`. When no earlier report qualifies, it warns and falls back to the newest earlier one. It warns when the judge, relevance threshold or judgments file differ, lists the index provenance fields that changed, then shows per-engine metric deltas (NDCG, MAP, MRR, latency) and per-query NDCG regressions sorted by magnitude. NDCG is compared at the largest K both runs computed. Pass `--before` / `--after` to compare specific runs, each a run ID or a report path.

`bench diff` itself takes no track: `bench diff <name>` fails and names `runs` and `judgments`.

### `bench diff judgments [<name>] --judgments <[label=]set,...>`

Measures how alike two or more judgment sets grade the same (query, doc) pairs. It reads committed files only and writes nothing but `--output`.

```bash
bench diff judgments tracks/cc-news/fts --judgments sonnet=claude-cli,jev
bench diff judgments tracks/cc-news/fts --reference opus \
  --judgments sonnet=claude-cli,jev,opus=tracks/cc-news/fts/trec/cross-judge/annotations.opus.yaml
```

Each entry is a set name or an annotations path, resolved as `bench run --judgments` resolves it, with an optional `label=` in front. Without a label a set goes by its judge block's `model`, or by its `strategy` when it has no model (`keyword`, `bm25`). Two sets under one label fail, naming both files; label one of them.

Sets are aligned on `(query_id, doc_id)` alone. `pool_run_id` and `pool_ref` are never compared, since a sample is pooled on its own and its run id never equals the full pool's. Grades outside 0 to 3, such as `manual`'s `-1`, are dropped, and every statistic covers only the pairs every set graded. The output prints that n, so a sample beside a full pool is measured over the sample. Sets with no pair in common fail. Relevant means a grade at or above the spec's `metrics.relevance_threshold`.

| Column | Meaning |
|---|---|
| Grade 0 to 3 | how many common pairs each set gave each grade |
| n | the pairs both sets of the pair graded |
| Exact | share of pairs graded the same |
| Within 1 | share whose grades differ by at most one |
| Relevant | share both sets put on the same side of the threshold |
| Quadratic κ | Cohen's κ weighted by the squared grade distance over the whole 0 to 3 scale |
| Binary κ | Cohen's κ on relevant against not relevant |

Each κ has a 95% percentile bootstrap interval over 1,000 resamples of the queries, drawn with replacement. Queries are resampled rather than pairs because one query's docs are not independent. `--seed` (default 1) fixes the resamples, so the same files and seed print the same bytes. A κ is undefined when both sets give one grade throughout; it prints `n/a`, and `null` in the JSON.

- `--reference R`: for each other set, its 4×4 table against R (rows are R's grades), how many of R's irrelevant pairs it graded relevant and how many of R's relevant pairs it graded irrelevant, and the pairwise table per query category, which comes from the track's pool
- `--pg <dsn>`: re-runs the judges' phrase, boolean and filter gate on the articles and reports the agreement twice, over all common pairs and over the pairs the gate admits. Every gated judge grades a doc the gate refuses 0 without a model seeing it, and those zeros inflate agreement. Without `--pg` only the first is printed, with a line saying gated zeros are included. Postgres is only read
- `--pairs`: one row per common pair whose grades span at least `--min-gap` (default 2), widest span first, then by query and doc, with each set's grade and, with `--pg`, the article's title
- `--report <path|latest>`: rescores a run report under each set, below. `latest` is the track's `reports/latest.json`
- `--output <path>`: writes the results as JSON with `schema_version: 1` and a `meta` block whose `sources` name each judgment file's path and `run_id`, and the rescored report's run id

`--report` reproduces the report before it rescores it, because a stored value its own judgments cannot give back was computed some other way. The set whose `run_id` is the report's `judgments_run_id` must be among `--judgments`. Each metric is recomputed from the stored rankings at the spec's `k_values` and threshold, and a metric that differs from the stored value for any (job, query, engine) is left out, with the first cell that differed. A set rescores only when it graded every doc in each ranking's top `max(k_values)`; a sample set does not, and is refused by name. Per job, the command prints each engine's mean under each set, the engine order with ties shown as `=`, and Kendall's τ-b between each set's means and the reference's (`--reference`, else the first entry). With a handful of engines τ-b moves in coarse steps, so read the orders too. Means are rounded to 1e-12 first, so equal means tie however they were summed.

### `bench show <subcommand> [<name>|path]`

Pretty-prints a one-page summary of any artifact:

| Subcommand | Reads |
|-----------|-------|
| `show spec` | `spec.yaml` |
| `show pool` | `trec/pool.yaml` |
| `show judgments [--judgments S]` | `trec/annotations.<S>.yaml` |
| `show report` | `reports/latest.json` → actual report |

### `bench clean [<name>] [--keep N]`

Removes old JSON, HTML, and Markdown files from `reports/`, keeping the `--keep` most-recent (default 5). `latest.json` is never deleted, and neither is the JSON report it points at. Of the JSON reports, complete runs fill the remaining slots before incomplete ones (failed, partial or latency-only), so those go first. HTML and Markdown exports keep only the `--keep` newest, even the latest run's export. A deleted report takes its `reports/<run_id>.run/` run files with it.

```bash
bench clean tracks/cc-news/fts            # keep 5 most recent
bench clean tracks/cc-news/fts --keep 2
bench clean tracks/cc-news/fts --dry-run  # show what would be deleted
```

## Metrics

Metrics are computed per query, then averaged over the job's judged query set: every query with grades. A query an engine failed, or had no block for, scores 0 for that engine, as `trec_eval -c` does, so every engine in a job shares one denominator. Unjudged retrieved docs count as non-relevant.

| Metric   | Description                                                                                  |
|----------|----------------------------------------------------------------------------------------------|
| `NDCG@k (gain rel)` | trec_eval's `ndcg_cut`: gain `rel`, every grade above 0, whatever `relevance_threshold` is. The main number |
| `Novelty NDCG@10 (gain rel)` | `NDCG@10 (gain rel)` with each duplicate group counted once (Fröbe et al., ECIR 2020): only the first-ranked document of a group gains, whatever its grade, and the ideal ranking holds one document per group at the group's highest grade. Only with `metrics.duplicate_groups` |
| `NDCG@k` | The bench's own Normalized Discounted Cumulative Gain, gain `2^rel-1`, over grades at or above `relevance_threshold` |
| `P@k`    | Precision at k                                                                               |
| `R@k`    | Recall at k                                                                                  |
| `F1@k`   | Harmonic mean of P@k and R@k                                                                 |
| `MAP`    | Mean Average Precision                                                                       |
| `MRR`    | Mean Reciprocal Rank                                                                         |
| `Bpref`  | Binary preference, each relevant doc scoring `1 - min(nonrel above, R) / min(R, N)` as in trec_eval |

`Coverage@K` is the share of each engine's retrieved docs within the largest K, over the judged queries, that carry a grade. A low value means the pool missed what the engine returns and its scores undercount.

Latency (min/p50/p75/p90/p95/p99/max/mean/stddev) covers only the queries every engine in the job answered; `LatencyExcludedQueries` counts the rest. The server time covers the same queries.

Each report records every (query, engine) ranking, so `trec_eval` can reproduce its MAP, P@k and linear-gain NDCG:

```bash
bench export <track> --format qrels --judgments <S>
bench export <track> --format run
trec_eval -c -l <relevance_threshold> -m map -m P.5,10 -m ndcg_cut.5,10 trec/qrels.<S>.tsv reports/<run_id>.run/<job>.<engine>.run
```

The qrels must hold exactly the job's queries: `-c` averages over every qrels topic, so a topic the job never ran counts as a zero. Filter the qrels to the suite's query ids before running `trec_eval`. Engines return no scores, so run-file scores are derived from rank. `ndcg_cut` matches the `gain rel` column and ignores `-l`; the `2^rel-1` NDCG has no stock trec_eval measure.

### Statistics

The analysis plan was fixed before the runs it scores, so neither the tested metric nor the margin could be picked after seeing a result. Its constants are not settings; every report records them under `analysis`: `tested_metric`, `permutation_flips`, `permutation_seed`, `alpha`, `power`, `equivalence_margin` and `equivalence_confidence`.

`NDCG@10 (gain rel)` is the only metric tested. The bench's own NDCG, MAP, MRR, P, R and Bpref are shown and never tested; MRR looks at the first relevant hit only, too coarse for these tests. Within a job every engine pair is tested on the per-query differences A − B over the judged queries, a failed or missing cell scoring 0:

- **Paired permutation test**, the main test. Each of 100,000 draws flips every query's sign at random, and p is the share of draws, the observed assignment counted once, whose mean is at least as far from zero as the observed mean: `(b + 1) / (100,000 + 1)`, two-sided. The draws come from PCG seeded with `analysis.permutation_seed`, 20261122, restarted for each pair, so a pair's p depends on its differences alone and the same results give the same p. Differences are rounded to the 1e-12 grid first, so a draw that ties the observed gap is counted. The p matches exact enumeration of all 2ⁿ flips within the Monte Carlo error, about 0.0016 at p = 0.5.
- **Wilcoxon signed-rank**, a second column on the same differences. Differences are rounded to 1e-12 before zeros are dropped and ranks assigned. The p-value is exact for up to 50 untied pairs, otherwise the normal approximation with tie and continuity correction. They match `scipy.stats.wilcoxon(d, method="exact")` and `scipy.stats.wilcoxon(d, method="approx", correction=True)` respectively, on the rounded differences `d`; a plain `wilcoxon(d)` goes exact even with ties and skips the correction, so it differs. A pair with fewer than 4 non-zero differences is untestable: it stays in the table with `Untestable` set and `P` = 1, so it still counts in its Holm family.
- **Holm.** The permutation p-values and the Wilcoxon p-values are each Holm-adjusted across the job's engine pairs, as two families. Reports keep each raw p next to its adjusted one (`PermutationP` and `PermutationAdjustedP`, `P` and `AdjustedP`), and `*` (p<0.05) / `**` (p<0.01) mark the adjusted permutation p.
- **Δ A−B [95% CI]** is the mean of the differences with its 95% percentile bootstrap interval: 10,000 resamples of the queries, percentiles interpolated as `numpy.percentile` does. It matches `scipy.stats.bootstrap((d,), np.mean, method="percentile", n_resamples=10000)` within resampling noise. The resampler is seeded from the two cells, so regenerating a report gives the same interval. The interval is unadjusted, while the stars come from the Holm-adjusted p, so an interval clear of zero can sit beside `ns`.
- **Equivalence (TOST).** Not significant is not on par: with 30 queries a 0.03 gap usually reads `ns` because the test cannot tell. Two one-sided t-tests at α = 0.05 are read as the 90% Student t interval of the mean difference, `mean ± t(0.95, n−1) · sd / √n` (`EquivalenceInterval`). A pair is on par (`OnPar`) only when that interval lies inside ±0.05, the fixed margin; it is not on par whether the interval straddles the margin or lies beyond it.
- **Sensitivity.** `MinimumDetectableGap` is the smallest true gap the pair's queries detect with a two-sided paired t-test at α = 0.05 and power 0.8: `(t(0.975, n−1) + t(0.8, n−1)) · sd / √n`. A job's `Sensitivity` is its least sensitive pair, the largest gap, printed under the tests: every pair detects a gap that large.

A job is one Holm family over the queries it runs. A job with `origin:` ([Query origin](#query-origin)) tests the same engine pairs on that origin's queries alone, so a track with a job per origin beside a job over every query tests each pair three times, in three families, and nothing adjusts across them.

A pair with fewer than two queries has no interval and no detectable gap. A job whose K values leave out 10 is not tested, and the report says so.

Cross-job comparisons (`comparisons:` in the spec) are tested the same way on the judged queries both cells answered: a query either cell failed is left out, not scored 0, and `n` counts the queries kept. They are one Holm family of their own, apart from every job's, and print after the jobs. A comparison whose job did not run, as under `--jobs`, is skipped with a warning.

## Artifacts

All artifacts are self-attesting. A report's `provenance.sources` block records the exact paths of the spec, suite, pool, and judgments files used — you can reconstruct any run from the report alone.

Every path an artifact records is relative to the track directory: `meta.pool_ref` in a judgments file, and `provenance.pool_ref` and `provenance.sources` (spec, suites, pool, judgments) in a report. A file outside the track climbs out of it (`../shared/suite.yaml`), so a track folder copied elsewhere or cloned on another machine names the same files. A report's `pool_ref` is always the track's own pool, which the judgments were bound to by `pool_run_id`, never the path a judgments file recorded, so an older file's absolute path from another machine never reaches a report. A reader resolves a relative path against the track directory; an absolute path in an older artifact still reads as absolute.

For per-track documentation, see `tracks/<name>/README.md`.

## Track organisation

A track is **any folder** holding `spec.yaml` + `suite.yaml` + `trec/`. Nothing
above it is enforced — `bench` never assumes a `tracks/` directory — so how you
group tracks is your call. This repo uses one folder per dataset, one track per
(dataset × IR paradigm):

| Track                            | Paradigm                  | Engines                                   |
|----------------------------------|---------------------------|-------------------------------------------|
| `tracks/cc-news/fts`             | Full-text search          | native, ParadeDB, Tiger, Elasticsearch    |
| `tracks/cc-news/fuzzy`           | Fuzzy / approximate       | native, ParadeDB, Tiger, Elasticsearch    |
| `tracks/cc-news/semantic-hybrid` | Semantic and hybrid (RRF) | native, ParadeDB, Tiger, Elasticsearch    |

This decomposition ensures that pools and judgments are paradigm-specific (different query types, different relevance criteria) and that statistical comparisons are between equivalent systems.

### Track resolution & the track root

A track arg is an ordinary filesystem path:

1. **Absolute** — used as-is.
2. **Relative** — resolved against the track root (below).
3. **Glob** — fans out across every track-shaped match; `validate`, `pool`, `judge`, `run`, and `status` run once per matched track.
4. **Omitted** — walks up from the current directory to the nearest track folder, so `cd`-ing into a track and running `bench status` works.

`--track-root <dir>`, or `BENCH_TRACK_ROOT`, is where relative paths start. It
defaults to the current directory, so from the repo root:

```bash
bench run tracks/cc-news/fts
bench run 'tracks/cc-news/*'          # the whole dataset
```

Point it at a dataset folder and the same tracks get short names — it is pure
convenience, identical to `cd`-ing there:

```bash
export BENCH_TRACK_ROOT=tracks/cc-news
bench run fts
bench run '*'                                     # the whole dataset
```

When a path misses, the error names what it tried and, if a folder of that name
sits deeper, points at it — the usual sign the root is unset or too shallow.

Grouping is **explicit**: only a glob expands. A single path always means exactly one track — a directory of tracks never implicitly becomes a group. Glob mode forbids the single-track path overrides (`--spec`/`--pool`/`--output`). A per-track failure is logged and the run continues; the command exits non-zero listing the tracks that failed. Quote a glob so the shell doesn't expand it first.
