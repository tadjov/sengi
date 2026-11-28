"""Writes tracks/cc-news/semantic-hybrid/suite.yaml: 30 natural-language queries, run
by keyword, vector and hybrid engines.

The texts are fixed: the committed query vectors are looked up by them.
"""

from collections.abc import Mapping
from dataclasses import replace
from pathlib import Path

from query_adapters import (
    Behaviour,
    ParadeDB,
    ParadeDBTokens,
    SearchQuery,
    Tokenizer,
    elasticsearch,
    elasticsearch_linear,
    knn,
    native,
    native_rrf,
    nearest,
    paradedb_rrf,
    tiger,
    tiger_rrf,
)
from suite_yaml import SuiteQuery, load_narratives, render_suite, require_narratives

SCRIPTS = Path(__file__).resolve().parent
OUT = SCRIPTS.parent / "tracks/cc-news/semantic-hybrid/suite.yaml"
TOKENS = SCRIPTS / "paradedb_tokens.json"
NARRATIVES = SCRIPTS / "narratives" / "cc_news_hybrid.yaml"

# (id, description, text)
KEYWORD = [
    (
        "kw-catalonia-referendum",
        "Articles about the Catalan independence referendum",
        "catalonia independence referendum",
    ),
    ("kw-rohingya-refugees", "Articles about Rohingya refugees", "rohingya refugees"),
    (
        "kw-tax-reform-bill",
        "Articles about the Republican tax bill",
        "republican tax bill",
    ),
    (
        "kw-parkland-shooting",
        "Articles about the Parkland school shooting",
        "parkland school shooting",
    ),
    (
        "kw-royal-wedding",
        "Articles about the royal wedding of Prince Harry and Meghan Markle",
        "royal wedding",
    ),
    (
        "kw-world-cup-russia",
        "Articles about the 2018 World Cup in Russia",
        "world cup russia",
    ),
    (
        "kw-trump-kim-summit",
        "Articles about the summit between Donald Trump and Kim Jong Un",
        "trump kim summit",
    ),
    (
        "kw-amazon-hq2",
        "Articles about Amazon's search for a second headquarters",
        "amazon second headquarters",
    ),
    (
        "kw-hawaii-missile-alert",
        "Articles about the false missile alert in Hawaii",
        "hawaii missile alert",
    ),
    (
        "kw-weinstein-allegations",
        "Articles about the allegations against Harvey Weinstein",
        "harvey weinstein allegations",
    ),
]
QUESTION = [
    (
        "q-thai-cave-boys",
        "Articles about the rescue of the boys trapped in a Thai cave",
        "how were the boys trapped in the thai cave rescued",
    ),
    (
        "q-bees-dying",
        "Articles about why honeybees are dying",
        "why are honeybees dying",
    ),
    (
        "q-tariffs-farmers",
        "Articles about how tariffs hurt American farmers",
        "how do tariffs hurt american farmers",
    ),
    (
        "q-government-shutdown",
        "Articles about why the US government shut down",
        "why did the us government shut down",
    ),
    (
        "q-vaping-teens",
        "Articles about the dangers of vaping for teenagers",
        "is vaping dangerous for teenagers",
    ),
    (
        "q-venezuela-economy",
        "Articles about the collapse of Venezuela's economy",
        "why is venezuela's economy collapsing",
    ),
    (
        "q-electric-cars",
        "Articles about whether electric cars can replace petrol cars",
        "can electric cars replace petrol cars",
    ),
    (
        "q-toys-r-us",
        "Articles about why Toys R Us went out of business",
        "why did toys r us go out of business",
    ),
    (
        "q-irish-border",
        "Articles about how Brexit affects the Irish border",
        "how will brexit affect the irish border",
    ),
    (
        "q-crispr-embryos",
        "Articles about the safety of gene editing human embryos",
        "is gene editing of human embryos safe",
    ),
]
DESCRIPTIVE = [
    (
        "desc-automation",
        "Articles about automation replacing human jobs",
        "machines taking over work that people used to do",
    ),
    (
        "desc-cord-cutting",
        "Articles about cord-cutting: viewers leaving cable for streaming",
        "people cancelling their cable subscriptions for online streaming",
    ),
    (
        "desc-flint-water",
        "Articles about the Flint water crisis",
        "a city whose drinking water was contaminated with lead from old pipes",
    ),
    (
        "desc-tech-taxes-europe",
        "Articles about US tech companies' taxes in Europe",
        "big american technology companies paying too little tax in europe",
    ),
    (
        "desc-plastic-oceans",
        "Articles about plastic pollution in the oceans",
        "plastic waste ending up in the sea and harming marine life",
    ),
    (
        "desc-arctic-ice",
        "Articles about the melting of Arctic sea ice",
        "ice melting at the north pole",
    ),
    (
        "desc-fake-news",
        "Articles about fake news and disinformation aimed at voters",
        "false stories spread online to influence voters",
    ),
    (
        "desc-gig-economy",
        "Articles about the gig economy",
        "workers paid per task through apps without employee benefits",
    ),
    (
        "desc-superbugs",
        "Articles about antibiotic resistance",
        "bacteria that medicines no longer kill",
    ),
    (
        "desc-wildfire-evacuations",
        "Articles about wildfire evacuations",
        "forest fires forcing thousands to flee their homes",
    ),
]

