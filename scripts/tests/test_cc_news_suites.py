import json
import re
from pathlib import Path

import cc_news_fts_suite
import cc_news_fuzzy_suite
import cc_news_hybrid_suite
import pytest
import query_adapters
import yaml
from query_adapters import (
    TITLE,
    Behaviour,
    Fuzziness,
    InlineBlock,
    ParadeDB,
    SearchQuery,
    TemplateBlock,
)
from suite_yaml import load_narratives

TRACKS = Path(__file__).resolve().parents[2] / "tracks" / "cc-news"
GENERATORS = {
    "fts": cc_news_fts_suite,
    "fuzzy": cc_news_fuzzy_suite,
    "semantic-hybrid": cc_news_hybrid_suite,
}
ARTICLE_FIELDS = ["title^3", "description^2", "content"]
UNSTEMMED_TWINS = ["title.plain^3", "description.plain^2", "content.plain"]


def recorded_tokens(word: str) -> list[str]:
    known = json.loads(cc_news_fts_suite.TOKENS.read_text())
    if word not in known:
        raise LookupError(
            f"{word!r} is not in {cc_news_fts_suite.TOKENS.name}; regenerate with ParadeDB up"
        )
    return known[word]


def recorded_plain_tokens(word: str) -> list[str]:
    known = json.loads(cc_news_fuzzy_suite.PLAIN_TOKENS.read_text())
    if word not in known:
        raise LookupError(
            f"{word!r} is not in {cc_news_fuzzy_suite.PLAIN_TOKENS.name}; regenerate with ParadeDB up"
        )
    return known[word]


def build_suite(track: str, written: dict[str, str]) -> str:
    if track == "fuzzy":
        return cc_news_fuzzy_suite.build_suite(
            recorded_tokens, written, recorded_plain_tokens
        )
    return GENERATORS[track].build_suite(recorded_tokens, written)


def narratives(track: str) -> dict[str, str]:
    return load_narratives(GENERATORS[track].NARRATIVES)


def stopword_tokens(word: str) -> list[str]:
    return [] if word in {"the", "in", "a", "of"} else [word.lower()]


@pytest.fixture(scope="module")
def suites() -> dict[str, dict]:
    return {
        track: yaml.safe_load(build_suite(track, narratives(track)))
        for track in GENERATORS
    }


def engine_block(suite: dict, query_id: str, engine: str) -> dict:
    query = next(q for q in suite["queries"] if q["id"] == query_id)
    block = query["engines"][engine]
    if isinstance(block, str):
        return {"query": block}
    if "template" in block:
        template = next(t for t in suite["templates"] if t["id"] == block["template"])
        return {
            "query": template["query"],
            "args": template["args"],
            "params": block.get("params", {}),
        }
    return block


def es_query(suite: dict, query_id: str, engine: str) -> dict:
    return json.loads(
        engine_block(suite, query_id, engine)["query"].replace('"{{terms}}"', '"TERMS"')
    )["query"]


def conjuncts(sql: str) -> list[str]:
    where = sql.split("WHERE ", 1)[1].split("\nORDER BY", 1)[0]
    return [part.strip() for part in re.split(r"\n\s*AND ", where)]


@pytest.mark.parametrize("track", GENERATORS)
def test_every_suite_regenerates_byte_for_byte(track: str) -> None:
    committed = (TRACKS / track / "suite.yaml").read_text()

    assert build_suite(track, narratives(track)) == committed


@pytest.mark.parametrize("track", GENERATORS)
def test_a_generator_refuses_a_query_without_a_narrative(track: str) -> None:
    incomplete = narratives(track)
    query_id = next(iter(incomplete))
    del incomplete[query_id]

    with pytest.raises(ValueError, match=query_id):
        build_suite(track, incomplete)


def test_every_query_carries_its_narrative(suites: dict[str, dict]) -> None:
    for track, suite in suites.items():
        written = narratives(track)
        assert {q["id"]: q["narrative"] for q in suite["queries"]} == written


