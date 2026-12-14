"""Each engine's search templates, the adapters from a query's declared behaviour.

The cc-news suite generators declare per category what its queries ask: all words or
any, the fields and their boosts, phrase slop, fuzziness. Every engine's block comes
from here, so one declaration reaches the four engines, each in the form its own
documentation gives for that behaviour.
"""

import json
import subprocess
from collections.abc import Callable, Mapping
from dataclasses import dataclass, field, replace
from pathlib import Path
from typing import Literal

Match = Literal["all", "any", "phrase", "boolean"]
Param = str | int
Tokenizer = Callable[[str], list[str]]

LIMIT = 100
ARTICLE_FIELDS: Mapping[str, int] = {"title": 3, "description": 2, "content": 1}
TITLE: Mapping[str, int] = {"title": 1}


@dataclass(frozen=True, slots=True)
class Fuzziness:
    """Elasticsearch's fuzziness AUTO for every engine: no edit up to 2 letters, one
    up to 5, two above, a swap of two neighbouring letters counting as one edit, and
    at most 50 words a query word expands to."""

    budget: Literal["auto"] = "auto"
    swap_cost: int = 1
    max_expansions: int = 50


@dataclass(frozen=True, slots=True)
class Behaviour:
    match: Match
    fields: Mapping[str, int] = field(default_factory=lambda: ARTICLE_FIELDS)
    slop: int | None = None
    fuzziness: Fuzziness | None = None

    @property
    def title_only(self) -> bool:
        return dict(self.fields) == dict(TITLE)

    def without_fuzziness(self) -> "Behaviour":
        return replace(self, fuzziness=None)

    def as_yaml(self) -> str:
        """The behaviour as a YAML flow mapping. A multi-field behaviour other than a
        phrase matches each word in any field, which its scope records."""
        parts = [f"match: {self.match}"]
        if len(self.fields) > 1 and self.match != "phrase":
            parts.append("scope: any-field")
        if self.slop is not None:
            parts.append(f"slop: {self.slop}")
        boosts = ", ".join(f"{name}: {boost}" for name, boost in self.fields.items())
        parts.append(f"fields: {{{boosts}}}")
        if self.fuzziness:
            fuzziness = self.fuzziness
            parts.append(
                f"fuzziness: {{budget: {fuzziness.budget}, swap_cost: {fuzziness.swap_cost}, "
                f"max_expansions: {fuzziness.max_expansions}}}"
            )
        return "{" + ", ".join(parts) + "}"


@dataclass(frozen=True, slots=True)
class Boolean:
    """Groups of alternative words, every group required, and words no match holds."""

    must: tuple[tuple[str, ...], ...]
    must_not: tuple[str, ...] = ()

    @property
    def text(self) -> str:
        groups = [f"({' OR '.join(g)})" if len(g) > 1 else g[0] for g in self.must]
        return " AND ".join(groups + [f"NOT {word}" for word in self.must_not])

    @property
    def tsquery(self) -> str:
        groups = [f"({' | '.join(g)})" if len(g) > 1 else g[0] for g in self.must]
        return " & ".join(groups + [f"!{word}" for word in self.must_not])

    @property
    def positive_words(self) -> str:
        return " ".join(word for group in self.must for word in group)


@dataclass(frozen=True, slots=True)
class SearchQuery:
    text: str
    behaviour: Behaviour
    boolean: Boolean | None = None

    @property
    def words(self) -> list[str]:
        return self.text.split()


@dataclass(frozen=True, slots=True)
class Template:
    id: str
    args: tuple[str, ...]
    query: str
    note: str = ""


@dataclass(frozen=True, slots=True)
class TemplateBlock:
    template: Template
    params: Mapping[str, Param] = field(default_factory=dict)


@dataclass(frozen=True, slots=True)
class InlineBlock:
    query: str
    args: tuple[str, ...] = ()
    params: Mapping[str, Param] = field(default_factory=dict)


Block = TemplateBlock | InlineBlock


def edits(word: str) -> int:
    return 0 if len(word) <= 2 else 1 if len(word) <= 5 else 2


_PG_TIES = "`, id` breaks ts_rank ties: exact-content copies score the same, and without it\nthe index and seq scans return tied rows in different orders."
_PG_ANY_TSQUERY = "replace(plainto_tsquery('english', $1)::text, ' & ', ' | ')::tsquery"
# ts_rank's weights run D, C, B, A: content C, description B and title A at the declared 1:2:3.
_PG_WEIGHTS = "'{0.1, 0.2, 0.4, 0.6}'"