# What each category's keyword search asks every engine, its hybrids' keyword legs
# included, declared before any run. Questions and descriptions match any word: the
# engines' stoplists differ (Postgres drops 127 words, Elasticsearch and ParadeDB
# Lucene's 33), so requiring every word would make the stoplist a filter.
BEHAVIOUR = {
    "keyword": Behaviour("all"),
    "question": Behaviour("any"),
    "descriptive": Behaviour("any"),
}

HEADER = """schema_version: 1
id: cc_news_semantic_hybrid_v1
name: "cc-news semantic and hybrid v1"
description: "Keyword, vector and hybrid search over cc-news: 30 natural-language queries, 10 keyword, 10 question, 10 descriptive"
version: "2.0.0"

corpus:
  name: cc-news-canonical@v1
"""


def build_suite(tokens: Tokenizer, narratives: Mapping[str, str]) -> str:
    require_narratives(
        narratives, [entry[0] for entry in KEYWORD + QUESTION + DESCRIPTIVE]
    )
    paradedb = ParadeDB(tokens)
    queries = [_query(q, "keyword", d, t, paradedb) for q, d, t in KEYWORD]
    queries += [_query(q, "question", d, t, paradedb) for q, d, t in QUESTION]
    queries += [_query(q, "descriptive", d, t, paradedb) for q, d, t in DESCRIPTIVE]
    return render_suite(
        header=HEADER, queries=[replace(q, narrative=narratives[q.id]) for q in queries]
    )


def _query(
    query_id: str, category: str, description: str, text: str, paradedb: ParadeDB
) -> SuiteQuery:
    query = SearchQuery(text, BEHAVIOUR[category])
    engines = [
        ("pg-gin", native(query)),
        ("paradedb", paradedb.block(query)),
        ("tiger", tiger(query)),
        ("elasticsearch", elasticsearch(query)),
        ("pg-hnsw", nearest(query)),
        ("paradedb-hnsw", nearest(query)),
        ("tiger-hnsw", nearest(query)),
        ("es-knn", knn(query)),
        ("es-linear", elasticsearch_linear(query)),
        ("pg-rrf", native_rrf(query)),
        ("paradedb-rrf", paradedb_rrf(query, paradedb)),
        ("tiger-rrf", tiger_rrf(query)),
    ]
    return SuiteQuery(query_id, text, description, category, query.behaviour, engines)


if __name__ == "__main__":
    tokens = ParadeDBTokens.load(TOKENS)
    OUT.write_text(build_suite(tokens, load_narratives(NARRATIVES)))
    tokens.save()
    print("queries written to", OUT)