def test_every_query_records_what_it_asked(suites: dict[str, dict]) -> None:
    fts = {q["id"]: q["behaviour"] for q in suites["fts"]["queries"]}

    assert fts["kw-climate-change"] == {
        "match": "all",
        "scope": "any-field",
        "fields": {"title": 3, "description": 2, "content": 1},
    }
    assert fts["ph-travel-ban"]["slop"] == 0
    assert fts["title-wildfire"]["fields"] == {"title": 1}
    fuzzy = next(q for q in suites["fuzzy"]["queries"] if q["id"] == "typo-flu-vaccine")
    assert fuzzy["behaviour"]["fuzziness"] == {
        "budget": "auto",
        "swap_cost": 1,
        "max_expansions": 50,
    }


class TestAllWordsEachInAnyField:
    def test_postgres_engines_and_every_lexeme(self, suites: dict[str, dict]) -> None:
        for engine in ("pg-gin", "tiger"):
            block = engine_block(suites["fts"], "kw-climate-change", engine)

            assert "@@ plainto_tsquery('english', $1)" in block["query"]
            assert block["params"]["terms"] == "climate change"

    def test_elasticsearch_requires_every_word_across_the_fields(
        self, suites: dict[str, dict]
    ) -> None:
        query = es_query(suites["fts"], "mf-iran-nuclear-deal", "elasticsearch")

        assert query == {
            "combined_fields": {
                "query": "TERMS",
                "fields": ARTICLE_FIELDS,
                "operator": "and",
            }
        }

    def test_paradedb_requires_each_word_in_some_field(
        self, suites: dict[str, dict]
    ) -> None:
        block = engine_block(suites["fts"], "kw-north-korea-missile", "paradedb")

        parts = conjuncts(block["query"])
        assert len(parts) == 3
        for position, part in enumerate(parts, start=1):
            assert part.count(f"${position}::text") == 3
            assert re.search(r"title &&& \$\d::text::pdb\.boost\(3\)", part)
        assert [block["params"][f"word_{i}"] for i in (1, 2, 3)] == [
            "north",
            "korea",
            "missile",
        ]

    def test_paradedb_leaves_out_the_words_its_tokenizer_drops(self) -> None:
        query = SearchQuery("boys trapped in the cave", Behaviour("all"))

        block = ParadeDB(stopword_tokens).block(query)

        assert isinstance(block, InlineBlock)
        assert list(block.params.values()) == ["boys", "trapped", "cave", 100]
        assert len(conjuncts(block.query)) == 3

    def test_a_single_field_query_searches_the_title_alone(
        self, suites: dict[str, dict]
    ) -> None:
        assert (
            "ts_filter(search_vector, '{a}')"
            in engine_block(suites["fts"], "title-super-bowl", "pg-gin")["query"]
        )
        assert (
            "WHERE title @@ plainto_tsquery"
            in engine_block(suites["fts"], "title-super-bowl", "tiger")["query"]
        )
        assert (
            "WHERE title &&& $1"
            in engine_block(suites["fts"], "title-super-bowl", "paradedb")["query"]
        )
        assert es_query(suites["fts"], "title-super-bowl", "elasticsearch") == {
            "match": {"title": {"query": "TERMS", "operator": "and"}}
        }


