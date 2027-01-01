#!/usr/bin/env -S uv run --script
# /// script
# requires-python = ">=3.11"
# dependencies = ["pyyaml>=6"]
# ///
"""Draw the cross-judge sample of a track's pool, stratified by the primary judge's grades.

  uv run scripts/cross_judge_sample.py tracks/cc-news/fts/trec/pool.yaml \
    tracks/cc-news/fts/trec/annotations.claude-cli.yaml \
    --out tracks/cc-news/fts/trec/cross-judge/pool-sample.yaml --seed 20261128

Per query: up to --per-grade documents of each grade the primary judge gave, then documents
drawn from the rest until the query holds --per-query. The output is a pool file another judge
grades with `bench judge --pool`; its run id is the pool's with `-xjudge-sample` appended.
"""

import argparse
import random
from collections import defaultdict
from pathlib import Path
from typing import Any

import yaml

GRADES = (0, 1, 2, 3)


class _TimestampsAsText(yaml.SafeLoader):
    """Keeps timestamps as the bench wrote them; a parsed datetime is dumped in a layout Go refuses."""


_TimestampsAsText.yaml_implicit_resolvers = {
    first: [(tag, pattern) for tag, pattern in resolvers if tag != "tag:yaml.org,2002:timestamp"]
    for first, resolvers in yaml.SafeLoader.yaml_implicit_resolvers.items()
}


def grades_by_query(annotations: dict[str, Any]) -> dict[str, dict[str, int]]:
    return {
        entry["query_id"]: {doc["doc_id"]: doc["grade"] for doc in entry.get("docs") or []}
        for entry in annotations["queries"]
    }


def sample_query(
    doc_ids: list[str], grades: dict[str, int], *, per_grade: int, per_query: int, rng: random.Random
) -> set[str]:
    by_grade: dict[int, list[str]] = defaultdict(list)
    for doc_id in sorted(doc_ids):
        if doc_id in grades:
            by_grade[grades[doc_id]].append(doc_id)
    chosen: set[str] = set()
    for grade in GRADES:
        candidates = by_grade[grade]
        chosen.update(rng.sample(candidates, min(per_grade, len(candidates))))
    rest = [doc_id for doc_id in sorted(doc_ids) if doc_id not in chosen and doc_id in grades]
    rng.shuffle(rest)
    chosen.update(rest[: max(0, per_query - len(chosen))])
    return chosen


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("pool", type=Path)
    parser.add_argument("annotations", type=Path)
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--seed", type=int, required=True)
    parser.add_argument("--per-grade", type=int, default=4)
    parser.add_argument("--per-query", type=int, default=14)
    args = parser.parse_args()

    pool = yaml.load(args.pool.read_text(), Loader=_TimestampsAsText)
    annotations = yaml.load(args.annotations.read_text(), Loader=_TimestampsAsText)
    if annotations["meta"]["pool_run_id"] != pool["meta"]["run_id"]:
        raise SystemExit(
            f"{args.annotations} graded pool {annotations['meta']['pool_run_id']}, not {pool['meta']['run_id']}"
        )
    grades = grades_by_query(annotations)
    rng = random.Random(args.seed)

    for entry in pool["queries"]:
        docs = entry.get("docs") or []
        chosen = sample_query(
            [doc["doc_id"] for doc in docs],
            grades.get(entry["query_id"], {}),
            per_grade=args.per_grade,
            per_query=args.per_query,
            rng=rng,
        )
        entry["docs"] = [doc for doc in docs if doc["doc_id"] in chosen]
    pool["meta"]["run_id"] = f"{pool['meta']['run_id']}-xjudge-sample"

    args.out.parent.mkdir(parents=True, exist_ok=True)
    args.out.write_text(yaml.safe_dump(pool, sort_keys=False, allow_unicode=True))
    total = sum(len(entry["docs"]) for entry in pool["queries"])
    print(f"{args.out}: {total} documents over {len(pool['queries'])} queries, seed {args.seed}")


if __name__ == "__main__":
    main()
