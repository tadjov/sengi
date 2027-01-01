# Stemmer re-check, December 2026

Re-runs the stemmer claims of the analyzer experiment (`../report.md` finding 1, `../out/verification.md` F1.x)
on the engines the benchmark runs now: PostgreSQL 18.7, tiger (pg_textsearch 1.5.1 on PG 18.7), ParadeDB
pg_search 0.26.8 (PG 18.7) and Elasticsearch 9.5.5 (Lucene 10.5.1), each from the image digest
`docker-compose.yml` pins (`out/versions.txt`). Run 2026-12-14.

## Result

Elasticsearch now stems exactly like PostgreSQL, and ParadeDB moved away from both. PG, tiger and ES compile the
same `english.sbl` and agree on every vocabulary word. ParadeDB 0.26.8 replaced rust-stemmers with frostem, which
tracks Snowball main, so it carries the 2025 English changes: it differs from the other three on 114 of the
86,481 words of the current cc-news vocabulary, 0.188% of the df weight, and equals Snowball 3.2.1 on every word.

| claim | October 2026 (PG 18.1/18.4, ES 8.12.0, ParadeDB 0.21.5) | December 2026 (PG 18.7, ES 9.5.5, ParadeDB 0.26.8) | evidence |
|---|---|---|---|
| PG's Snowball English source | commit `d19326ac` (2025-02-19) | unchanged: the README pin and `stem_UTF_8_english.c` are byte-identical at `REL_18_1`, `REL_18_4` and `REL_18_7` | `out/sources.txt` |
| ES `snowball`'s source | Lucene 9.9.1 pins `d8cf01dd` (2020-11-11), without the 2023 undoubling change | Lucene 10.5.1 pins `34f3612e` (2024-03-27), with it; that `english.sbl` is byte-identical to PG's | `out/sources.txt` |
| ParadeDB `stemmer=english`'s source | rust-stemmers 1.2.0, English imported 2017, no release named | paradedb/tantivy `da0095c9` stems English with frostem 1.20260804.2 (crate checksum matches `Cargo.lock`), built from Snowball main `86f332d0` (2026-08-07), whose `english.sbl` equals releases 3.1.0 to 3.2.1 | `out/sources.txt` |
| tiger stems as PG | yes | yes: 0 words differ on either vocabulary; pg_textsearch 1.5.1 calls `to_tsvector_byid` when it builds and when it queries; 41 probe queries against a pg_textsearch index score exactly the rows sharing a PG lexeme | `out/agreement_*.md`, `out/probes.md` |
| PG vs ES | 10 words, 0.077% | 0 words on both vocabularies | `out/agreement_oct.md`, `out/agreement_v1.md` |
| PG vs ParadeDB | 10 words, 0.077% | 101 words, 0.184% (October vocabulary); 114 words, 0.188% (v1) | same |
| ES vs ParadeDB | 0 words | 101 words, 0.184%; 114 words, 0.188% | same |
| ES, ParadeDB and Snowball 2.2.0 are identical | yes | no: ParadeDB equals snowballstemmer 3.2.1 on every word, ES equals PG | same |
| Snowball 3.0 differs from PG / from ES | 84 / 94 words | 84 / 84 (October vocabulary); 95 / 95 (v1) | same |
| `added` | PG `add`; ES and ParadeDB `ad`; an ES query for `added` matches `ad` and `ads` | `add` on all four; the ES query for `added` matches `added`, `adding` and `add` only | `out/probes.md` |
| each engine against its October self, October vocabulary | | PG 18.1 → 18.7: 0 words; ES 8.12 → 9.5.5: the 10 undoubling words; ParadeDB 0.21.5 → 0.26.8: 111 words, 0.261% | `out/agreement_oct.md` |
| ParadeDB removes stopwords after stemming | yes | yes (`tokenizers/src/manager.rs` at v0.26.8): `willing`, `being`, `theirs` and `ifs` give nothing; ES gives `will`, `be`, `their`, `if` | `out/probes.md` |
| a possessive leaves a lone `s` on ParadeDB | seen on the live engine | yes: `Kushner's` and `Kushner’s` give `kushner` `s`, `it's` gives `s`; ES and PG give `kushner` for both and nothing for `it's` | `out/probes.md` |