class TestPhraseAndBoolean:
    def test_every_engine_runs_its_phrase_operator(
        self, suites: dict[str, dict]
    ) -> None:
        assert (
            "phraseto_tsquery"
            in engine_block(suites["fts"], "ph-travel-ban", "pg-gin")["query"]
        )
        assert (
            "phraseto_tsquery"
            in engine_block(suites["fts"], "ph-travel-ban", "tiger")["query"]
        )
        assert (
            "content ### $1::text"
            in engine_block(suites["fts"], "ph-travel-ban", "paradedb")["query"]
        )
        assert (
            es_query(suites["fts"], "ph-travel-ban", "elasticsearch")["multi_match"][
                "type"
            ]
            == "phrase"
        )

    def test_an_excluded_word_excludes_on_every_engine(
        self, suites: dict[str, dict]
    ) -> None:
        query_id = "bool-facebook-privacy-not-instagram"

        assert (
            "!instagram"
            in engine_block(suites["fts"], query_id, "pg-gin")["params"]["tsquery_expr"]
        )
        paradedb = engine_block(suites["fts"], query_id, "paradedb")
        assert conjuncts(paradedb["query"])[-1].startswith("NOT (")
        assert paradedb["params"]["word_3"] == "instagram"
        must_not = es_query(suites["fts"], query_id, "elasticsearch")["bool"][
            "must_not"
        ]
        assert [clause["multi_match"]["query"] for clause in must_not] == ["instagram"]


class TestFuzzy:
    def test_paradedb_budgets_each_word_from_its_stem_with_a_swap_as_one_edit(
        self, suites: dict[str, dict]
    ) -> None:
        block = engine_block(suites["fuzzy"], "hard-bitcoin-price", "paradedb-fuzzy")

        bitcion, pirce = conjuncts(block["query"])
        assert "$1::text::pdb.fuzzy(2, f, t)" in bitcion
        assert "$2::text::pdb.fuzzy(1, f, t)" in pirce

    def test_elasticsearch_requires_each_fuzzy_word_in_some_field(
        self, suites: dict[str, dict]
    ) -> None:
        clauses = es_query(suites["fuzzy"], "hard-bitcoin-price", "es-fuzzy")["bool"][
            "must"
        ]

        assert [clause["multi_match"]["query"] for clause in clauses] == [
            "bitcion",
            "pirce",
        ]
        for clause in clauses:
            assert clause["multi_match"]["fuzziness"] == "AUTO"
            assert clause["multi_match"]["fuzzy_transpositions"] is True
            assert clause["multi_match"]["fields"] == ARTICLE_FIELDS

    def test_the_plain_arms_search_only_the_unstemmed_twins(
        self, suites: dict[str, dict]
    ) -> None:
        for query in suites["fuzzy"]["queries"]:
            paradedb = engine_block(
                suites["fuzzy"], query["id"], "paradedb-fuzzy-plain"
            )
            searched = re.findall(r"(\S+) &&& ", paradedb["query"])
            assert searched and set(searched) == {
                "(title::pdb.alias('title_plain')",
                "description::pdb.alias('description_plain')",
                "content::pdb.alias('content_plain')",
            }
            clauses = es_query(suites["fuzzy"], query["id"], "es-fuzzy-plain")["bool"][
                "must"
            ]
            assert [clause["multi_match"]["query"] for clause in clauses] == query[
                "text"
            ].split()
            for clause in clauses:
                assert clause["multi_match"] == {
                    "query": clause["multi_match"]["query"],
                    "fields": UNSTEMMED_TWINS,
                    "fuzziness": "AUTO",
                    "max_expansions": 50,
                    "fuzzy_transpositions": True,
                    "zero_terms_query": "all",
                }

    def test_the_stemmed_arms_never_search_a_twin(
        self, suites: dict[str, dict]
    ) -> None:
        for query in suites["fuzzy"]["queries"]:
            for engine in query["engines"]:
                if engine.endswith("-plain"):
                    continue
                block = engine_block(suites["fuzzy"], query["id"], engine)["query"]
                assert "pdb.alias" not in block and ".plain" not in block

    def test_paradedb_budgets_a_plain_word_as_typed_and_boosts_like_the_stemmed_arm(
        self, suites: dict[str, dict]
    ) -> None:
        block = engine_block(
            suites["fuzzy"], "hard-chemical-weapons", "paradedb-fuzzy-plain"
        )

        chemcial, wepons, syria = conjuncts(block["query"])
        assert (
            "title::pdb.alias('title_plain') &&& $1::text::pdb.fuzzy(2, f, t)::pdb.boost(3)"
            in chemcial
        )
        assert (
            "description::pdb.alias('description_plain') &&& $2::text::pdb.fuzzy(2, f, t)::pdb.boost(2)"
            in wepons
        )
        assert (
            "content::pdb.alias('content_plain') &&& $3::text::pdb.fuzzy(1, f, t))"
            in syria
        )
        assert block["params"] == {
            "word_1": "chemcial",
            "word_2": "wepons",
            "word_3": "syria",
            "limit": 100,
        }

    def test_paradedb_leaves_out_the_words_the_plain_tokenizer_drops(self) -> None:
        query = SearchQuery("the wepons", Behaviour("all", fuzziness=Fuzziness()))

        block = ParadeDB(recorded_tokens, stopword_tokens).fuzzy_plain_block(query)

        assert list(block.params.values()) == ["wepons", 100]

    @pytest.mark.parametrize(
        "behaviour",
        [
            Behaviour("all"),
            Behaviour("any", fuzziness=Fuzziness()),
            Behaviour("phrase"),
        ],
    )
    def test_a_plain_arm_runs_only_fuzzy_all_words(self, behaviour: Behaviour) -> None:
        query = SearchQuery("chemcial wepons", behaviour)

        with pytest.raises(ValueError):
            ParadeDB(stopword_tokens, stopword_tokens).fuzzy_plain_block(query)
        with pytest.raises(ValueError):
            query_adapters.elasticsearch_fuzzy_plain(query)

    def test_postgres_engines_expand_the_words_as_typed(
        self, suites: dict[str, dict]
    ) -> None:
        for engine in ("pg-fuzzy", "tiger-fuzzy"):
            block = engine_block(suites["fuzzy"], "typo-hurricane-harvey", engine)

            assert "fuzzy_" in block["query"]
            assert block["params"]["terms"] == "hurricane harvy"

    def test_the_exact_engines_run_the_same_words_without_fuzziness(
        self, suites: dict[str, dict]
    ) -> None:
        assert (
            "fuzzy"
            not in engine_block(suites["fuzzy"], "typo-hurricane-harvey", "paradedb")[
                "query"
            ]
        )
        assert (
            "fuzziness"
            not in engine_block(
                suites["fuzzy"], "typo-hurricane-harvey", "elasticsearch"
            )["query"]
        )
        spelled = engine_block(
            suites["fuzzy"], "typo-hurricane-harvey", "pg-gin-spelled"
        )
        assert spelled["params"]["terms"] == "hurricane harvey"


