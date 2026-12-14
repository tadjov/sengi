"""Draws the real ORCAS queries for the cc-news tracks: 30 per stratum in a seeded order.

Reads the ORCAS click file (qid, query, did, url) and writes the draw with the count
left after every filter. The draw is blind to the engines: it runs no search, and reads
from native Postgres only the corpus's publisher domains and its word lexicon.
"""

import argparse
import gzip
import hashlib
import re
from collections import Counter, defaultdict
from collections.abc import Iterable, Iterator, Mapping, Sequence
from dataclasses import dataclass, field
from functools import cache
from itertools import pairwise
from pathlib import Path
from typing import Literal, Protocol
from urllib.parse import unquote, urlsplit

import psycopg
import snowballstemmer
import yaml

import cc_news_fts_suite
import cc_news_fuzzy_suite
import cc_news_hybrid_suite

Stratum = Literal["fts", "semantic-hybrid", "fuzzy"]
Form = Literal["short", "question_or_long", "misspelled"]

SCRIPTS = Path(__file__).resolve().parent
OUT = SCRIPTS.parent / "datasets/cc-news/real-queries/orcas-draw.yaml"
NATIVE = "postgresql://news_user:news_password@127.0.0.1:54320/news_db"

SEED = 20261206
STRATA: tuple[Stratum, ...] = ("fts", "semantic-hybrid", "fuzzy")
FORMS: tuple[Form, ...] = ("short", "question_or_long", "misspelled")
STRATUM_FORMS: Mapping[Stratum, Form] = {
    "fts": "short",
    "semantic-hybrid": "question_or_long",
    "fuzzy": "misspelled",
}
FILTERS = ("news_intent", "not_navigational", "not_adult", "not_editorial_topic")
DRAWN_PER_STRATUM = 20
LISTED_PER_STRATUM = 30
TOPIC_CAP = 2
SHORT_MAX_WORDS = 3
MIN_TOPIC_ARTICLES = 20
INTENDED_TIMES_AS_FREQUENT = 100
REVIEW_URLS = 5
# The years cc-news-canonical v1 covers (2017-01 to 2019-08).
CORPUS_YEARS = frozenset({"2017", "2018", "2019"})

# PostgreSQL's english.stop: the words plainto_tsquery('english', ...) drops.
STOPWORDS = frozenset(
    """i me my myself we our ours ourselves you your yours yourself yourselves he him his
    himself she her hers herself it its itself they them their theirs themselves what
    which who whom this that these those am is are was were be been being have has had
    having do does did doing a an the and but if or because as until while of at by
    for with about against between into through during before after above below to
    from up down in out on off over under again further then once here there when
    where why how all any both each few more most other some such no nor not only own
    same so than too very s t can will just don should now""".split()  # noqa: SIM905
)
QUESTION_OPENERS = frozenset(
    """what who whom whose which when where why how is are was were am do does did can
    could should would will shall may might must has have had""".split()  # noqa: SIM905
)
SITE_REQUEST_WORDS = frozenset({"login", "signin", "homepage", "website", "www"})
SITE_REQUEST_PHRASES = ("log in", "sign in", "live stream", "web site")
SITE_REQUEST_SUFFIXES = (".com", ".org", ".net")
ADULT_WORDS = frozenset(
    """porn porno pornhub xxx sex sexy nude nudes naked erotic escort escorts hentai milf
    boobs tits pussy cock dick blowjob anal orgasm fetish bdsm stripper xvideos xnxx""".split()  # noqa: SIM905
)

_WORD = re.compile(r"[^\W_]+")
_LEXICON_WORD = re.compile(r"[a-z]+")
_STEMMER = snowballstemmer.stemmer("english")


@dataclass(frozen=True, slots=True)
class ClickedQuery:
    qid: str
    text: str
    urls: tuple[str, ...]


@dataclass(frozen=True, slots=True)
class Misspelling:
    typed: str
    intended: str


@dataclass(frozen=True, slots=True)
class Candidate:
    """A query that passed the filters. Its topic word is that of the corrected text."""

    qid: str
    text: str
    urls: tuple[str, ...]
    misspellings: tuple[Misspelling, ...]
    corrected: str
    topic_word: str
    topic_articles: int


@dataclass(slots=True)
class Draw:
    seed: int
    filter_counts: dict[str, int] = field(default_factory=dict)
    form_counts: dict[Form, int] = field(default_factory=dict)
    stratum_counts: dict[Stratum, dict[str, int]] = field(default_factory=dict)
    listed: dict[Stratum, list[Candidate]] = field(default_factory=dict)


