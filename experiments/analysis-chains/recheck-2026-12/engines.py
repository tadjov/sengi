"""The rc-* throwaway engines (containers.sh) and the stemmer each one runs, fed one word at a time."""

from pathlib import Path

import psycopg
import requests

OUT = Path(__file__).resolve().parent / "out"

PG = {"host": "localhost", "port": 55901, "user": "postgres", "password": "x", "dbname": "postgres"}
TIGER = PG | {"port": 55902}
PARADEDB = PG | {"port": 55903}
ES = "http://localhost:55904"

ES_BATCH = 5000
ES_GAP = 101  # _analyze puts position_increment_gap (100) + 1 between array elements

# PG's `english` config runs english_stem, which returns {} for its 127 stopwords; a dictionary
# from the same snowball template without StopWords isolates the stemmer.
PG_STEM_DICTIONARY = """
DROP TEXT SEARCH DICTIONARY IF EXISTS rc_english_stem_nostop;
CREATE TEXT SEARCH DICTIONARY rc_english_stem_nostop (TEMPLATE = snowball, Language = english);
"""


def pg_stems(conninfo: dict, words: list[str]) -> dict[str, list[str] | None]:
    with psycopg.connect(**conninfo, autocommit=True) as conn:
        conn.execute(PG_STEM_DICTIONARY)
        rows = conn.execute(
            "SELECT w, ts_lexize('rc_english_stem_nostop', w) FROM unnest(%s::text[]) AS w", (words,)
        ).fetchall()
    return dict(rows)


def paradedb_stems(words: list[str]) -> dict[str, list[str]]:
    with psycopg.connect(**PARADEDB, autocommit=True) as conn:
        rows = conn.execute(
            "SELECT w, w::pdb.simple('stemmer=english')::text[] FROM unnest(%s::text[]) AS w", (words,)
        ).fetchall()
    return dict(rows)


def es_stems(words: list[str], filters: list) -> dict[str, list[str]]:
    out: dict[str, list[str]] = {word: [] for word in words}
    for start in range(0, len(words), ES_BATCH):
        chunk = words[start : start + ES_BATCH]
        body = {"tokenizer": "keyword", "filter": filters, "text": chunk}
        response = requests.post(f"{ES}/_analyze", json=body, timeout=120)
        response.raise_for_status()
        for token in response.json()["tokens"]:
            index, remainder = divmod(token["position"], ES_GAP)
            assert remainder == 0, token
            out[chunk[index]].append(token["token"])
    return out