class TestHybrid:
    def test_questions_and_descriptions_match_any_word_and_keywords_all(
        self, suites: dict[str, dict]
    ) -> None:
        matches = {
            q["category"]: q["behaviour"]["match"]
            for q in suites["semantic-hybrid"]["queries"]
        }

        assert matches == {"keyword": "all", "question": "any", "descriptive": "any"}

    def test_each_fusions_keyword_leg_matches_like_its_keyword_engine(
        self, suites: dict[str, dict]
    ) -> None:
        suite = suites["semantic-hybrid"]
        keyword = engine_block(suite, "kw-world-cup-russia", "paradedb")
        fusion = engine_block(suite, "kw-world-cup-russia", "paradedb-rrf")

        keyword_where = conjuncts(keyword["query"])
        fusion_where = conjuncts(fusion["query"].split("vector AS (", 1)[0])
        assert fusion_where[0].startswith(keyword_where[0])
        assert len(fusion_where) == len(keyword_where)
        assert {k: v for k, v in keyword["params"].items() if k != "limit"} == fusion[
            "params"
        ]
        assert (
            "plainto_tsquery('english', $1)"
            in engine_block(suite, "kw-world-cup-russia", "pg-rrf")["query"]
        )
        assert (
            "plainto_tsquery('english', $1)"
            in engine_block(suite, "kw-world-cup-russia", "tiger-rrf")["query"]
        )
        for query_id in ("kw-world-cup-russia", "q-venezuela-economy"):
            linear = json.loads(
                engine_block(suite, query_id, "es-linear")["query"]
                .replace('"{{terms}}"', '"TERMS"')
                .replace("{{#toJson}}query_vector{{/toJson}}", "[]")
            )
            assert linear["query"] == es_query(suite, query_id, "elasticsearch")

    def test_an_any_word_fusion_ranks_any_word_in_its_keyword_leg(
        self, suites: dict[str, dict]
    ) -> None:
        suite = suites["semantic-hybrid"]

        assert (
            "' & ', ' | '"
            in engine_block(suite, "q-venezuela-economy", "pg-rrf")["query"]
        )
        assert (
            "WHERE search_text @@"
            not in engine_block(suite, "q-venezuela-economy", "tiger-rrf")["query"]
        )
        assert (
            "|||" in engine_block(suite, "q-venezuela-economy", "paradedb-rrf")["query"]
        )