class Corpus(Protocol):
    def publisher_domains(self) -> frozenset[str]: ...

    def word_article_counts(self) -> Mapping[str, int]:
        """The unstemmed corpus lexicon: each word and the articles holding it."""
        ...


class NativePostgres:
    def __init__(self, connection_string: str) -> None:
        self._connection = psycopg.connect(connection_string, autocommit=True)
        self._connection.execute("SET default_transaction_read_only = on")

    def close(self) -> None:
        self._connection.close()

    def publisher_domains(self) -> frozenset[str]:
        rows = self._connection.execute(
            "SELECT DISTINCT publisher_domain FROM articles"
        ).fetchall()
        return frozenset(domain for (domain,) in rows if domain)

    def word_article_counts(self) -> Mapping[str, int]:
        rows = self._connection.execute("SELECT word, ndoc FROM corpus_words")
        return dict(rows.fetchall())


def words_of(text: str) -> list[str]:
    return _WORD.findall(text.lower())


def content_words(text: str) -> list[str]:
    return [word for word in words_of(text) if word not in STOPWORDS]


def editorial_query_texts() -> list[str]:
    """The 90 editorial queries, the fuzzy ones both as typed and as spelled."""
    fts, hybrid, fuzzy = cc_news_fts_suite, cc_news_hybrid_suite, cc_news_fuzzy_suite
    texts = [
        text
        for _, _, text in fts.KEYWORD
        + fts.PHRASE
        + fts.MULTI_FIELD
        + fts.TITLE_QUERIES
        + hybrid.KEYWORD
        + hybrid.QUESTION
        + hybrid.DESCRIPTIVE
        + fuzzy.KEYWORD
    ]
    texts += [boolean.text for _, _, boolean in fts.BOOLEAN]
    for _, _, typed, spelled in fuzzy.TYPO + fuzzy.HARD_TYPO:
        texts += [typed, spelled]
    return texts


def outlet_names(publisher_domains: Iterable[str]) -> frozenset[str]:
    """Each outlet's domain label: foxnews for foxnews.com, gov for www.gov.uk."""
    names = set()
    for domain in publisher_domains:
        labels = [label for label in domain.lower().split(".") if label != "www"]
        if len(labels) > 1 and not labels[-1].isdigit():
            names.add(labels[0])
    return frozenset(names)


def corpus_outlet(url: str, publisher_domains: frozenset[str]) -> str | None:
    """The corpus publisher a url belongs to: its host or a parent domain of it."""
    try:
        host = (urlsplit(url).hostname or "").lower()
    except ValueError:
        return None
    labels = host.split(".")
    for start in range(len(labels) - 1):
        domain = ".".join(labels[start:])
        if domain in publisher_domains:
            return domain
    return None


def news_article_outlet(url: str, publisher_domains: frozenset[str]) -> str | None:
    """The corpus outlet of a clicked news article: a url on a corpus outlet whose path
    holds a year of the corpus as a segment, as dated article urls do (/2018/05/04/).
    Domain alone is not news intent: the corpus's publishers include webmd.com,
    google.com and amazon.com, whose clicks are mostly health, search and shopping."""
    outlet = corpus_outlet(url, publisher_domains)
    if outlet is None:
        return None
    try:
        segments = urlsplit(url).path.split("/")
    except ValueError:
        return None
    return outlet if CORPUS_YEARS.intersection(segments) else None


def read_news_queries(
    orcas: Path, publisher_domains: frozenset[str]
) -> tuple[list[ClickedQuery], int]:
    """The queries with a click on a dated article of a corpus outlet, each with all its clicked urls, and
    the number of queries in the file. A query's rows are not always adjacent, so the
    file is read twice rather than held in memory."""
    all_qids: set[str] = set()
    news_qids: set[str] = set()
    for qid, _, url in _orcas_rows(orcas):
        all_qids.add(qid)
        if qid not in news_qids and news_article_outlet(url, publisher_domains):
            news_qids.add(qid)

    texts: dict[str, str] = {}
    urls: dict[str, list[str]] = defaultdict(list)
    for qid, text, url in _orcas_rows(orcas):
        if qid in news_qids:
            texts[qid] = text
            urls[qid].append(url)
    queries = [ClickedQuery(qid, texts[qid], tuple(urls[qid])) for qid in texts]
    return queries, len(all_qids)


