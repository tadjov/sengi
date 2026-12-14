# cross-judge-v2

How the final run's primary judge agrees with a second one. Every cc-news track was graded in full by `claude-sonnet-5-5` (prompt v4, with the query narratives); `claude-opus-5-5`, same prompt and settings, graded a sample of each pool drawn by `scripts/cross_judge_sample.py` (up to 4 documents per sonnet grade per query, filled to 14 a query, seed 20261128). The sample is stratified by sonnet's grade, so it over-represents the rarer grades; κ is computed on the sample as drawn.

## Outputs

| file | what |
|---|---|
| `out/<track>.txt`, `out/<track>.json` | `bench diff judgments` for fts, semantic-hybrid and fuzzy: grade counts, exact and within-one agreement, quadratic and binary κ with bootstrap intervals (seed 1), the confusion matrix, per-category agreement, and the same over the pairs the phrase, boolean and filter gate admits |
| `out/manifest.json` | sha256 of every input and output, and the bench commit |

## Reproduce

From the repository root, with the four engines loaded (the gate re-reads articles from native Postgres):

```sh
for t in fts semantic-hybrid fuzzy; do
  T=tracks/cc-news/$t/trec
  bench diff judgments tracks/cc-news/$t \
    --judgments sonnet=$T/annotations.claude-cli.yaml,opus=$T/cross-judge/annotations.opus.yaml \
    --reference opus --pg "$PG_CONNECTION_STRING" \
    --output experiments/cross-judge-v2/out/$t.json > experiments/cross-judge-v2/out/$t.txt
done
```
