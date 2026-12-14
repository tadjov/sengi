"""Stem a vocabulary with the pure-Python snowballstemmer release installed in an isolated environment.

Usage: uv run --isolated --no-project --python 3.12 --with snowballstemmer==<version> python ref_stem.py <vocab.json> <out.json>
snowballstemmer delegates to PyStemmer whenever PyStemmer is importable, so the run refuses an
environment that has it.
"""

import importlib.metadata
import importlib.util
import json
import sys
from pathlib import Path

import snowballstemmer


def main(vocab_path: Path, out_path: Path) -> None:
    if importlib.util.find_spec("Stemmer") is not None:
        raise SystemExit("PyStemmer is importable; run in an isolated environment")
    words = list(json.loads(vocab_path.read_text()))
    version = importlib.metadata.version("snowballstemmer")
    stemmer = snowballstemmer.stemmer("english")
    stems = dict(zip(words, stemmer.stemWords(words), strict=True))
    out_path.write_text(json.dumps({f"snowballstemmer-{version}.english": stems}))
    print(version, len(stems))


if __name__ == "__main__":
    main(Path(sys.argv[1]), Path(sys.argv[2]))
