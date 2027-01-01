"""Compare stemmers word by word over one vocabulary, weighted by document frequency.

A word differs when two stemmers give it different stems. Its weight is its document frequency
over (article, field) units; a pair's share is the differing words' weight over the whole
vocabulary's, as in ../scripts/stem_eval.py.

Usage: compare.py <name> <vocab.json> <stems.json> <ref.json>... [--old <stems_engines.json> <ref_pystemmer.json>]
--old adds the October 2026 engines' stored stems for the same vocabulary, the calibration rows
that must reproduce T1 (10 words, 0.077%; 84 words against Snowball 3.0), and old-against-new rows.
Writes out/agreement_<name>.json (every differing word) and out/agreement_<name>.md.
"""

import json
import sys
from pathlib import Path

from engines import OUT

NEW_PAIRS = [
    ("pg.english", "tiger.english"),
    ("pg.english", "es.snowball_english"),
    ("pg.english", "pdb.stemmer_english"),
    ("es.snowball_english", "pdb.stemmer_english"),
    ("pdb.stemmer_english", "snowballstemmer-3.2.1.english"),
    ("pg.english", "snowballstemmer-3.0.1.english"),
    ("snowballstemmer-3.0.1.english", "snowballstemmer-3.2.1.english"),
]
OLD_PAIRS = [
    ("oct.pg.snowball_english", "oct.es.snowball_english"),
    ("oct.pg.snowball_english", "oct.pdb.stemmer_english"),
    ("oct.pg.snowball_english", "oct.pystemmer-3.0.0.english"),
    ("oct.pg.snowball_english", "pg.english"),
    ("oct.es.snowball_english", "es.snowball_english"),
    ("oct.pdb.stemmer_english", "pdb.stemmer_english"),
]
OLD_STEMMERS = ("pg.snowball_english", "es.snowball_english", "pdb.stemmer_english")


def single_stems(name: str, outputs: dict, words: list[str], anomalies: list) -> dict[str, str]:
    """One stem per word; an empty or multi-token output is recorded, never silently mapped."""
    stems = {}
    for word in words:
        out = outputs.get(word)
        if isinstance(out, list):
            if len(out) != 1:
                anomalies.append({"stemmer": name, "word": word, "output": out})
            stems[word] = "|".join(out)
        else:
            if out is None:
                anomalies.append({"stemmer": name, "word": word, "output": None})
            stems[word] = out if out is not None else ""
    return stems


def identity(stems: dict, vocab: dict[str, int], left: str, right: str) -> dict:
    total_df = sum(vocab.values())
    differ = sorted((w for w in vocab if stems[left][w] != stems[right][w]), key=lambda w: (-vocab[w], w))
    return {
        "left": left,
        "right": right,
        "words": len(vocab),
        "differ": len(differ),
        "differ_df_share": sum(vocab[w] for w in differ) / total_df,
        "differing": [(w, stems[left][w], stems[right][w], vocab[w]) for w in differ],
    }


def snowball_change(stems: dict, word: str) -> str:
    """Which Snowball English change separates PG's snapshot from ParadeDB's on this word."""
    pg, pdb = stems["pg.english"][word], stems["pdb.stemmer_english"][word]
    v301, v321 = stems["snowballstemmer-3.0.1.english"][word], stems["snowballstemmer-3.2.1.english"][word]
    if v301 == pdb:
        return "by 3.0.0 (2025-03-17 to 2025-05-02)"
    if v301 == pg and v321 == pdb:
        return "after 3.0.1 (2025-10-28 `inter`, 2025-11-06 -eed)"
    return "unexplained"


def load(paths: list[str], prefix: str = "") -> dict:
    loaded = {}
    for path in paths:
        loaded |= {prefix + k: v for k, v in json.loads(Path(path).read_text()).items()}
    return loaded


def main(argv: list[str]) -> None:
    old = argv.index("--old") if "--old" in argv else len(argv)
    name, vocab_path, stems_path, *ref_paths = argv[:old]
    vocab = json.loads(Path(vocab_path).read_text())
    words = list(vocab)

    raw = load([stems_path, *ref_paths])
    pairs = list(NEW_PAIRS)
    if old < len(argv):
        engines_path, pystemmer_path = argv[old + 1 :]
        stored = load([engines_path], "oct.")
        raw |= {f"oct.{s}": stored[f"oct.{s}"] for s in OLD_STEMMERS}
        raw["oct.pystemmer-3.0.0.english"] = load([pystemmer_path])["pystemmer-3.0.0.english"]
        pairs += OLD_PAIRS

    anomalies: list = []
    stems = {s: single_stems(s, outputs, words, anomalies) for s, outputs in raw.items()}
    rows = [identity(stems, vocab, left, right) for left, right in pairs]

    pg_pdb = next(r for r in rows if (r["left"], r["right"]) == ("pg.english", "pdb.stemmer_english"))
    by_change: dict[str, list] = {}
    for word, *_ in pg_pdb["differing"]:
        by_change.setdefault(snowball_change(stems, word), []).append(word)

    result = {
        "name": name,
        "words": len(vocab),
        "df_total": sum(vocab.values()),
        "anomalies": anomalies,
        "pairs": rows,
        "pg_vs_pdb_by_snowball_change": {
            k: {"words": len(v), "df": sum(vocab[w] for w in v), "list": v} for k, v in by_change.items()
        },
    }
    (OUT / f"agreement_{name}.json").write_text(json.dumps(result, ensure_ascii=False, indent=1))

    lines = [
        f"# Stem agreement, vocabulary `{name}`",
        "",
        (
            f"{len(vocab):,} words, df total {sum(vocab.values()):,}. Every word fed alone; share weighted by document "
            "frequency over (article, field) units. `oct.*` are the October 2026 engines' stored stems (PG 18.1, "
            "Elasticsearch 8.12.0, ParadeDB 0.21.5); the others are this run's (PG 18.7, tiger on PG 18.7, "
            "Elasticsearch 9.5.5, ParadeDB 0.26.8) and isolated snowballstemmer releases."
        ),
        "",
        f"Empty or multi-token outputs: {len(anomalies)}.",
        "",
        "| left | right | words that differ | df-weighted share | most frequent differing words (word: left/right) |",
        "|---|---|---|---|---|",
    ]
    for row in rows:
        examples = ", ".join(f"{w}: {a}/{b}" for w, a, b, _ in row["differing"][:6])
        lines.append(
            f"| `{row['left']}` | `{row['right']}` | {row['differ']:,} | {100 * row['differ_df_share']:.3f}% | {examples} |"
        )
    lines += ["", "PG 18.7 against ParadeDB 0.26.8, by the Snowball change that separates them:", ""]
    for change, entry in result["pg_vs_pdb_by_snowball_change"].items():
        lines.append(f"- {change}: {entry['words']} words, df {entry['df']:,}")
    lines += ["", "Every word where PG 18.7 and ParadeDB 0.26.8 differ (word, PG, ParadeDB, df):", ""]
    lines += [f"- `{w}` {a} / {b} ({df:,})" for w, a, b, df in pg_pdb["differing"]]
    (OUT / f"agreement_{name}.md").write_text("\n".join(lines) + "\n")

    for row in rows:
        print(f"{row['left']:32s} {row['right']:32s} {row['differ']:6,d} {100 * row['differ_df_share']:.3f}%")
    print("anomalies", len(anomalies), {k: v["words"] for k, v in result["pg_vs_pdb_by_snowball_change"].items()})


if __name__ == "__main__":
    main(sys.argv[1:])