PG_ALL_WORDS = Template(
    "pg_all_words",
    ("terms", "rank_norm", "limit"),
    f"""SELECT id FROM articles
WHERE search_vector @@ plainto_tsquery('english', $1)
ORDER BY ts_rank({_PG_WEIGHTS}, search_vector, plainto_tsquery('english', $1), $2::int) DESC, id
LIMIT $3::int
""",
    "All words, each in any field: plainto_tsquery ANDs the query's lexemes (PostgreSQL\n"
    "docs 12.3.2), ranked by ts_rank with the title, description and content weights at the\n"
    "declared 3:2:1. " + _PG_TIES,
)
PG_ANY_WORD = Template(
    "pg_any_word",
    ("terms", "rank_norm", "limit"),
    f"""SELECT id FROM articles
WHERE search_vector @@ {_PG_ANY_TSQUERY}
ORDER BY ts_rank({_PG_WEIGHTS}, search_vector, {_PG_ANY_TSQUERY}, $2::int) DESC, id
LIMIT $3::int
""",
    "Any word: plainto_tsquery's lexemes ORed instead of ANDed.",
)
PG_PHRASE = Template(
    "pg_phrase",
    ("terms", "rank_norm", "limit"),
    f"""SELECT id FROM articles
WHERE search_vector @@ phraseto_tsquery('english', $1)
ORDER BY ts_rank({_PG_WEIGHTS}, search_vector, phraseto_tsquery('english', $1), $2::int) DESC, id
LIMIT $3::int
""",
    "phraseto_tsquery: the words adjacent and in order (<->), slop 0.",
)
PG_BOOLEAN = Template(
    "pg_boolean",
    ("tsquery_expr", "rank_norm", "limit"),
    f"""SELECT id FROM articles
WHERE search_vector @@ to_tsquery('english', $1)
ORDER BY ts_rank({_PG_WEIGHTS}, search_vector, to_tsquery('english', $1), $2::int) DESC, id
LIMIT $3::int
""",
    "to_tsquery: & | ! as written, each word in any field.",
)
PG_TITLE_ALL_WORDS = Template(
    "pg_title_all_words",
    ("terms", "rank_norm", "limit"),
    """SELECT id FROM articles
WHERE search_vector @@ plainto_tsquery('english', $1)
  AND ts_filter(search_vector, '{a}') @@ plainto_tsquery('english', $1)
ORDER BY ts_rank(ts_filter(search_vector, '{a}'), plainto_tsquery('english', $1), $2::int) DESC, id
LIMIT $3::int
""",
    "Title lexemes carry weight A in search_vector; the outer match keeps the GIN index in play.",
)
PG_TITLE_ANY_WORD = Template(
    "pg_title_any_word",
    ("terms", "rank_norm", "limit"),
    f"""SELECT id FROM articles
WHERE search_vector @@ {_PG_ANY_TSQUERY}
  AND ts_filter(search_vector, '{{a}}') @@ {_PG_ANY_TSQUERY}
ORDER BY ts_rank(ts_filter(search_vector, '{{a}}'), {_PG_ANY_TSQUERY}, $2::int) DESC, id
LIMIT $3::int
""",
)
PG_FUZZY_ALL_WORDS = Template(
    "pg_fuzzy_all_words",
    ("terms", "rank_norm", "limit"),
    f"""SELECT a.id FROM articles a, fuzzy_tsquery($1) AS q
WHERE a.search_vector @@ q
ORDER BY ts_rank({_PG_WEIGHTS}, a.search_vector, q, $2::int) DESC, a.id
LIMIT $3::int
""",
    "fuzzy_tsquery (schema 004) expands each word as typed to at most 50 corpus words\n"
    "within its budget, a swap counting as one edit, ORs a word's expansions and ANDs the words.",
)
PG_FUZZY_ANY_WORD = Template(
    "pg_fuzzy_any_word",
    ("terms", "rank_norm", "limit"),
    f"""SELECT a.id FROM articles a,
  (SELECT to_tsquery('english', string_agg(word, ' | ')) AS q FROM fuzzy_expansions($1)) AS expanded
WHERE a.search_vector @@ expanded.q
ORDER BY ts_rank({_PG_WEIGHTS}, a.search_vector, expanded.q, $2::int) DESC, a.id
LIMIT $3::int
""",
    "Every expansion of every word ORed.",
)
PG_TRGM_TITLE = Template(
    "pg_trgm_title",
    ("terms", "limit"),
    """SELECT id FROM articles
WHERE $1 <% title
ORDER BY word_similarity($1, title) DESC, id
LIMIT $2::int
""",
    "Trigram similarity of the query to the title, at pg_trgm's default threshold: the\n"
    "approach most people reach for first. A baseline with no declared behaviour of its own.",
)


def native(query: SearchQuery) -> Block:
    behaviour = query.behaviour
    _require_slop_zero(behaviour)
    _require_auto_fuzziness(behaviour)
    terms = {"terms": query.text, "limit": LIMIT}
    match behaviour.match:
        case "phrase":
            return TemplateBlock(PG_PHRASE, terms)
        case "boolean":
            return TemplateBlock(
                PG_BOOLEAN, {"tsquery_expr": _boolean(query).tsquery, "limit": LIMIT}
            )
    all_words = behaviour.match == "all"
    if behaviour.fuzziness:
        return TemplateBlock(
            PG_FUZZY_ALL_WORDS if all_words else PG_FUZZY_ANY_WORD, terms
        )
    if behaviour.title_only:
        return TemplateBlock(
            PG_TITLE_ALL_WORDS if all_words else PG_TITLE_ANY_WORD, terms
        )
    _require_article_fields(behaviour)
    return TemplateBlock(PG_ALL_WORDS if all_words else PG_ANY_WORD, terms)