def _orcas_rows(orcas: Path) -> Iterator[tuple[str, str, str]]:
    with gzip.open(orcas, "rt", encoding="utf-8", errors="replace") as rows:
        for row in rows:
            columns = row.rstrip("\n").split("\t")
            if len(columns) == 4:
                yield columns[0], columns[1], columns[3]


def is_navigational(text: str, outlets: frozenset[str]) -> bool:
    lowered = text.lower()
    words = words_of(text)
    joined_pairs = [first + second for first, second in pairwise(words)]
    return (
        any(word in outlets or word in SITE_REQUEST_WORDS for word in words)
        or any(pair in outlets for pair in joined_pairs)
        or any(phrase in lowered for phrase in SITE_REQUEST_PHRASES)
        or any(suffix in lowered for suffix in SITE_REQUEST_SUFFIXES)
    )


def is_adult(text: str) -> bool:
    return any(word in ADULT_WORDS for word in words_of(text))


def is_question(text: str) -> bool:
    words = words_of(text)
    return text.rstrip().endswith("?") or (bool(words) and words[0] in QUESTION_OPENERS)


def find_misspellings(
    query: ClickedQuery, article_counts: Mapping[str, int]
) -> tuple[Misspelling, ...]:
    """The query's misspelled words, each with the clicked-url word it stands for.

    A word is misspelled when no clicked url holds it and one holds a content word
    that is at least INTENDED_TIMES_AS_FREQUENT times as frequent in the corpus, has
    another Snowball stem and is within typo reach. The nearest such url word is the
    intended spelling, the more frequent one on a tie. Only a word of letters a to z
    can be misspelled, since the lexicon holds no other kind.
    """
    url_words = {word for url in query.urls for word in _url_words(url)}
    spellings = [
        word for word in url_words if word in article_counts and word not in STOPWORDS
    ]
    found: dict[str, Misspelling] = {}
    for typed in words_of(query.text):
        if typed in found or typed in url_words or not _LEXICON_WORD.fullmatch(typed):
            continue
        intended = _intended_spelling(typed, spellings, article_counts)
        if intended:
            found[typed] = Misspelling(typed, intended)
    return tuple(found.values())


def _url_words(url: str) -> list[str]:
    try:
        parts = urlsplit(url)
    except ValueError:
        return []
    return words_of(unquote(f"{parts.hostname or ''} {parts.path}"))


def _intended_spelling(
    typed: str, spellings: Iterable[str], article_counts: Mapping[str, int]
) -> str | None:
    minimum = INTENDED_TIMES_AS_FREQUENT * article_counts.get(typed, 0)
    nearest: tuple[int, int, str] | None = None
    for word in spellings:
        if article_counts[word] < minimum:
            continue
        fewest_edits = abs(len(typed) - len(word))
        if not _within_typo_reach(typed, word, fewest_edits):
            continue
        distance = edit_distance(typed, word)
        if not _within_typo_reach(typed, word, distance):
            continue
        if _stem(word) == _stem(typed):
            continue
        rank = (distance, -article_counts[word], word)
        if nearest is None or rank < nearest:
            nearest = rank
    return nearest[2] if nearest else None


def _within_typo_reach(typed: str, intended: str, distance: int) -> bool:
    """Fewer than half the letters of the longer word are edited. Any frequent url
    word would otherwise pass as the spelling of any rare query word. The reach
    grows with the word and passes the fuzzy engines' budget of two edits from
    seven letters on, so it does not select the typos they can repair."""
    return 2 * distance < max(len(typed), len(intended))


@cache
def _stem(word: str) -> str:
    return _STEMMER.stemWord(word)


def edit_distance(first: str, second: str) -> int:
    """Edits between two words, a swap of two neighbouring letters counting as one, as
    the fuzzy engines count them."""
    previous_two: list[int] = []
    previous = list(range(len(second) + 1))
    for i, a in enumerate(first, 1):
        current = [i]
        for j, b in enumerate(second, 1):
            cost = min(previous[j] + 1, current[j - 1] + 1, previous[j - 1] + (a != b))
            if i > 1 and j > 1 and a == second[j - 2] and first[i - 2] == b:
                cost = min(cost, previous_two[j - 2] + 1)
            current.append(cost)
        previous_two, previous = previous, current
    return previous[-1]


def corrected_text(text: str, misspellings: Sequence[Misspelling]) -> str:
    intended = {m.typed: m.intended for m in misspellings}
    return " ".join(intended.get(word, word) for word in words_of(text))


