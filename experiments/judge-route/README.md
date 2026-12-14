# judge-route

Whether the route to the judge changes its grades. `claude-cli` grades through `claude -p` on a claude.ai login, which wraps the rubric in Claude Code's own context: an Agent SDK preamble, the account and environment, the model name and today's date. `claude-api` sends the rubric and the request alone. Both run `claude-sonnet-5-5` at effort low with prompt v4, the narratives and a 12,000-rune content cut.

The same 1,338 sample pairs (`trec/cross-judge/pool-sample.yaml` of each track, drawn by `scripts/cross_judge_sample.py`, seed 20261128) were graded three times:

| label | route | CLI version | graded |
|---|---|---|---|
| `cli-1128` | `claude-cli`, the final run's full-pool judgments | 2.1.332 | 2026-11-28 |
| `cli-1206` | `claude-cli` | 2.1.337 | 2026-12-06 |
| `api-1206` | `claude-api` | none | 2026-12-06, alongside `cli-1206` |

## Result

Binary κ, relevant at grade 2 or more:

| pair | fts | semantic-hybrid | fuzzy |
|---|---|---|---|
| `cli-1206` vs `api-1206`: route, same day | 0.919 | 0.945 | 0.918 |
| `cli-1128` vs `cli-1206`: same route, eight days apart | 0.807 | 0.847 | 0.875 |
| `cli-1128` vs `api-1206` | 0.838 | 0.847 | 0.902 |

- The wrapper does not move grades: graded the same day, the two routes agree at 0.92 to 0.95, closer than the same route eight days apart.
- Grades of the same judge drift between days. The 2026-11-28 set is the stricter one (fts grade 3: 169 against 185 and 188). The cause cannot be separated: the CLI version, the serving side and sampling all changed, so every judgment set records its CLI version and date, and each judge grades everything one comparison rests on in a single pass.

## Outputs

| file | what |
|---|---|
| `out/<track>.txt`, `out/<track>.json` | `bench diff judgments` against `api-1206`: grade counts, exact and within-one agreement, quadratic and binary κ with bootstrap intervals (seed 1), the confusion matrix, per-category agreement |
| `out/manifest.json` | sha256 of every input and output, and the bench commit |

## Reproduce

From the repository root, with native Postgres loaded (the gate re-reads articles):

```sh
for t in fts semantic-hybrid fuzzy; do
  T=tracks/cc-news/$t/trec
  bench diff judgments tracks/cc-news/$t \
    --judgments cli-1128=$T/annotations.claude-cli.yaml,cli-1206=$T/cross-judge/annotations.sonnet-cli-repeat.yaml,api-1206=$T/cross-judge/annotations.sonnet-api.yaml \
    --reference api-1206 --pg "$PG_CONNECTION_STRING" \
    --output experiments/judge-route/out/$t.json > experiments/judge-route/out/$t.txt
done
```

The two 2026-12-06 sets were graded with:

```sh
bench judge tracks/cc-news/$t --strategy llm --provider claude-cli --model sonnet --effort low \
  --pool $T/cross-judge/pool-sample.yaml --output $T/cross-judge/annotations.sonnet-cli-repeat.yaml
bench judge tracks/cc-news/$t --strategy llm --provider claude-api --model sonnet --effort low \
  --pool $T/cross-judge/pool-sample.yaml --output $T/cross-judge/annotations.sonnet-api.yaml
```