def trigram_title(query: SearchQuery) -> Block:
    return TemplateBlock(PG_TRGM_TITLE, {"terms": query.text, "limit": LIMIT})


_TIGER_FILTER = (
    "pg_textsearch 1.5.1 (README, Boolean Filtering) filters with @@ through the bm25\n"
    "index, then scores the matches standalone and sorts; it serves @@ from the index only\n"
    "when nothing orders by <@> in the same scan, so the CTE filters and BM25 then ranks.\n"
    "One column holds every field, so tiger has no field boosts. A bound parameter needs\n"
    "the index named explicitly."
)
_TIGER_TOP_K = "The README's top-k form: Block-Max WAND over every document holding any query word."

TIGER_ALL_WORDS = Template(
    "tiger_all_words",
    ("terms", "limit"),
    """WITH matched AS MATERIALIZED (
  SELECT id, search_text FROM articles WHERE search_text @@ plainto_tsquery('english', $1)
)
SELECT id FROM matched
ORDER BY search_text <@> to_bm25query($1, 'idx_articles_bm25'), id
LIMIT $2::int
""",
    "All words: the same tsquery as pg-gin, so the two match the same set and differ only\nin the ranker. "
    + _TIGER_FILTER,
)
TIGER_ANY_WORD = Template(
    "tiger_any_word",
    ("terms", "limit"),
    """SELECT id FROM articles
ORDER BY search_text <@> to_bm25query($1, 'idx_articles_bm25'), id
LIMIT $2::int
""",
    "Any word. One column holds every field, so tiger has no field boosts. "
    + _TIGER_TOP_K,
)
TIGER_PHRASE = Template(
    "tiger_phrase",
    ("terms", "limit"),
    """WITH matched AS MATERIALIZED (
  SELECT id, search_text FROM articles WHERE search_text @@ phraseto_tsquery('english', $1)
)
SELECT id FROM matched
ORDER BY search_text <@> to_bm25query($1, 'idx_articles_bm25'), id
LIMIT $2::int
""",
    "The phrase filter of pg-gin; the BM25 query takes plain words, so it ranks the bag of words.",
)
TIGER_BOOLEAN = Template(
    "tiger_boolean",
    ("tsquery_expr", "terms", "limit"),
    """WITH matched AS MATERIALIZED (
  SELECT id, search_text FROM articles WHERE search_text @@ to_tsquery('english', $1)
)
SELECT id FROM matched
ORDER BY search_text <@> to_bm25query($2, 'idx_articles_bm25'), id
LIMIT $3::int
""",
    "The BM25 query takes plain words, so it ranks by the expression's positive terms.",
)
TIGER_TITLE_ALL_WORDS = Template(
    "tiger_title_all_words",
    ("terms", "limit"),
    """WITH matched AS MATERIALIZED (
  SELECT id, title FROM articles WHERE title @@ plainto_tsquery('english', $1)
)
SELECT id FROM matched
ORDER BY title <@> to_bm25query($1, 'idx_articles_title_bm25'), id
LIMIT $2::int
""",
)
TIGER_TITLE_ANY_WORD = Template(
    "tiger_title_any_word",
    ("terms", "limit"),
    """SELECT id FROM articles
ORDER BY title <@> to_bm25query($1, 'idx_articles_title_bm25'), id
LIMIT $2::int
""",
)
TIGER_FUZZY_ALL_WORDS = Template(
    "tiger_fuzzy_all_words",
    ("terms", "limit"),
    """SELECT id FROM articles
WHERE to_tsvector('english', search_text) @@ (
  SELECT to_tsquery('english', string_agg('(' || alternatives || ')', ' & ' ORDER BY query_position))
  FROM (
    SELECT query_position, string_agg(word, ' | ' ORDER BY word) AS alternatives
    FROM fuzzy_expansions($1)
    GROUP BY query_position
  ) per_word
)
ORDER BY search_text <@> to_bm25query(fuzzy_words($1), 'idx_articles_bm25'), id
LIMIT $2::int
""",
    "The expansions of pg-fuzzy. The bm25 index serves @@ for at most 64 terms, which two\n"
    "expanded words can pass, so the words' AND is a post-filter on the ordered BM25 scan,\n"
    "which grows its batch until the LIMIT is filled (README, Pre-filtering and\n"
    "Post-filtering), and BM25 ranks every expansion as one query.",
)
TIGER_FUZZY_ANY_WORD = Template(
    "tiger_fuzzy_any_word",
    ("terms", "limit"),
    """SELECT id FROM articles
ORDER BY search_text <@> to_bm25query(fuzzy_words($1), 'idx_articles_bm25'), id
LIMIT $2::int
""",
    "Every expansion of pg-fuzzy as one any-word BM25 query. " + _TIGER_TOP_K,
)