def topic_word(text: str, article_counts: Mapping[str, int]) -> str | None:
    """The content word in the fewest articles, the first in the alphabet on a tie."""
    words = content_words(text)
    if not words:
        return None
    return min(words, key=lambda word: (article_counts.get(word, 0), word))


def seeded_order(seed: int, qid: str) -> str:
    return hashlib.sha256(f"{seed}:{qid}".encode()).hexdigest()


def draw_queries(
    *,
    queries: Iterable[ClickedQuery],
    corpus: Corpus,
    editorial_queries: Sequence[str],
    seed: int = SEED,
) -> Draw:
    """Filters the news-intent queries, sends each to the stratum its form fits and
    lists each stratum's first queries in seeded order, at most TOPIC_CAP per topic
    word. Nothing here asks what an engine returns."""
    article_counts = corpus.word_article_counts()
    outlets = outlet_names(corpus.publisher_domains())
    editorial_topics = {
        word for text in editorial_queries for word in content_words(text)
    }
    counts: Counter[str] = Counter()
    candidates: list[Candidate] = []
    for query in queries:
        counts["news_intent"] += 1
        misspellings = find_misspellings(query, article_counts)
        corrected = corrected_text(query.text, misspellings)
        # As typed and as meant: a misspelled outlet name still asks for the outlet.
        spellings = (query.text, corrected)
        if any(is_navigational(text, outlets) for text in spellings):
            continue
        counts["not_navigational"] += 1
        if any(is_adult(text) for text in spellings):
            continue
        counts["not_adult"] += 1
        topic = topic_word(corrected, article_counts)
        if topic is None or topic in editorial_topics:
            continue
        counts["not_editorial_topic"] += 1
        candidates.append(
            Candidate(
                qid=query.qid,
                text=query.text,
                urls=query.urls,
                misspellings=misspellings,
                corrected=corrected,
                topic_word=topic,
                topic_articles=article_counts.get(topic, 0),
            )
        )
    candidates.sort(key=lambda candidate: seeded_order(seed, candidate.qid))

    result = Draw(seed=seed)
    result.filter_counts = {name: counts[name] for name in FILTERS}
    result.form_counts = {
        form: sum(form_of(candidate) == form for candidate in candidates)
        for form in FORMS
    }
    for stratum, form in STRATUM_FORMS.items():
        formed = [c for c in candidates if form_of(c) == form]
        spelled = [c for c in formed if _spelled_as_the_stratum_asks(c, article_counts)]
        covered = [c for c in spelled if c.topic_articles >= MIN_TOPIC_ARTICLES]
        capped = _capped_per_topic(covered)
        result.stratum_counts[stratum] = {
            "form": len(formed),
            "spelling": len(spelled),
            "topic_covered": len(covered),
            "after_topic_cap": len(capped),
        }
        result.listed[stratum] = capped[:LISTED_PER_STRATUM]
    return result


def form_of(candidate: Candidate) -> Form:
    """A query with a misspelled word is misspelled whatever its length, so a typo
    the corpus also holds never reaches the other two strata."""
    if candidate.misspellings:
        return "misspelled"
    if is_question(candidate.text) or len(words_of(candidate.text)) > SHORT_MAX_WORDS:
        return "question_or_long"
    return "short"


def _spelled_as_the_stratum_asks(
    candidate: Candidate, article_counts: Mapping[str, int]
) -> bool:
    return bool(candidate.misspellings) or all(
        word in article_counts for word in words_of(candidate.text)
    )


def _capped_per_topic(ordered: Sequence[Candidate]) -> list[Candidate]:
    kept: list[Candidate] = []
    per_topic: Counter[str] = Counter()
    for candidate in ordered:
        if per_topic[candidate.topic_word] < TOPIC_CAP:
            per_topic[candidate.topic_word] += 1
            kept.append(candidate)
    return kept


