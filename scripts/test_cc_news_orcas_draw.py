import gzip
import hashlib
from collections.abc import Mapping
from dataclasses import dataclass, field
from pathlib import Path

import pytest

from cc_news_orcas_draw import (
    ClickedQuery,
    Draw,
    Misspelling,
    corpus_outlet,
    news_article_outlet,
    draw_queries,
    draw_record,
    find_misspellings,
    read_news_queries,
)

DOMAINS = frozenset({"reuters.com", "cnn.com", "foxnews.com", "bbc.co.uk"})
STORY = "https://www.reuters.com/article/id123"

# Articles holding each word. A word left out is in none, as a typo usually is.
ARTICLES = {
    "volcano": 900,
    "eruption": 700,
    "hawaii": 5000,
    "election": 30000,
    "results": 60000,
    "fox": 4000,
    "hunting": 3000,
    "ban": 20000,
    "news": 120000,
    "bank": 40000,
    "holiday": 9000,
    "weather": 26000,
    "radar": 3400,
    "community": 50000,
    "garden": 12000,
    "show": 90000,
    "offender": 800,
    "registry": 940,
    "tariffs": 8000,
    "tariff": 80000,
    "steel": 9000,
    "bitcoin": 1800,
    "mining": 6000,
    "measles": 400,
    "outbreak": 2500,
    "symptoms": 4200,
    "vaccine": 3000,
    "spreading": 4000,
    "why": 150000,
    "is": 480000,
    "the": 620000,
    "in": 595000,
    "europe": 30000,
    "quokka": 19,
    "axolotl": 20,
    "habitat": 2000,
    "glacier": 600,
    "melt": 1500,
    "retreat": 5000,
    "tourism": 7000,
    "amendment": 4500,
    "trail": 400,
    "trial": 45000,
    "wolves": 700,
    "wolf": 3000,
    "running": 35000,
    "amend": 500,
    "fifth": 12000,
    "foxnews": 12000,
}


@dataclass(frozen=True)
class FakeCorpus:
    articles: Mapping[str, int] = field(default_factory=lambda: ARTICLES)
    domains: frozenset[str] = DOMAINS

    def publisher_domains(self) -> frozenset[str]:
        return self.domains

    def word_article_counts(self) -> Mapping[str, int]:
        return self.articles


def clicked(qid: str, text: str, *urls: str) -> ClickedQuery:
    return ClickedQuery(qid, text, urls or (STORY,))


def draw(
    *queries: ClickedQuery, editorial: tuple[str, ...] = (), seed: int = 7
) -> Draw:
    return draw_queries(
        queries=queries, corpus=FakeCorpus(), editorial_queries=editorial, seed=seed
    )


def listed(result: Draw) -> dict[str, list[str]]:
    return {
        stratum: [candidate.text for candidate in candidates]
        for stratum, candidates in result.listed.items()
    }


def stratum_of(result: Draw, text: str) -> str | None:
    found = [stratum for stratum, texts in listed(result).items() if text in texts]
    assert len(found) <= 1
    return found[0] if found else None


@pytest.mark.parametrize(
    ("url", "outlet"),
    [
        ("https://www.reuters.com/article/x", "reuters.com"),
        ("http://news.bbc.co.uk/2/hi/1.stm", "bbc.co.uk"),
        ("https://notreuters.com/article/x", None),
        ("https://reuters.com.example.org/x", None),
        ("https://en.wikipedia.org/wiki/Reuters", None),
    ],
)
def test_a_click_is_news_only_on_a_corpus_outlet_or_its_subdomain(
    url: str, outlet: str | None
) -> None:
    assert corpus_outlet(url, DOMAINS) == outlet


@pytest.mark.parametrize(
    ("url", "outlet"),
    [
        ("https://www.cnn.com/2018/05/04/us/volcano/index.html", "cnn.com"),
        ("https://www.cnn.com/2019/volcano", "cnn.com"),
        ("https://www.cnn.com/health/volcano", None),
        ("https://www.cnn.com/2016/05/04/us/volcano", None),
        ("https://www.cnn.com/volcano-2018", None),
        ("https://en.wikipedia.org/2018/volcano", None),
    ],
)
def test_news_intent_needs_a_dated_article_of_the_corpus_years_on_an_outlet(
    url: str, outlet: str | None
) -> None:
    assert news_article_outlet(url, DOMAINS) == outlet


