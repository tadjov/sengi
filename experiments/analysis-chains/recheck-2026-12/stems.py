"""Stem every vocabulary word one at a time on each rc-* engine, so only the stemmer differs.

Usage: stems.py <vocab.json> <name>
Writes out/stems_<name>.json: stemmer -> word -> the engine's output tokens.
"""

import json
import sys
from pathlib import Path

from engines import OUT, PG, TIGER, es_stems, paradedb_stems, pg_stems


def main(vocab_path: Path, name: str) -> None:
    words = list(json.loads(vocab_path.read_text()))
    stems = {
        "pg.english": pg_stems(PG, words),
        "tiger.english": pg_stems(TIGER, words),
        "pdb.stemmer_english": paradedb_stems(words),
        "es.snowball_english": es_stems(words, [{"type": "snowball", "language": "English"}]),
    }
    for stemmer, outputs in stems.items():
        assert len(outputs) == len(words), (stemmer, len(outputs))
    (OUT / f"stems_{name}.json").write_text(json.dumps(stems, ensure_ascii=False))
    print(name, len(words), "words,", list(stems))


if __name__ == "__main__":
    main(Path(sys.argv[1]), sys.argv[2])
