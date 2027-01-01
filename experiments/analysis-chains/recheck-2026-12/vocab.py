"""Build the stem-comparison vocabulary from the canonical cc-news package, as ../scripts did.

Sample A is the first 10,000 of a 50,000-row uniform draw (seed 20261008) over the package's
article rows in file order, like ../scripts/sample.py. The vocabulary is every distinct lowercase
ASCII-alphabetic lexeme of PG's `simple` config over title, description and content, weighted by
document frequency over (article, field) units, like ../scripts/stems.py.

Usage: vocab.py <canonical datapackage.json>
Writes out/vocab_v1.json (word -> df) and out/vocab_v1.manifest.json.
"""

import hashlib
import json
import random
import sys
from pathlib import Path

import psycopg
import pyarrow.parquet as pq

from engines import OUT, PG

SEED = 20261008
SAMPLE_B = 50_000
SAMPLE_A = 10_000
FIELDS = ("title", "description", "content")
BATCH = 200

LEXEMES = """
SELECT t.ord, COALESCE((SELECT array_agg(lexeme) FROM unnest(to_tsvector('simple', t.body))), '{}')
FROM unnest(%s::text[]) WITH ORDINALITY AS t(body, ord)
ORDER BY t.ord
"""


def sha256(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as handle:
        for chunk in iter(lambda: handle.read(1 << 20), b""):
            digest.update(chunk)
    return digest.hexdigest()


def draw_sample_a(articles: Path) -> list[dict]:
    parquet = pq.ParquetFile(articles)
    draw = random.Random(SEED).sample(range(parquet.metadata.num_rows), SAMPLE_B)
    wanted = set(draw[:SAMPLE_A])
    rows: list[dict] = []
    offset = 0
    for group in range(parquet.metadata.num_row_groups):
        size = parquet.metadata.row_group(group).num_rows
        hits = [row for row in range(offset, offset + size) if row in wanted]
        if hits:
            table = parquet.read_row_group(group, columns=["id", *FIELDS]).to_pylist()
            for row in hits:
                article = table[row - offset]
                rows.append({"row": row, "id": article["id"]} | {f: article[f] or "" for f in FIELDS})
        offset += size
    assert len(rows) == SAMPLE_A, len(rows)
    return rows


def document_frequency(sample: list[dict]) -> dict[str, int]:
    df: dict[str, int] = {}
    with psycopg.connect(**PG, autocommit=True) as conn:
        for start in range(0, len(sample), BATCH):
            chunk = sample[start : start + BATCH]
            for field in FIELDS:
                result = conn.execute(LEXEMES, ([row[field] for row in chunk],)).fetchall()
                assert len(result) == len(chunk)
                for _, lexemes in result:
                    for term in set(lexemes):
                        if term.isascii() and term.isalpha():
                            df[term] = df.get(term, 0) + 1
    return dict(sorted(df.items()))


def main(descriptor: Path) -> None:
    package = json.loads(descriptor.read_text())
    resource = next(r for r in package["resources"] if r["name"] == "articles")
    articles = descriptor.parent / resource["path"]
    actual = "sha256:" + sha256(articles)
    assert actual == resource["hash"], (actual, resource["hash"])

    sample = draw_sample_a(articles)
    OUT.mkdir(exist_ok=True)
    with (OUT / "sample_a.jsonl").open("w", encoding="utf-8") as handle:
        for row in sample:
            handle.write(json.dumps(row, ensure_ascii=False) + "\n")
    vocab = document_frequency(sample)
    (OUT / "vocab_v1.json").write_text(json.dumps(vocab))

    ids = "\n".join(f"{row['row']}\t{row['id']}" for row in sample)
    manifest = {
        "package": f"{package['name']} {package['version']}",
        "articles": resource["path"],
        "articles_hash": resource["hash"],
        "articles_rows": pq.ParquetFile(articles).metadata.num_rows,
        "seed": SEED,
        "sample_a_rows": len(sample),
        "sample_a_row_id_sha256": hashlib.sha256(ids.encode()).hexdigest(),
        "fields": FIELDS,
        "tokenizer": "PG 18.7 to_tsvector('simple'), lowercase ASCII-alphabetic lexemes",
        "words": len(vocab),
        "df_total": sum(vocab.values()),
    }
    (OUT / "vocab_v1.manifest.json").write_text(json.dumps(manifest, indent=2) + "\n")
    print(json.dumps(manifest, indent=2))


if __name__ == "__main__":
    main(Path(sys.argv[1]))