def tiger(query: SearchQuery) -> Block:
    behaviour = query.behaviour
    _require_slop_zero(behaviour)
    _require_auto_fuzziness(behaviour)
    terms = {"terms": query.text, "limit": LIMIT}
    match behaviour.match:
        case "phrase":
            return TemplateBlock(TIGER_PHRASE, terms)
        case "boolean":
            boolean = _boolean(query)
            return TemplateBlock(
                TIGER_BOOLEAN,
                {
                    "tsquery_expr": boolean.tsquery,
                    "terms": boolean.positive_words,
                    "limit": LIMIT,
                },
            )
    all_words = behaviour.match == "all"
    if behaviour.fuzziness:
        return TemplateBlock(
            TIGER_FUZZY_ALL_WORDS if all_words else TIGER_FUZZY_ANY_WORD, terms
        )
    if behaviour.title_only:
        return TemplateBlock(
            TIGER_TITLE_ALL_WORDS if all_words else TIGER_TITLE_ANY_WORD, terms
        )
    _require_article_fields(behaviour)
    return TemplateBlock(TIGER_ALL_WORDS if all_words else TIGER_ANY_WORD, terms)


_PDB_ORDER = "ORDER BY pdb.score(id) DESC, id"


def _pdb_fields(
    operator: str,
    placeholder: str,
    fields: Mapping[str, int],
    cast: str = "",
    twins: bool = False,
) -> str:
    """The parameter matched in each field with ParadeDB's operator, a field's boost
    cast onto it as its Relevance Tuning docs show. Every use is cast from text: a
    parameter takes the type of its first cast, and pdb.boost read back as text no
    longer holds the words. With twins, each field's unstemmed twin is searched in its
    place, named by its alias (Tokenizers, Multiple Tokenizers Per Field)."""
    clauses = []
    for name, boost in fields.items():
        typed = (
            placeholder
            + "::text"
            + cast
            + (f"::pdb.boost({boost})" if boost != 1 else "")
        )
        searched = f"{name}::pdb.alias('{name}_plain')" if twins else name
        clauses.append(f"{searched} {operator} {typed}")
    return " OR ".join(clauses)


PDB_ANY_WORD = Template(
    "pdb_any_word",
    ("terms", "limit"),
    f"""SELECT id FROM articles
WHERE {_pdb_fields("|||", "$1", ARTICLE_FIELDS)}
{_PDB_ORDER}
LIMIT $2::int
""",
    "Any word: ParadeDB 0.26's match disjunction ||| in each field (Full-Text, Match).",
)
PDB_PHRASE = Template(
    "pdb_phrase",
    ("terms", "limit"),
    f"""SELECT id FROM articles
WHERE {_pdb_fields("###", "$1", ARTICLE_FIELDS)}
{_PDB_ORDER}
LIMIT $2::int
""",
    "ParadeDB's phrase operator ### in each field, slop 0 (Full-Text, Phrase).",
)
PDB_TITLE_ALL_WORDS = Template(
    "pdb_title_all_words",
    ("terms", "limit"),
    f"""SELECT id FROM articles
WHERE title &&& $1
{_PDB_ORDER}
LIMIT $2::int
""",
    "ParadeDB's match conjunction &&&: every word in the title.",
)
PDB_TITLE_ANY_WORD = Template(
    "pdb_title_any_word",
    ("terms", "limit"),
    f"""SELECT id FROM articles
WHERE title ||| $1
{_PDB_ORDER}
LIMIT $2::int
""",
)


@dataclass(frozen=True, slots=True)
class ParadeDBCondition:
    """A WHERE condition whose words are bound as $first onwards, in params order."""

    sql: str
    params: dict[str, Param]

    @property
    def args(self) -> tuple[str, ...]:
        return tuple(self.params)


