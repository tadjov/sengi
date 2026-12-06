"""Writes tracks/cc-news/fuzzy/suite.yaml: 30 typo-tolerant queries in three categories.

The ParadeDB tokens of the query words come from scripts/paradedb_tokens.json, the
unstemmed twins' from scripts/paradedb_plain_tokens.json, and a word either lacks from
the live pg-parade-news.
"""

from collections.abc import Mapping
from dataclasses import replace
from pathlib import Path

from query_adapters import (
    PDB_PLAIN_TOKENIZER,
    Behaviour,
    Fuzziness,
    ParadeDB,
    ParadeDBTokens,
    SearchQuery,
    Tokenizer,
    elasticsearch,
    elasticsearch_fuzzy_plain,
    native,
    tiger,
    trigram_title,
)
from suite_yaml import SuiteQuery, load_narratives, render_suite, require_narratives

SCRIPTS = Path(__file__).resolve().parent
OUT = SCRIPTS.parent / "tracks/cc-news/fuzzy/suite.yaml"
TOKENS = SCRIPTS / "paradedb_tokens.json"
PLAIN_TOKENS = SCRIPTS / "paradedb_plain_tokens.json"
NARRATIVES = SCRIPTS / "narratives" / "cc_news_fuzzy.yaml"

# (id, description, as typed, spelled correctly)
TYPO = [
    (
        "typo-hurricane-harvey",
        "Articles about Hurricane Harvey",
        "hurricane harvy",
        "hurricane harvey",
    ),
    (
        "typo-brexit-negotiations",
        "Articles about the Brexit negotiations",
        "brexit negociations",
        "brexit negotiations",
    ),
    (
        "typo-facebook-privacy",
        "Articles about Facebook and privacy",
        "facebok privacy",
        "facebook privacy",
    ),
    ("typo-flu-vaccine", "Articles about the flu vaccine", "flu vacine", "flu vaccine"),
    (
        "typo-immigration-policy",
        "Articles about immigration policy",
        "imigration policy",
        "immigration policy",
    ),
    (
        "typo-iran-nuclear-deal",
        "Articles about the Iran nuclear deal",
        "iran nuclar deal",
        "iran nuclear deal",
    ),
    (
        "typo-opioid-crisis",
        "Articles about the opioid crisis",
        "opiod crisis",
        "opioid crisis",
    ),
    (
        "typo-tesla-autopilot",
        "Articles about Tesla's Autopilot",
        "tesla autopilt",
        "tesla autopilot",
    ),
    (
        "typo-global-warming",
        "Articles about global warming",
        "global warmng",
        "global warming",
    ),
    (
        "typo-syrian-refugees",
        "Articles about Syrian refugees",
        "syrian refugess",
        "syrian refugees",
    ),
]
HARD_TYPO = [
    (
        "hard-government-shutdown",
        "Articles about a US government shutdown",
        "goverment shutdwon",
        "government shutdown",
    ),
    (
        "hard-bitcoin-price",
        "Articles about the price of bitcoin",
        "bitcion pirce",
        "bitcoin price",
    ),
    (
        "hard-presidential-election",
        "Articles about a presidential election",
        "presidental eletcion",
        "presidential election",
    ),
    (
        "hard-harassment-allegations",
        "Articles about sexual harassment allegations",
        "sexual harasment alegations",
        "sexual harassment allegations",
    ),
    (
        "hard-artificial-intelligence",
        "Articles about artificial intelligence",
        "artifical inteligence",
        "artificial intelligence",
    ),
    (
        "hard-california-evacuation",
        "Articles about wildfire evacuations in California",
        "wildfire evacuaton califronia",
        "wildfire evacuation california",
    ),
    (
        "hard-cryptocurrency-exchange",
        "Articles about cryptocurrency exchanges",
        "cryptocurency exchnage",
        "cryptocurrency exchange",
    ),
    (
        "hard-chemical-weapons",
        "Articles about chemical weapons in Syria",
        "chemcial wepons syria",
        "chemical weapons syria",
    ),
    (
        "hard-renewable-energy",
        "Articles about renewable energy",
        "renewble enrgy",
        "renewable energy",
    ),
    (
        "hard-supreme-court-nominee",
        "Articles about a Supreme Court nominee",
        "suprme cuort nominee",
        "supreme court nominee",
    ),
]
KEYWORD = [
    ("kw-solar-eclipse", "Articles about the solar eclipse", "solar eclipse"),
    (
        "kw-pyeongchang-olympics",
        "Articles about the Pyeongchang Olympics",
        "pyeongchang olympics",
    ),
    ("kw-stephen-hawking", "Articles about Stephen Hawking", "stephen hawking"),
    (
        "kw-puerto-rico-power",
        "Articles about Puerto Rico's power outage",
        "puerto rico power outage",
    ),
    ("kw-anthem-protests", "Articles about NFL anthem protests", "nfl anthem protests"),
    (
        "kw-amazon-whole-foods",
        "Articles about Amazon and Whole Foods",
        "amazon whole foods",
    ),
    ("kw-paradise-papers", "Articles about the Paradise Papers", "paradise papers"),
    ("kw-disney-fox", "Articles about the Disney and Fox deal", "disney fox deal"),
    (
        "kw-starbucks-arrests",
        "Articles about the arrests at a Starbucks",
        "starbucks arrests",
    ),
    (
        "kw-uber-self-driving",
        "Articles about the Uber self-driving crash",
        "uber self driving crash",
    ),
]