Of the 114 words where ParadeDB differs on the v1 vocabulary, 94 come from the English changes of 2025-03 to
2025-05 that Snowball 3.0.0 shipped (`university` → `universiti`, `evening` kept, `organization` → `organiz`,
`emergency` → `emergenc`, `-ologist` → `-olog`, `paste`, `lateral`, `vying`) and 20 from the `inter` exception
of 2025-10-28 (`international` → `internat`, `internal` kept). The heaviest are `international` (df 873),
`university` (743) and `evening` (373). `out/agreement_v1.md` lists all 114.

## What was run

- `sources.sh` reads each engine's Snowball English source at its release tag with `gh api` and the frostem
  crate from crates.io.
- Two vocabularies. October: `../out/vocab.json` (87,372 words, gitignored, so only in the checkout that ran
  the experiment), stemmed again so old and new compare like for like. v1: `vocab.py` draws sample A from the
  canonical cc-news v1 package as `../scripts/sample.py` did (first 10,000 of a 50,000-row draw, seed 20261008,
  rows in file order; a missing field is empty) and keeps the lowercase ASCII-alphabetic lexemes of PG
  `simple`, weighted by document frequency over (article, field) units: 86,481 words
  (`out/vocab_v1.manifest.json`).
- `stems.py` feeds every word alone. PG and tiger: `ts_lexize` on a snowball English dictionary without a stop
  list, since the `english` config's `english_stem` returns nothing for its 127 stopwords. ParadeDB:
  `pdb.simple('stemmer=english')`. ES: `_analyze` with the `keyword` tokenizer and the `snowball` filter.
  `ref_stem.py` runs isolated snowballstemmer 3.0.1 and 3.2.1.
- `compare.py` scores pairs the way `../scripts/stem_eval.py` did. On the October vocabulary it also reads the
  stored October stems, and its calibration rows reproduce T1 (10 words, 0.077%; 84 words against PyStemmer
  3.0.0). No engine returned an empty or multi-token stem.
- `probes.py` runs the probe words through each chain as deployed: an ES index with the analysis settings of
  `internal/storage/es/document.go`, the ParadeDB cast of `db/migrations/paradedb/indexes.sql` (checked
  against a bm25 index built with it), and `english` on PG and tiger.

## Reproduce

From this folder, with Docker, `uv` and an authenticated `gh`:

```sh
./sources.sh > out/sources.txt
./containers.sh up pg tiger pdb es
./containers.sh versions > out/versions.txt
uv run python vocab.py <checkout>/datasets/cc-news/canonical/v1/datapackage.json
uv run python stems.py out/vocab_v1.json v1
uv run python stems.py <checkout>/experiments/analysis-chains/out/vocab.json oct
for v in 3.2.1 3.0.1; do
  for name in v1 oct; do
    vocab=out/vocab_v1.json; [ $name = oct ] && vocab=<checkout>/experiments/analysis-chains/out/vocab.json
    uv run --isolated --no-project --python 3.12 --with snowballstemmer==$v python ref_stem.py $vocab out/ref_${name}_snowballstemmer_$v.json
  done
done
uv run python compare.py v1 out/vocab_v1.json out/stems_v1.json out/ref_v1_snowballstemmer_3.2.1.json out/ref_v1_snowballstemmer_3.0.1.json
uv run python compare.py oct <checkout>/experiments/analysis-chains/out/vocab.json out/stems_oct.json \
  out/ref_oct_snowballstemmer_3.2.1.json out/ref_oct_snowballstemmer_3.0.1.json \
  --old <checkout>/experiments/analysis-chains/out/stems_engines.json <checkout>/experiments/analysis-chains/out/ref_pystemmer.json
uv run python probes.py
./containers.sh down
```

## Not checked

- The judges' stemmer, kljensen/snowball v0.10.0, was not run. `docs/bench.md` says it gives `added` → `ad`;
  if so, it now differs from all four engines on the undoubling words.
- Tokenization, stopword lists, the ParadeDB `unicode_words` chain and retrieval were not re-run.