@dataclass(frozen=True, slots=True)
class ParadeDB:
    """ParadeDB's blocks. A query whose words must each match in any field is one
    conjunct per word, so the words are read through ParadeDB's own tokenizer: a word
    it drops, a stopword, would otherwise leave a conjunct nothing matches. The
    unstemmed twins read a word through their own tokenizer, plain_tokens."""

    tokens: Tokenizer
    plain_tokens: Tokenizer | None = None

    def block(self, query: SearchQuery) -> Block:
        behaviour = query.behaviour
        _require_slop_zero(behaviour)
        _require_auto_fuzziness(behaviour)
        terms = {"terms": query.text, "limit": LIMIT}
        match behaviour.match:
            case "phrase":
                return TemplateBlock(PDB_PHRASE, terms)
            case "boolean":
                return self._inline(self.boolean_condition(_boolean(query)))
        if behaviour.fuzziness:
            return self._inline(self.condition(query))
        if behaviour.title_only:
            return TemplateBlock(
                PDB_TITLE_ALL_WORDS if behaviour.match == "all" else PDB_TITLE_ANY_WORD,
                terms,
            )
        _require_article_fields(behaviour)
        if behaviour.match == "any":
            return TemplateBlock(PDB_ANY_WORD, terms)
        return self._inline(self.condition(query))

    def condition(self, query: SearchQuery, first: int = 1) -> ParadeDBCondition:
        """The WHERE condition of a multi-field query, all words or any: each word
        matched in any field with &&&, fuzzily within the word's budget."""
        behaviour = query.behaviour
        _require_article_fields(behaviour)
        if not behaviour.fuzziness and behaviour.match == "any":
            return ParadeDBCondition(
                _pdb_fields("|||", f"${first}", behaviour.fields), {"terms": query.text}
            )
        words = [word for word in query.words if self.tokens(word)]
        per_word = [
            self._word(word, f"${first + i}", behaviour) for i, word in enumerate(words)
        ]
        sql = (
            " OR ".join(per_word)
            if behaviour.match == "any"
            else "(" + ")\n  AND (".join(per_word) + ")"
        )
        return ParadeDBCondition(
            sql, {f"word_{i + 1}": word for i, word in enumerate(words)}
        )

    def fuzzy_plain_block(self, query: SearchQuery) -> InlineBlock:
        """Every word matched fuzzily in any unstemmed twin. The twin keeps the word
        as typed, so the budget comes from that, not from its stem."""
        behaviour = query.behaviour
        _require_fuzzy_all_words(query)
        if self.plain_tokens is None:
            raise ValueError("the unstemmed twins need their own tokenizer")
        words = [word for word in query.words if self.plain_tokens(word)]
        per_word = [
            _pdb_fields(
                "&&&",
                f"${i + 1}",
                behaviour.fields,
                cast=f"::pdb.fuzzy({edits(self.plain_tokens(word)[0])}, f, t)",
                twins=True,
            )
            for i, word in enumerate(words)
        ]
        return self._inline(
            ParadeDBCondition(
                "(" + ")\n  AND (".join(per_word) + ")",
                {f"word_{i + 1}": word for i, word in enumerate(words)},
            )
        )

    def _word(self, word: str, placeholder: str, behaviour: Behaviour) -> str:
        if not behaviour.fuzziness:
            return _pdb_fields("&&&", placeholder, behaviour.fields)
        # Like Elasticsearch, ParadeDB fuzzes the analysed term, so the budget comes
        # from the stem; the third argument makes a swap one edit (Full-Text, Fuzzy).
        budget = edits(self.tokens(word)[0])
        return _pdb_fields(
            "&&&", placeholder, behaviour.fields, cast=f"::pdb.fuzzy({budget}, f, t)"
        )

    def boolean_condition(self, boolean: Boolean) -> ParadeDBCondition:
        words = [word for group in boolean.must for word in group] + list(
            boolean.must_not
        )
        position = {word: f"${i + 1}" for i, word in enumerate(words)}

        def any_field(word: str) -> str:
            return "(" + _pdb_fields("&&&", position[word], ARTICLE_FIELDS) + ")"

        groups = [
            any_field(g[0])
            if len(g) == 1
            else "(" + " OR ".join(map(any_field, g)) + ")"
            for g in boolean.must
        ]
        groups += [f"NOT {any_field(word)}" for word in boolean.must_not]
        return ParadeDBCondition(
            "\n  AND ".join(groups),
            {f"word_{i + 1}": word for i, word in enumerate(words)},
        )

    @staticmethod
    def _inline(condition: ParadeDBCondition) -> InlineBlock:
        limit = len(condition.params) + 1
        return InlineBlock(
            f"SELECT id FROM articles\nWHERE {condition.sql}\n{_PDB_ORDER}\nLIMIT ${limit}::int\n",
            (*condition.args, "limit"),
            {**condition.params, "limit": LIMIT},
        )


PDB_STEMMED_TOKENIZER = "pdb.simple('stemmer=english', 'stopwords_language=english')"
PDB_PLAIN_TOKENIZER = "pdb.simple('stopwords_language=english')"


@dataclass(slots=True)
class ParadeDBTokens:
    """One ParadeDB tokenizer's tokens of each query word, kept in a file so a suite
    regenerates without the engine; a word not in it is read from the live
    pg-parade-news."""

    path: Path
    tokenizer: str = PDB_STEMMED_TOKENIZER
    known: dict[str, list[str]] = field(default_factory=dict)

    @classmethod
    def load(
        cls, path: Path, tokenizer: str = PDB_STEMMED_TOKENIZER
    ) -> "ParadeDBTokens":
        known = json.loads(path.read_text()) if path.exists() else {}
        return cls(path, tokenizer, known)

    def __call__(self, word: str) -> list[str]:
        if word not in self.known:
            self.known[word] = _paradedb_tokens(word, self.tokenizer)
        return self.known[word]

    def save(self) -> None:
        self.path.write_text(
            json.dumps(dict(sorted(self.known.items())), indent=2) + "\n"
        )


def _paradedb_tokens(text: str, tokenizer: str) -> list[str]:
    out = subprocess.run(
        [
            "docker",
            "exec",
            "-i",
            "pg-parade-news",
            "psql",
            "-U",
            "news_user",
            "-d",
            "news_db",
            "-At",
            "-v",
            f"text={text}",
        ],
        input=f"SELECT array_to_json(:'text'::{tokenizer}::text[]);",
        capture_output=True,
        text=True,
        check=True,
    )
    return json.loads(out.stdout)


_ES_PAGE = f'"size": {LIMIT}, "sort": ["_score", {{"id": "asc"}}], "_source": false, "track_total_hits": false'


def _es_fields(fields: Mapping[str, int], subfield: str = "") -> list[str]:
    return [
        name + subfield + ("" if boost == 1 else f"^{boost}")
        for name, boost in fields.items()
    ]