def draw_record(draw: Draw, *, orcas_sha256: str, orcas_queries: int) -> dict:
    """The draw as the committed file holds it."""
    filtered = sum(draw.form_counts.values())
    misspelled = draw.stratum_counts["fuzzy"]
    return {
        "source": "ORCAS (Craswell et al., 2020, arXiv:2006.05324); see NOTICE.md",
        "seed": draw.seed,
        "orcas_sha256": orcas_sha256,
        "script_sha256": _sha256(Path(__file__)),
        "rules": {
            "order": "sha256(seed:qid), ascending",
            "topic_cap": TOPIC_CAP,
            "min_topic_articles": MIN_TOPIC_ARTICLES,
            "short_max_words": SHORT_MAX_WORDS,
            "misspelling": {
                "intended_times_as_frequent": INTENDED_TIMES_AS_FREQUENT,
                "typed_word_in_no_clicked_url": True,
                "intended_is_a_content_word": True,
                "reach": "edits < half the longer word's letters, a swap counting one",
            },
            "site_requests": sorted(
                [*SITE_REQUEST_WORDS, *SITE_REQUEST_PHRASES, *SITE_REQUEST_SUFFIXES]
            ),
        },
        "counts": {
            "orcas_queries": orcas_queries,
            **draw.filter_counts,
            "strata": {stratum: draw.stratum_counts[stratum] for stratum in STRATA},
        },
        "forms_after_filters": {
            form: {"count": count, "share": _share(count, filtered)}
            for form, count in draw.form_counts.items()
        },
        "misspelled_without_topic_coverage": {
            "count": misspelled["form"] - misspelled["topic_covered"],
            "share": _share(
                misspelled["form"] - misspelled["topic_covered"], misspelled["form"]
            ),
        },
        "strata": {
            stratum: [
                _listed_row(rank, candidate)
                for rank, candidate in enumerate(draw.listed[stratum], 1)
            ]
            for stratum in STRATA
        },
    }


def _share(count: int, total: int) -> float | None:
    return round(count / total, 4) if total else None


def _listed_row(rank: int, candidate: Candidate) -> dict:
    row: dict = {
        "rank": rank,
        "qid": candidate.qid,
        "query": candidate.text,
        "topic_word": candidate.topic_word,
        "topic_articles": candidate.topic_articles,
    }
    if is_question(candidate.text):
        row["question"] = True
    if candidate.misspellings:
        row["misspelled"] = [
            {"typed": m.typed, "intended": m.intended} for m in candidate.misspellings
        ]
        row["corrected_query"] = candidate.corrected
    return row


def review_sheet(draw: Draw) -> str:
    """The listed queries with their clicked urls, for a human to veto rows."""
    lines = [
        "# ORCAS draw review",
        "",
        (
            f"Seed {draw.seed}. Per stratum the first {LISTED_PER_STRATUM} in seeded"
            f" order: ranks 1 to {DRAWN_PER_STRATUM} are drawn, the rest are reserves."
            " Veto a row only as navigational, offensive, about a private person, or"
            " ungradeable."
        ),
    ]
    for stratum in STRATA:
        lines += ["", f"## {stratum}", ""]
        for rank, candidate in enumerate(draw.listed[stratum], 1):
            facts = [
                f"qid {candidate.qid}",
                f"topic {candidate.topic_word} ({candidate.topic_articles})",
            ]
            if candidate.misspellings:
                facts.append(f"corrected: {candidate.corrected}")
            lines.append(f"{rank}. [ ] `{candidate.text}` | " + " | ".join(facts))
            lines += [f"    - <{url}>" for url in candidate.urls[:REVIEW_URLS]]
    return "\n".join(lines) + "\n"


def _sha256(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as file:
        while chunk := file.read(1 << 20):
            digest.update(chunk)
    return digest.hexdigest()


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("orcas", type=Path, help="orcas.tsv.gz: qid, query, did, url")
    parser.add_argument("--seed", type=int, default=SEED)
    parser.add_argument("--postgres", default=NATIVE, help="native's connection string")
    parser.add_argument("--out", type=Path, default=OUT)
    parser.add_argument("--review", type=Path, help="where the review sheet goes")
    args = parser.parse_args()

    corpus = NativePostgres(args.postgres)
    try:
        queries, orcas_queries = read_news_queries(
            args.orcas, corpus.publisher_domains()
        )
        draw = draw_queries(
            queries=queries,
            corpus=corpus,
            editorial_queries=editorial_query_texts(),
            seed=args.seed,
        )
    finally:
        corpus.close()

    record = draw_record(
        draw, orcas_sha256=_sha256(args.orcas), orcas_queries=orcas_queries
    )
    args.out.parent.mkdir(parents=True, exist_ok=True)
    args.out.write_text(
        yaml.safe_dump(record, sort_keys=False, allow_unicode=True, width=100),
        encoding="utf-8",
    )
    print("draw written to", args.out)
    if args.review:
        args.review.parent.mkdir(parents=True, exist_ok=True)
        args.review.write_text(review_sheet(draw), encoding="utf-8")
        print("review sheet written to", args.review)


if __name__ == "__main__":
    main()
