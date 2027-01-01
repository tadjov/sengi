"""Run probe words through each engine's analysis chain exactly as the benchmark deploys it.

- Elasticsearch: a throwaway index with the analysis settings of internal/storage/es/document.go,
  read back with `_analyze` by analyzer name.
- ParadeDB: the cast from db/migrations/paradedb/indexes.sql, checked against a bm25 index built
  with the same cast over one probe per row.
- PG and tiger: `english`, as to_tsvector and ts_debug give it; pg_textsearch calls to_tsvector.

Writes out/probes.json and out/probes.md.
"""

import json

import psycopg
import requests

from engines import ES, OUT, PARADEDB, PG, TIGER

WORDS = [
    "added",
    "adding",
    "anning",
    "ebbed",
    "ebbing",
    "egged",
    "epping",
    "erred",
    "erring",
    "offing",
    "university",
    "evening",
    "organization",
    "organizations",
    "emergency",
    "news",
    "studies",
    "universe",
    "running",
    "ads",
    "ad",
    "add",
    "better",
    "was",
    "is",
    "as",
    "us",
    "technology",
    "skies",
    "https",
    "generously",
]
EXTRA = [
    "Kushner's",
    "Kushner’s",
    "U.S.",
    "don't",
    "it's",
    "being",
    "willing",
    "theirs",
    "ifs",
    "added",
    "news",
    "used",
]
PROBES = list(dict.fromkeys(WORDS + EXTRA))

ES_INDEX = "rc_probe"
ES_ANALYZER = "english_analyzer"
ES_SETTINGS = {
    "analysis": {
        "analyzer": {
            ES_ANALYZER: {
                "type": "custom",
                "tokenizer": "standard",
                "filter": ["english_possessive", "lowercase", "english_stop", "english_snowball"],
            }
        },
        "filter": {
            "english_possessive": {"type": "stemmer", "language": "possessive_english"},
            "english_stop": {"type": "stop", "stopwords": "_english_"},
            "english_snowball": {"type": "snowball", "language": "English"},
        },
    }
}

PDB_CAST = "pdb.simple('stemmer=english', 'stopwords_language=english')"
PDB_INDEXED_CAST = "pdb.simple('stemmer=english', 'stopwords_language=english', 'alias=body')"
# Terms whose absence matters as much as their presence: stems a stopword filter would drop.
PDB_EXTRA_TERMS = ["will", "be", "it", "their", "if", "s", "kushner", "don", "t", "u"]


def es_chain() -> tuple[dict[str, list[str]], dict]:
    """The analyzer's tokens per probe, then each probe as a match query against an index of one
    probe per document: it must match exactly the documents that share a token with it."""
    requests.delete(f"{ES}/{ES_INDEX}", timeout=30)
    index = {"settings": ES_SETTINGS, "mappings": {"properties": {"body": {"type": "text", "analyzer": ES_ANALYZER}}}}
    requests.put(f"{ES}/{ES_INDEX}", json=index, timeout=30).raise_for_status()
    out = {}
    for word in PROBES:
        response = requests.post(f"{ES}/{ES_INDEX}/_analyze", json={"analyzer": ES_ANALYZER, "text": word}, timeout=30)
        response.raise_for_status()
        out[word] = [token["token"] for token in response.json()["tokens"]]

    for doc_id, word in enumerate(PROBES):
        requests.put(f"{ES}/{ES_INDEX}/_doc/{doc_id}", json={"body": word}, timeout=30).raise_for_status()
    requests.post(f"{ES}/{ES_INDEX}/_refresh", timeout=30).raise_for_status()
    mismatches = []
    for query in PROBES:
        body = {"size": len(PROBES), "query": {"match": {"body": query}}}
        response = requests.post(f"{ES}/{ES_INDEX}/_search", json=body, timeout=30)
        response.raise_for_status()
        matched = {PROBES[int(hit["_id"])] for hit in response.json()["hits"]["hits"]}
        expected = {word for word in PROBES if set(out[word]) & set(out[query])}
        if matched != expected:
            mismatches.append({"query": query, "index": sorted(matched), "analyzer": sorted(expected)})
    requests.delete(f"{ES}/{ES_INDEX}", timeout=30).raise_for_status()
    return out, {"queries_checked": len(PROBES), "mismatches": mismatches}


def pg_chain(conninfo: dict) -> dict[str, dict]:
    out = {}
    with psycopg.connect(**conninfo, autocommit=True) as conn:
        for word in PROBES:
            (vector,) = conn.execute("SELECT to_tsvector('english', %s)::text", (word,)).fetchone()
            tokens = conn.execute(
                "SELECT alias, token, lexemes FROM ts_debug('english', %s) WHERE alias <> 'blank'", (word,)
            ).fetchall()
            out[word] = {
                "tsvector": vector,
                "ts_debug": [{"type": alias, "token": token, "lexemes": lexemes} for alias, token, lexemes in tokens],
            }
    return out


def pg_lexemes(entry: dict) -> list[str]:
    return [lexeme for token in entry["ts_debug"] for lexeme in (token["lexemes"] or [])]