_ES_ARTICLE_FIELDS = json.dumps(_es_fields(ARTICLE_FIELDS))
_ES_ALL_WORDS_QUERY = f'{{"combined_fields": {{"query": "{{{{terms}}}}", "fields": {_ES_ARTICLE_FIELDS}, "operator": "and"}}}}'
_ES_ANY_WORD_QUERY = f'{{"combined_fields": {{"query": "{{{{terms}}}}", "fields": {_ES_ARTICLE_FIELDS}, "operator": "or"}}}}'

ES_ALL_WORDS = Template(
    "es_all_words",
    ("terms",),
    f'{{"query": {_ES_ALL_WORDS_QUERY}, {_ES_PAGE}}}\n',
    "All words, each in any field: combined_fields with operator and, BM25F over the\n"
    "fields as one, the boosts weighting each field's term frequencies (Query DSL,\n"
    "Combined fields). It needs one similarity on every field, the index default.",
)
ES_ANY_WORD = Template(
    "es_any_word",
    ("terms",),
    f'{{"query": {_ES_ANY_WORD_QUERY}, {_ES_PAGE}}}\n',
    "Any word: combined_fields with operator or, the same BM25F over the fields and the same\n"
    "boosts as all words, so only the operator changes.",
)
ES_PHRASE = Template(
    "es_phrase",
    ("terms",),
    f'{{"query": {{"multi_match": {{"query": "{{{{terms}}}}", "type": "phrase", "fields": {_ES_ARTICLE_FIELDS}}}}}, {_ES_PAGE}}}\n',
    "multi_match type phrase: the phrase in one field, slop 0, its default.",
)
ES_TITLE_ALL_WORDS = Template(
    "es_title_all_words",
    ("terms",),
    f'{{"query": {{"match": {{"title": {{"query": "{{{{terms}}}}", "operator": "and"}}}}}}, {_ES_PAGE}}}\n',
)
ES_TITLE_ANY_WORD = Template(
    "es_title_any_word",
    ("terms",),
    f'{{"query": {{"match": {{"title": "{{{{terms}}}}"}}}}, {_ES_PAGE}}}\n',
)
ES_FUZZY_ANY_WORD = Template(
    "es_fuzzy_any_word",
    ("terms",),
    f'{{"query": {{"multi_match": {{"query": "{{{{terms}}}}", "fields": {_ES_ARTICLE_FIELDS}, "fuzziness": "AUTO", '
    f'"max_expansions": 50, "fuzzy_transpositions": true}}}}, {_ES_PAGE}}}\n',
    "fuzziness AUTO on the analysed term, at most 50 expansions, a swap as one edit.",
)


def elasticsearch(query: SearchQuery) -> Block:
    behaviour = query.behaviour
    _require_slop_zero(behaviour)
    _require_auto_fuzziness(behaviour)
    terms = {"terms": query.text}
    match behaviour.match:
        case "phrase":
            return TemplateBlock(ES_PHRASE, terms)
        case "boolean":
            return InlineBlock(_es_body(_es_boolean(_boolean(query))))
    all_words = behaviour.match == "all"
    if behaviour.fuzziness:
        if all_words:
            return InlineBlock(_es_body(_es_fuzzy_all_words(query)))
        return TemplateBlock(ES_FUZZY_ANY_WORD, terms)
    if behaviour.title_only:
        return TemplateBlock(
            ES_TITLE_ALL_WORDS if all_words else ES_TITLE_ANY_WORD, terms
        )
    _require_article_fields(behaviour)
    return TemplateBlock(ES_ALL_WORDS if all_words else ES_ANY_WORD, terms)


def elasticsearch_fuzzy_plain(query: SearchQuery) -> InlineBlock:
    """Every word matched fuzzily in any unstemmed twin, the plain multi-field of each
    field. Elasticsearch takes the AUTO budget from the term the searched field's
    analyser produces, here the word as typed."""
    _require_fuzzy_all_words(query)
    return InlineBlock(_es_body(_es_fuzzy_all_words(query, subfield=".plain")))


def _es_body(query: dict) -> str:
    return json.dumps(
        {
            "query": query,
            "size": LIMIT,
            "sort": ["_score", {"id": "asc"}],
            "_source": False,
            "track_total_hits": False,
        }
    )


def _es_any_field(word: str) -> dict:
    return {"multi_match": {"query": word, "fields": _es_fields(ARTICLE_FIELDS)}}


def _es_boolean(boolean: Boolean) -> dict:
    must = [
        _es_any_field(g[0])
        if len(g) == 1
        else {
            "bool": {"should": [_es_any_field(w) for w in g], "minimum_should_match": 1}
        }
        for g in boolean.must
    ]
    query: dict = {"bool": {"must": must}}
    if boolean.must_not:
        query["bool"]["must_not"] = [_es_any_field(word) for word in boolean.must_not]
    return query


def _es_fuzzy_all_words(query: SearchQuery, subfield: str = "") -> dict:
    """One fuzzy multi_match per word, all required: neither combined_fields nor
    cross_fields takes fuzziness, and multi_match's own operator and wants every word
    in one field. A word the analyser drops matches everything (zero_terms_query all)
    rather than nothing."""
    _require_article_fields(query.behaviour)
    clauses = [
        {
            "multi_match": {
                "query": word,
                "fields": _es_fields(query.behaviour.fields, subfield),
                "fuzziness": "AUTO",
                "max_expansions": 50,
                "fuzzy_transpositions": True,
                "zero_terms_query": "all",
            }
        }
        for word in query.words
    ]
    return {"bool": {"must": clauses}}