def test_news_queries_carry_every_clicked_url_even_when_rows_are_apart(
    tmp_path: Path,
) -> None:
    orcas = tmp_path / "orcas.tsv.gz"
    rows = [
        ("1", "volcano eruption", "D1", "https://en.wikipedia.org/wiki/Volcano"),
        ("2", "pasta recipe", "D2", "https://cooking.example.org/pasta"),
        ("1", "volcano eruption", "D3", "https://www.cnn.com/2018/05/04/volcano"),
        ("3", "cnn weather", "D4", "https://www.cnn.com/weather"),
    ]
    with gzip.open(orcas, "wt", encoding="utf-8") as file:
        file.writelines("\t".join(row) + "\n" for row in rows)

    queries, queries_in_file = read_news_queries(orcas, DOMAINS)

    assert queries == [
        ClickedQuery(
            "1",
            "volcano eruption",
            (
                "https://en.wikipedia.org/wiki/Volcano",
                "https://www.cnn.com/2018/05/04/volcano",
            ),
        )
    ]
    assert queries_in_file == 3


@pytest.mark.parametrize(
    ("text", "kept"),
    [
        ("cnn election results", False),
        ("fox news election results", False),
        ("fox hunting ban", True),
        ("bank holiday login", False),
        ("weather.com radar", False),
        ("weather radar live stream", False),
        ("community garden show", True),
    ],
)
def test_a_query_naming_an_outlet_or_asking_for_a_site_is_dropped(
    text: str, kept: bool
) -> None:
    result = draw(clicked("1", text))

    assert (stratum_of(result, text) is not None) == kept
    assert result.filter_counts["not_navigational"] == int(kept)


def test_a_misspelled_outlet_name_is_navigational() -> None:
    result = draw(
        clicked("1", "foxnwes election results", "https://www.foxnews.com/politics"),
        clicked("2", "electoin results", "https://www.cnn.com/election/results"),
    )

    assert listed(result)["fuzzy"] == ["electoin results"]
    assert result.filter_counts["not_navigational"] == 1


@pytest.mark.parametrize(
    ("text", "kept"), [("porn ban", False), ("offender registry", True)]
)
def test_an_adult_query_is_dropped(text: str, kept: bool) -> None:
    result = draw(clicked("1", text))

    assert (stratum_of(result, text) is not None) == kept
    assert result.filter_counts["not_adult"] == int(kept)


def test_a_query_is_dropped_when_an_editorial_query_holds_its_topic_word() -> None:
    result = draw(
        clicked("1", "bitcoin mining"),
        clicked("2", "volcano bank"),
        editorial=("bitcoin price", "bank holiday"),
    )

    # bank is in an editorial query too, but volcano is the rarer word.
    assert listed(result)["fts"] == ["volcano bank"]
    assert result.filter_counts["not_editorial_topic"] == 1


@pytest.mark.parametrize(
    ("text", "stratum"),
    [
        ("volcano", "fts"),
        ("hawaii volcano eruption", "fts"),
        ("hawaii volcano eruption results", "semantic-hybrid"),
        ("why is measles spreading", "semantic-hybrid"),
        ("is measles spreading", "semantic-hybrid"),
        ("measles outbreak?", "semantic-hybrid"),
        ("volcano zzyzx", None),
        ("volcano 2018", None),
        ("why is the zzyzx in europe", None),
    ],
)
def test_form_decides_the_stratum_and_an_unknown_word_leaves_none(
    text: str, stratum: str | None
) -> None:
    assert stratum_of(draw(clicked("1", text)), text) == stratum


def test_a_misspelled_query_is_fuzzy_whatever_its_length() -> None:
    amendment = "https://www.reuters.com/article/fifth-amendment-explained"
    result = draw(
        clicked("1", "fifth amandment", amendment),
        clicked("2", "why is the fifth amandment in the news", amendment),
    )

    assert sorted(listed(result)["fuzzy"]) == [
        "fifth amandment",
        "why is the fifth amandment in the news",
    ]
    short = next(c for c in result.listed["fuzzy"] if c.text == "fifth amandment")
    assert short.misspellings == (Misspelling("amandment", "amendment"),)
    assert short.corrected == "fifth amendment"
    assert short.topic_word == "amendment"


def test_a_typo_the_corpus_also_holds_is_fuzzy_and_never_fts() -> None:
    result = draw(
        clicked("1", "wolves trail", "https://www.cnn.com/2018/wolves-trial-verdict")
    )

    assert stratum_of(result, "wolves trail") == "fuzzy"
    assert result.listed["fuzzy"][0].corrected == "wolves trial"