def tiger_index_check(pg: dict[str, dict]) -> dict:
    """Each probe as a query against a pg_textsearch index over one probe per row: it must score
    exactly the rows that share a PG `english` lexeme with it."""
    mismatches = []
    with psycopg.connect(**TIGER, autocommit=True) as conn:
        conn.execute("CREATE EXTENSION IF NOT EXISTS pg_textsearch")
        conn.execute("DROP TABLE IF EXISTS rc_probe")
        conn.execute("CREATE TABLE rc_probe (id int PRIMARY KEY, body text)")
        for row_id, word in enumerate(PROBES):
            conn.execute("INSERT INTO rc_probe VALUES (%s, %s)", (row_id, word))
        conn.execute("CREATE INDEX rc_probe_bm25 ON rc_probe USING bm25 (body) WITH (text_config = 'english')")
        for query in PROBES:
            scored = conn.execute(
                "SELECT id, body <@> to_bm25query(%s, 'rc_probe_bm25') FROM rc_probe", (query,)
            ).fetchall()
            matched = {PROBES[row_id] for row_id, score in scored if score != 0}
            expected = {word for word in PROBES if set(pg_lexemes(pg[word])) & set(pg_lexemes(pg[query]))}
            if matched != expected:
                mismatches.append({"query": query, "index": sorted(matched), "pg": sorted(expected)})
        conn.execute("DROP TABLE rc_probe")
    return {"queries_checked": len(PROBES), "mismatches": mismatches}


def paradedb_chain() -> tuple[dict[str, list[str]], dict]:
    with psycopg.connect(**PARADEDB, autocommit=True) as conn:
        rows = conn.execute(f"SELECT w, w::{PDB_CAST}::text[] FROM unnest(%s::text[]) AS w", (PROBES,)).fetchall()
        cast = {word: list(tokens) for word, tokens in rows}

        conn.execute("DROP TABLE IF EXISTS rc_probe")
        conn.execute("CREATE TABLE rc_probe (id int PRIMARY KEY, body text)")
        for row_id, word in enumerate(PROBES):
            conn.execute("INSERT INTO rc_probe VALUES (%s, %s)", (row_id, word))
        conn.execute(
            f"CREATE INDEX rc_probe_bm25 ON rc_probe USING bm25 (id, (body::{PDB_INDEXED_CAST})) WITH (key_field = 'id')"
        )

        terms = sorted({t for tokens in cast.values() for t in tokens} | set(PDB_EXTRA_TERMS))
        mismatches = []
        for term in terms:
            matched = {
                PROBES[row_id]
                for (row_id,) in conn.execute(
                    "SELECT id FROM rc_probe WHERE id @@@ paradedb.term('body', %s)", (term,)
                ).fetchall()
            }
            expected = {word for word, tokens in cast.items() if term in tokens}
            if matched != expected:
                mismatches.append({"term": term, "index": sorted(matched), "cast": sorted(expected)})
        conn.execute("DROP TABLE rc_probe")
    return cast, {"terms_checked": len(terms), "mismatches": mismatches}


def main() -> None:
    es, es_index = es_chain()
    pg, tiger = pg_chain(PG), pg_chain(TIGER)
    tiger_index = tiger_index_check(pg)
    pdb, pdb_index = paradedb_chain()
    result = {
        "probes": PROBES,
        "es": es,
        "es_index_check": es_index,
        "pg": pg,
        "tiger": tiger,
        "tiger_index_check": tiger_index,
        "pdb": pdb,
        "pdb_index_check": pdb_index,
    }
    (OUT / "probes.json").write_text(json.dumps(result, ensure_ascii=False, indent=1))

    def show(tokens: list[str]) -> str:
        return " ".join(f"`{t}`" for t in tokens) if tokens else "(none)"

    lines = [
        "# Probe words through the deployed chains",
        "",
        (
            "Each probe analysed alone. ES: `english_analyzer` from `internal/storage/es/document.go` (standard, "
            "english_possessive, lowercase, `_english_` stop, snowball English). ParadeDB: "
            f"`{PDB_CAST}` from `db/migrations/paradedb/indexes.sql`. PG and tiger: `english`, lexemes in token order "
            "(ts_debug; `{}` marks a token the stopword list removed)."
        ),
        "",
        (
            f"ParadeDB cast against its bm25 index: {pdb_index['terms_checked']} terms checked, "
            f"{len(pdb_index['mismatches'])} mismatches. Each probe as a query against a pg_textsearch "
            f"index (`text_config = 'english'`) over the probes: {tiger_index['queries_checked']} queries, "
            f"{len(tiger_index['mismatches'])} scoring other rows than those sharing a PG `english` lexeme. The same "
            f"against an Elasticsearch index of the probes with `match`: {es_index['queries_checked']} queries, "
            f"{len(es_index['mismatches'])} mismatches."
        ),
        "",
        "| probe | PG 18.7 | tiger (PG 18.7) | Elasticsearch 9.5.5 | ParadeDB 0.26.8 |",
        "|---|---|---|---|---|",
    ]
    for word in PROBES:
        pg_cell = show(pg_lexemes(pg[word])) + "".join(
            f" ({t['token']}: {{}})" for t in pg[word]["ts_debug"] if t["lexemes"] == []
        )
        tiger_cell = "same" if tiger[word] == pg[word] else show(pg_lexemes(tiger[word]))
        lines.append(f"| `{word}` | {pg_cell} | {tiger_cell} | {show(es[word])} | {show(pdb[word])} |")
    (OUT / "probes.md").write_text("\n".join(lines) + "\n")
    print("\n".join(lines))


if __name__ == "__main__":
    main()
