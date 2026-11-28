"""Writes tracks/cc-news/fts/suite.yaml: 30 full-text queries in five categories."""

from collections.abc import Mapping
from dataclasses import replace
from pathlib import Path

from query_adapters import (
    TITLE,
    Behaviour,
    Boolean,
    ParadeDB,
    ParadeDBTokens,
    SearchQuery,
    Tokenizer,
    elasticsearch,
    native,
    tiger,
)
from suite_yaml import SuiteQuery, load_narratives, render_suite, require_narratives

SCRIPTS = Path(__file__).resolve().parent
OUT = SCRIPTS.parent / "tracks/cc-news/fts/suite.yaml"
TOKENS = SCRIPTS / "paradedb_tokens.json"
NARRATIVES = SCRIPTS / "narratives" / "cc_news_fts.yaml"

# (id, description, text)
KEYWORD = [
    ("kw-net-neutrality", "Articles about net neutrality", "net neutrality"),
    ("kw-bitcoin-price", "Articles about the price of bitcoin", "bitcoin price"),
    ("kw-climate-change", "Articles about climate change", "climate change"),
    ("kw-opioid-epidemic", "Articles about the opioid epidemic", "opioid epidemic"),
    ("kw-equifax-breach", "Articles about the Equifax data breach", "equifax breach"),
    (
        "kw-north-korea-missile",
        "Articles about North Korea's missile programme and tests",
        "north korea missile",
    ),
    (
        "kw-cambridge-analytica",
        "Articles about Cambridge Analytica",
        "cambridge analytica",
    ),
    ("kw-hurricane-harvey", "Articles about Hurricane Harvey", "hurricane harvey"),
    ("kw-grenfell-tower", "Articles about the Grenfell Tower fire", "grenfell tower"),
    ("kw-fidget-spinner", "Articles about fidget spinners", "fidget spinner"),
]
PHRASE = [
    ("ph-travel-ban", "Articles about the US travel ban", "travel ban"),
    (
        "ph-paris-climate-agreement",
        "Articles about the Paris climate agreement",
        "paris climate agreement",
    ),
    (
        "ph-supreme-court-nominee",
        "Articles about a Supreme Court nominee",
        "supreme court nominee",
    ),
    (
        "ph-las-vegas-shooting",
        "Articles about the Las Vegas shooting",
        "las vegas shooting",
    ),
    (
        "ph-universal-basic-income",
        "Articles about universal basic income",
        "universal basic income",
    ),
]
BOOLEAN = [
    (
        "bool-tesla-musk-or-model",
        "Articles about Tesla that mention Musk or a Tesla model",
        Boolean(must=(("tesla",), ("musk", "model")), must_not=()),
    ),
    (
        "bool-facebook-privacy-not-instagram",
        "Articles about Facebook and privacy that do not mention Instagram",
        Boolean(must=(("facebook",), ("privacy",)), must_not=("instagram",)),
    ),
    (
        "bool-storm-puerto-rico",
        "Articles about a hurricane or storm in Puerto Rico",
        Boolean(must=(("hurricane", "storm"), ("puerto",), ("rico",)), must_not=()),
    ),
    (
        "bool-uber-lyft-driver-not-taxi",
        "Articles about Uber or Lyft drivers that do not mention taxis",
        Boolean(must=(("uber", "lyft"), ("driver",)), must_not=("taxi",)),
    ),
    (
        "bool-flu-vaccine",
        "Articles about flu or influenza vaccines",
        Boolean(must=(("flu", "influenza"), ("vaccine",)), must_not=()),
    ),
]
MULTI_FIELD = [
    (
        "mf-solar-power-cost",
        "Articles about the cost of solar power",
        "solar power cost",
    ),
    (
        "mf-ai-jobs",
        "Articles about artificial intelligence and jobs",
        "artificial intelligence jobs",
    ),
    ("mf-student-loan-debt", "Articles about student loan debt", "student loan debt"),
    (
        "mf-minimum-wage-increase",
        "Articles about minimum wage increases",
        "minimum wage increase",
    ),
    (
        "mf-iran-nuclear-deal",
        "Articles about the Iran nuclear deal",
        "iran nuclear deal",
    ),
    (
        "mf-housing-market-prices",
        "Articles about housing market prices",
        "housing market prices",
    ),
]
TITLE_QUERIES = [
    (
        "title-self-driving",
        "Articles whose title is about self-driving vehicles",
        "self-driving",
    ),
    (
        "title-premier-league",
        "Articles whose title is about the Premier League",
        "premier league",
    ),
    ("title-super-bowl", "Articles whose title is about the Super Bowl", "super bowl"),
    ("title-wildfire", "Articles whose title is about a wildfire", "wildfire"),
]


# What each category's queries ask every engine, declared before any run.
BEHAVIOUR = {
    "keyword": Behaviour("all"),
    "phrase": Behaviour("phrase", slop=0),
    "boolean": Behaviour("boolean"),
    "multi-field": Behaviour("all"),
    "single-field": Behaviour("all", fields=TITLE),
}

HEADER = """schema_version: 1
id: cc_news_fts_v1
name: "cc-news FTS v1"
description: "Full-text search over cc-news: 30 queries across keyword, phrase, boolean, multi-field and single-field search"
version: "2.0.0"

corpus:
  name: cc-news-canonical@v1
"""


def build_suite(tokens: Tokenizer, narratives: Mapping[str, str]) -> str:
    require_narratives(
        narratives,
        [
            entry[0]
            for entry in KEYWORD + PHRASE + BOOLEAN + MULTI_FIELD + TITLE_QUERIES
        ],
    )
    paradedb = ParadeDB(tokens)
    queries = [
        _query(q, "keyword", d, SearchQuery(t, BEHAVIOUR["keyword"]), paradedb)
        for q, d, t in KEYWORD
    ]
    queries += [
        _query(q, "phrase", d, SearchQuery(t, BEHAVIOUR["phrase"]), paradedb)
        for q, d, t in PHRASE
    ]
    queries += [
        _query(
            q,
            "boolean",
            d,
            SearchQuery(b.text, BEHAVIOUR["boolean"], boolean=b),
            paradedb,
        )
        for q, d, b in BOOLEAN
    ]
    queries += [
        _query(q, "multi-field", d, SearchQuery(t, BEHAVIOUR["multi-field"]), paradedb)
        for q, d, t in MULTI_FIELD
    ]
    queries += [
        _query(
            q, "single-field", d, SearchQuery(t, BEHAVIOUR["single-field"]), paradedb
        )
        for q, d, t in TITLE_QUERIES
    ]
    return render_suite(
        header=HEADER, queries=[replace(q, narrative=narratives[q.id]) for q in queries]
    )


def _query(
    query_id: str,
    category: str,
    description: str,
    query: SearchQuery,
    paradedb: ParadeDB,
) -> SuiteQuery:
    engines = [
        ("pg-gin", native(query)),
        ("paradedb", paradedb.block(query)),
        ("tiger", tiger(query)),
        ("elasticsearch", elasticsearch(query)),
    ]
    return SuiteQuery(
        query_id, query.text, description, category, query.behaviour, engines
    )


if __name__ == "__main__":
    tokens = ParadeDBTokens.load(TOKENS)
    OUT.write_text(build_suite(tokens, load_narratives(NARRATIVES)))
    tokens.save()
    print("queries written to", OUT)