# What each category's queries ask every fuzzy engine, declared before any run; the
# exact engines run the same behaviour without fuzziness.
BEHAVIOUR = {
    "typo": Behaviour("all", fuzziness=Fuzziness()),
    "hard-typo": Behaviour("all", fuzziness=Fuzziness()),
    "keyword": Behaviour("all", fuzziness=Fuzziness()),
}

HEADER = """schema_version: 1
id: cc_news_fuzzy_v1
name: "cc-news fuzzy v1"
description: "Typo-tolerant search over cc-news: 30 queries, 10 with one misspelt word, 10 harder, 10 spelled correctly"
version: "2.0.0"

corpus:
  name: cc-news-canonical@v1
"""


def build_suite(
    tokens: Tokenizer, narratives: Mapping[str, str], plain_tokens: Tokenizer
) -> str:
    require_narratives(narratives, [entry[0] for entry in TYPO + HARD_TYPO + KEYWORD])
    paradedb = ParadeDB(tokens, plain_tokens)
    queries = [
        _query(q, "typo", d, typed, spelled, paradedb) for q, d, typed, spelled in TYPO
    ]
    queries += [
        _query(q, "hard-typo", d, typed, spelled, paradedb)
        for q, d, typed, spelled in HARD_TYPO
    ]
    queries += [_query(q, "keyword", d, text, text, paradedb) for q, d, text in KEYWORD]
    return render_suite(
        header=HEADER, queries=[replace(q, narrative=narratives[q.id]) for q in queries]
    )


def _query(
    query_id: str,
    category: str,
    description: str,
    typed: str,
    spelled: str,
    paradedb: ParadeDB,
) -> SuiteQuery:
    fuzzy = SearchQuery(typed, BEHAVIOUR[category])
    exact = SearchQuery(typed, fuzzy.behaviour.without_fuzziness())
    engines = [
        ("pg-fuzzy", native(fuzzy)),
        ("tiger-fuzzy", tiger(fuzzy)),
        ("paradedb-fuzzy", paradedb.block(fuzzy)),
        ("es-fuzzy", elasticsearch(fuzzy)),
        ("paradedb-fuzzy-plain", paradedb.fuzzy_plain_block(fuzzy)),
        ("es-fuzzy-plain", elasticsearch_fuzzy_plain(fuzzy)),
        ("pg-trgm", trigram_title(fuzzy)),
        ("pg-gin", native(exact)),
        ("paradedb", paradedb.block(exact)),
        ("tiger", tiger(exact)),
        ("elasticsearch", elasticsearch(exact)),
        ("pg-gin-spelled", native(SearchQuery(spelled, exact.behaviour))),
    ]
    return SuiteQuery(query_id, typed, description, category, fuzzy.behaviour, engines)


if __name__ == "__main__":
    tokens = ParadeDBTokens.load(TOKENS)
    plain_tokens = ParadeDBTokens.load(PLAIN_TOKENS, PDB_PLAIN_TOKENIZER)
    OUT.write_text(build_suite(tokens, load_narratives(NARRATIVES), plain_tokens))
    tokens.save()
    plain_tokens.save()
    print("queries written to", OUT)