_VECTOR_LEG = """vector AS (
  SELECT id, ROW_NUMBER() OVER (ORDER BY distance, id) AS rank FROM (
    SELECT article_id AS id, embedding <=> ${vector}::vector AS distance
    FROM article_embeddings
    WHERE model_name = ${model}
    ORDER BY embedding <=> ${vector}::vector, article_id
    LIMIT ${window}::int
  ) nearest
)"""
_FUSED = """SELECT id FROM (
  SELECT COALESCE(l.id, v.id) AS id,
         COALESCE(1.0::float8 / (${rank_constant}::int + l.rank), 0) + COALESCE(1.0::float8 / (${rank_constant}::int + v.rank), 0) AS score
  FROM lexical l FULL OUTER JOIN vector v ON l.id = v.id
) fused
ORDER BY score DESC, id
LIMIT ${window}::int
"""
_RRF_NOTE = (
    "Reciprocal Rank Fusion of the keyword leg and the vector leg, each its engine's own\n"
    "keyword and vector statements, so the SQL fusion and the client-side one fuse the same input."
)


def _numbered(template: str, **positions: int) -> str:
    for name, position in positions.items():
        template = template.replace("${" + name + "}", f"${position}")
    return template


def _native_rrf(tsquery: str, template_id: str) -> Template:
    lexical = f"""WITH lexical AS (
  SELECT id, ROW_NUMBER() OVER (ORDER BY score DESC, id) AS rank FROM (
    SELECT id, ts_rank({_PG_WEIGHTS}, search_vector, {tsquery}, $2::int) AS score
    FROM articles
    WHERE search_vector @@ {tsquery}
    ORDER BY score DESC, id
    LIMIT $5::int
  ) top
),
"""
    positions = {"model": 3, "vector": 4, "window": 5, "rank_constant": 6}
    return Template(
        template_id,
        (
            "terms",
            "rank_norm",
            "embedding_model",
            "query_vector",
            "window",
            "rank_constant",
        ),
        lexical
        + _numbered(_VECTOR_LEG, **positions)
        + "\n"
        + _numbered(_FUSED, **positions),
        _RRF_NOTE,
    )


PG_RRF_ALL_WORDS = _native_rrf("plainto_tsquery('english', $1)", "pg_rrf_all_words")
PG_RRF_ANY_WORD = _native_rrf(_PG_ANY_TSQUERY, "pg_rrf_any_word")

_TIGER_RRF_POSITIONS = {"model": 2, "vector": 3, "window": 4, "rank_constant": 5}
_TIGER_RRF_ARGS = (
    "terms",
    "embedding_model",
    "query_vector",
    "window",
    "rank_constant",
)
TIGER_RRF_ALL_WORDS = Template(
    "tiger_rrf_all_words",
    _TIGER_RRF_ARGS,
    """WITH matched AS MATERIALIZED (
  SELECT id, search_text FROM articles WHERE search_text @@ plainto_tsquery('english', $1)
),
lexical AS (
  SELECT id, ROW_NUMBER() OVER (ORDER BY score, id) AS rank FROM (
    SELECT id, search_text <@> to_bm25query($1, 'idx_articles_bm25') AS score
    FROM matched
    ORDER BY score, id
    LIMIT $4::int
  ) top
),
"""
    + _numbered(_VECTOR_LEG, **_TIGER_RRF_POSITIONS)
    + "\n"
    + _numbered(_FUSED, **_TIGER_RRF_POSITIONS),
    _RRF_NOTE,
)
TIGER_RRF_ANY_WORD = Template(
    "tiger_rrf_any_word",
    _TIGER_RRF_ARGS,
    """WITH lexical AS (
  SELECT id, ROW_NUMBER() OVER (ORDER BY score, id) AS rank FROM (
    SELECT id, search_text <@> to_bm25query($1, 'idx_articles_bm25') AS score
    FROM articles
    ORDER BY score, id
    LIMIT $4::int
  ) top
),
"""
    + _numbered(_VECTOR_LEG, **_TIGER_RRF_POSITIONS)
    + "\n"
    + _numbered(_FUSED, **_TIGER_RRF_POSITIONS),
    _RRF_NOTE,
)


def native_rrf(query: SearchQuery) -> Block:
    template = PG_RRF_ALL_WORDS if _keyword_leg(query) == "all" else PG_RRF_ANY_WORD
    return TemplateBlock(template, {"terms": query.text})


def tiger_rrf(query: SearchQuery) -> Block:
    template = (
        TIGER_RRF_ALL_WORDS if _keyword_leg(query) == "all" else TIGER_RRF_ANY_WORD
    )
    return TemplateBlock(template, {"terms": query.text})