@pytest.mark.parametrize(
    ("text", "url", "stratum"),
    [
        ("axolotl habitat", STORY, "fts"),
        ("quokka habitat", STORY, None),
        ("why is the axolotl habitat in europe", STORY, "semantic-hybrid"),
        ("why is the quokka habitat in europe", STORY, None),
        ("axolotl habitta", "https://www.cnn.com/axolotl-habitat", "fuzzy"),
        ("quokka habitta", "https://www.cnn.com/quokka-habitat", None),
    ],
)
def test_every_stratum_needs_the_topic_word_in_twenty_articles(
    text: str, url: str, stratum: str | None
) -> None:
    assert stratum_of(draw(clicked("1", text, url)), text) == stratum


def test_a_topic_word_is_listed_at_most_twice_per_stratum() -> None:
    queries = [
        clicked("1", "glacier melt"),
        clicked("2", "glacier retreat"),
        clicked("3", "glacier tourism"),
        clicked("4", "why is the glacier in retreat"),
        clicked("5", "volcano tourism"),
    ]

    result = draw(*queries)

    glacier_queries = [text for text in listed(result)["fts"] if "glacier" in text]
    assert len(glacier_queries) == 2
    assert "volcano tourism" in listed(result)["fts"]
    assert listed(result)["semantic-hybrid"] == ["why is the glacier in retreat"]
    first_two = sorted(queries[:3], key=lambda q: sha256_order(7, q.qid))[:2]
    assert glacier_queries == [query.text for query in first_two]
    assert result.stratum_counts["fts"]["topic_covered"] == 4
    assert result.stratum_counts["fts"]["after_topic_cap"] == 3


def sha256_order(seed: int, qid: str) -> str:
    return hashlib.sha256(f"{seed}:{qid}".encode()).hexdigest()


def test_the_order_is_the_seeded_hash_of_the_qid_whatever_the_input_order() -> None:
    words = [word for word, count in ARTICLES.items() if 20 <= count < 10000]
    queries = [clicked(str(100 + i), word) for i, word in enumerate(words)]

    forward = listed(draw(*queries, seed=11))["fts"]
    backward = listed(draw(*reversed(queries), seed=11))["fts"]
    other_seed = listed(draw(*queries, seed=12))["fts"]

    expected = sorted(queries, key=lambda q: sha256_order(11, q.qid))
    assert forward == [query.text for query in expected][: len(forward)]
    assert backward == forward
    assert other_seed != forward


def test_the_form_counts_cover_every_filtered_query() -> None:
    result = draw(
        clicked("1", "volcano eruption"),
        clicked("2", "volcano zzyzx"),
        clicked("3", "why is measles spreading"),
        clicked("4", "fifth amandment", "https://www.cnn.com/fifth-amendment"),
        clicked("5", "cnn election results"),
    )

    assert result.form_counts == {"short": 2, "question_or_long": 1, "misspelled": 1}


def test_the_record_marks_a_question_so_its_suite_can_file_it_as_one() -> None:
    result = draw(
        clicked("1", "why is measles spreading"),
        clicked("2", "measles outbreak vaccine spreading"),
    )

    rows = draw_record(result, orcas_sha256="", orcas_queries=2)["strata"]
    questions = {
        row["query"]: row.get("question", False) for row in rows["semantic-hybrid"]
    }
    assert questions == {
        "why is measles spreading": True,
        "measles outbreak vaccine spreading": False,
    }


@pytest.mark.parametrize(
    ("text", "url", "expected"),
    [
        pytest.param(
            "fifth amandment",
            "https://www.cnn.com/fifth-amendment",
            [Misspelling("amandment", "amendment")],
            id="a typo the corpus lacks",
        ),
        pytest.param(
            "wolves trail",
            "https://www.cnn.com/wolves-trial",
            [Misspelling("trail", "trial")],
            id="a typo the corpus holds, the url word a hundred times as frequent",
        ),
        pytest.param(
            "steel tariffs",
            "https://www.cnn.com/steel-tariff",
            [],
            id="an inflection shares the stem",
        ),
        pytest.param(
            "hunting ban",
            "https://www.cnn.com/hunting-bank",
            [],
            id="a url word under a hundred times as frequent",
        ),
        pytest.param(
            "trail running",
            "https://www.cnn.com/trail-trial-running",
            [],
            id="the word itself is in a clicked url",
        ),
        pytest.param(
            "quokka habitat",
            "https://www.cnn.com/the-news-in-europe/habitat",
            [],
            id="frequent url words nowhere near the query word",
        ),
        pytest.param(
            "amendmant",
            "https://www.cnn.com/amend-the-fifth-amendment",
            [Misspelling("amendmant", "amendment")],
            id="the nearest qualifying url word is the intended spelling",
        ),
    ],
)
def test_misspellings(text: str, url: str, expected: list[Misspelling]) -> None:
    assert list(find_misspellings(clicked("1", text, url), ARTICLES)) == expected
