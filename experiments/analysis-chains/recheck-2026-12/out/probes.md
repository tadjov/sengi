# Probe words through the deployed chains

Each probe analysed alone. ES: `english_analyzer` from `internal/storage/es/document.go` (standard, english_possessive, lowercase, `_english_` stop, snowball English). ParadeDB: `pdb.simple('stemmer=english', 'stopwords_language=english')` from `db/migrations/paradedb/indexes.sql`. PG and tiger: `english`, lexemes in token order (ts_debug; `{}` marks a token the stopword list removed).

ParadeDB cast against its bm25 index: 33 terms checked, 0 mismatches. Each probe as a query against a pg_textsearch index (`text_config = 'english'`) over the probes: 41 queries, 0 scoring other rows than those sharing a PG `english` lexeme. The same against an Elasticsearch index of the probes with `match`: 41 queries, 0 mismatches.

| probe | PG 18.7 | tiger (PG 18.7) | Elasticsearch 9.5.5 | ParadeDB 0.26.8 |
|---|---|---|---|---|
| `added` | `add` | same | `add` | `add` |
| `adding` | `add` | same | `add` | `add` |
| `anning` | `ann` | same | `ann` | `ann` |
| `ebbed` | `ebb` | same | `ebb` | `ebb` |
| `ebbing` | `ebb` | same | `ebb` | `ebb` |
| `egged` | `egg` | same | `egg` | `egg` |
| `epping` | `epp` | same | `epp` | `epp` |
| `erred` | `err` | same | `err` | `err` |
| `erring` | `err` | same | `err` | `err` |
| `offing` | `off` | same | `off` | `off` |
| `university` | `univers` | same | `univers` | `universiti` |
| `evening` | `even` | same | `even` | `evening` |
| `organization` | `organ` | same | `organ` | `organiz` |
| `organizations` | `organ` | same | `organ` | `organiz` |
| `emergency` | `emerg` | same | `emerg` | `emergenc` |
| `news` | `news` | same | `news` | `news` |
| `studies` | `studi` | same | `studi` | `studi` |
| `universe` | `univers` | same | `univers` | `univers` |
| `running` | `run` | same | `run` | `run` |
| `ads` | `ad` | same | `ad` | `ad` |
| `ad` | `ad` | same | `ad` | `ad` |
| `add` | `add` | same | `add` | `add` |
| `better` | `better` | same | `better` | `better` |
| `was` | (none) (was: {}) | same | (none) | (none) |
| `is` | (none) (is: {}) | same | (none) | (none) |
| `as` | (none) (as: {}) | same | (none) | (none) |
| `us` | `us` | same | `us` | `us` |
| `technology` | `technolog` | same | `technolog` | `technolog` |
| `skies` | `sky` | same | `sky` | `sky` |
| `https` | `https` | same | `https` | `https` |
| `generously` | `generous` | same | `generous` | `generous` |
| `Kushner's` | `kushner` (s: {}) | same | `kushner` | `kushner` `s` |
| `Kushner’s` | `kushner` (s: {}) | same | `kushner` | `kushner` `s` |
| `U.S.` | `u.s` | same | `u.` | `u` `s` |
| `don't` | (none) (don: {}) (t: {}) | same | `don't` | `don` `t` |
| `it's` | (none) (it: {}) (s: {}) | same | (none) | `s` |
| `being` | (none) (being: {}) | same | `be` | (none) |
| `willing` | `will` | same | `will` | (none) |
| `theirs` | (none) (theirs: {}) | same | `their` | (none) |
| `ifs` | `if` | same | `if` | (none) |
| `used` | `use` | same | `use` | `use` |