def paradedb_rrf(query: SearchQuery, paradedb: ParadeDB) -> Block:
    _keyword_leg(query)
    condition = paradedb.condition(query)
    words = len(condition.params)
    positions = {
        "model": words + 1,
        "vector": words + 2,
        "window": words + 3,
        "rank_constant": words + 4,
    }
    lexical = f"""WITH lexical AS (
  SELECT id, ROW_NUMBER() OVER (ORDER BY score DESC, id) AS rank FROM (
    SELECT id, pdb.score(id) AS score
    FROM articles
    WHERE {condition.sql.replace(chr(10), chr(10) + "    ")}
    ORDER BY pdb.score(id) DESC, id
    LIMIT ${positions["window"]}::int
  ) top
),
"""
    statement = (
        lexical
        + _numbered(_VECTOR_LEG, **positions)
        + "\n"
        + _numbered(_FUSED, **positions)
    )
    return InlineBlock(
        statement,
        (*condition.args, "embedding_model", "query_vector", "window", "rank_constant"),
        condition.params,
    )


ES_LINEAR_ALL_WORDS = Template(
    "es_linear_all_words",
    ("terms", "query_vector"),
    f'{{"query": {_ES_ALL_WORDS_QUERY}, "knn": {{"field": "embedding", "query_vector": {{{{#toJson}}}}query_vector{{{{/toJson}}}}, '
    f'"k": {LIMIT}, "num_candidates": 200}}, {_ES_PAGE}}}\n',
    "Elasticsearch's own one-request hybrid on the basic licence: the keyword leg's query and\n"
    "the kNN scores summed with the default boosts. Tied vectors are cut by load order; no\n"
    "sort reaches the kNN cut.",
)
ES_LINEAR_ANY_WORD = Template(
    "es_linear_any_word",
    ("terms", "query_vector"),
    f'{{"query": {_ES_ANY_WORD_QUERY}, "knn": {{"field": "embedding", "query_vector": {{{{#toJson}}}}query_vector{{{{/toJson}}}}, '
    f'"k": {LIMIT}, "num_candidates": 200}}, {_ES_PAGE}}}\n',
    ES_LINEAR_ALL_WORDS.note,
)


def elasticsearch_linear(query: SearchQuery) -> Block:
    template = (
        ES_LINEAR_ALL_WORDS if _keyword_leg(query) == "all" else ES_LINEAR_ANY_WORD
    )
    return TemplateBlock(template, {"terms": query.text})


PG_NEAREST = Template(
    "pg_nearest",
    ("embedding_model", "query_vector", "limit"),
    """SELECT id FROM (
  SELECT article_id AS id, embedding <=> $2::vector AS distance
  FROM article_embeddings
  WHERE model_name = $1
  ORDER BY embedding <=> $2::vector, article_id
  LIMIT $3::int
) nearest
ORDER BY distance, id
""",
    "Vector legs break ties before the LIMIT, and HNSW still serves the distance.",
)
ES_KNN = Template(
    "es_knn",
    ("query_vector",),
    f'{{"knn": {{"field": "embedding", "query_vector": {{{{#toJson}}}}query_vector{{{{/toJson}}}}, "k": 200, '
    f'"num_candidates": 200}}, {_ES_PAGE}}}\n',
    "k above size lets the id sort cut tied vectors, not load order.",
)


def nearest(_query: SearchQuery) -> Block:
    return TemplateBlock(PG_NEAREST, {"limit": LIMIT})


def knn(_query: SearchQuery) -> Block:
    return TemplateBlock(ES_KNN)


def _boolean(query: SearchQuery) -> Boolean:
    if query.boolean is None:
        raise ValueError(f"{query.text!r}: a boolean behaviour needs its expression")
    return query.boolean


def _keyword_leg(query: SearchQuery) -> Match:
    match = query.behaviour.match
    if (
        match not in ("all", "any")
        or query.behaviour.fuzziness
        or query.behaviour.title_only
    ):
        raise ValueError(
            f"{query.text!r}: a hybrid's keyword leg matches all or any word in every field"
        )
    return match


def _require_article_fields(behaviour: Behaviour) -> None:
    if dict(behaviour.fields) != dict(ARTICLE_FIELDS):
        raise ValueError(
            f"fields {dict(behaviour.fields)}: the templates search the title alone or every field at title 3, description 2, content 1"
        )


def _require_fuzzy_all_words(query: SearchQuery) -> None:
    behaviour = query.behaviour
    if behaviour.match != "all" or not behaviour.fuzziness:
        raise ValueError(
            f"{query.text!r}: the unstemmed twins serve fuzzy queries that require every word"
        )
    _require_auto_fuzziness(behaviour)
    _require_article_fields(behaviour)


def _require_auto_fuzziness(behaviour: Behaviour) -> None:
    if behaviour.fuzziness and behaviour.fuzziness != Fuzziness():
        raise ValueError(
            f"{behaviour.fuzziness}: the schema's fuzzy functions expand at Elasticsearch's AUTO budget, "
            "a swap as one edit, at most 50 words"
        )


def _require_slop_zero(behaviour: Behaviour) -> None:
    if behaviour.slop:
        raise ValueError(
            f"slop {behaviour.slop}: Postgres's <N> is an exact distance, so only slop 0 means one thing on every engine"
        )