class TestAnyWord:
    QUERY = SearchQuery("solar power cost", Behaviour("any"))

    def test_postgres_engines_or_the_lexemes(self) -> None:
        native = query_adapters.native(self.QUERY)
        tiger = query_adapters.tiger(self.QUERY)

        assert isinstance(native, TemplateBlock)
        assert "' & ', ' | '" in native.template.query
        assert isinstance(tiger, TemplateBlock)
        assert "WHERE" not in tiger.template.query

    def test_paradedb_and_elasticsearch_take_any_word(self) -> None:
        paradedb = ParadeDB(stopword_tokens).block(self.QUERY)
        elasticsearch = query_adapters.elasticsearch(self.QUERY)

        assert isinstance(paradedb, TemplateBlock)
        assert paradedb.template.query.count("|||") == 3
        assert isinstance(elasticsearch, TemplateBlock)
        query = json.loads(
            elasticsearch.template.query.replace('"{{terms}}"', '"TERMS"')
        )["query"]
        assert query == {
            "combined_fields": {
                "query": "TERMS",
                "fields": ARTICLE_FIELDS,
                "operator": "or",
            }
        }

    def test_fuzzy_any_word_ors_every_clause(self) -> None:
        query = SearchQuery("harvy hurricane", Behaviour("any", fuzziness=Fuzziness()))

        block = ParadeDB(stopword_tokens).block(query)

        assert isinstance(block, InlineBlock)
        assert len(conjuncts(block.query)) == 1
        assert block.query.count(" OR ") == 5


@pytest.mark.parametrize(
    "behaviour",
    [
        Behaviour("phrase", slop=2),
        Behaviour("all", fields={"content": 1}),
        Behaviour("all", fuzziness=Fuzziness(swap_cost=2)),
    ],
)
def test_a_behaviour_no_engine_implements_alike_is_refused(
    behaviour: Behaviour,
) -> None:
    with pytest.raises(ValueError):
        query_adapters.native(SearchQuery("travel ban", behaviour))


def test_native_ranks_title_description_and_content_at_three_two_one() -> None:
    weights = {}
    for block in (
        query_adapters.native(SearchQuery("climate change", Behaviour(m)))
        for m in ("all", "any")
    ):
        assert isinstance(block, TemplateBlock)
        weights[block.template.id] = re.search(
            r"ts_rank\('\{([^}]*)\}'", block.template.query
        ).group(1)

    for listed in weights.values():
        _, c, b, a = (float(w) for w in listed.split(","))
        assert (a / c, b / c) == pytest.approx((3, 2))


def test_title_only_behaviour_is_the_title_field() -> None:
    assert Behaviour("all", fields=TITLE).title_only
