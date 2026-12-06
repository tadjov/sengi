import pytest
import yaml
from query_adapters import Behaviour, InlineBlock
from suite_yaml import Origin, SuiteQuery, render_suite


def rendered_query(**fields: Origin) -> dict:
    query = SuiteQuery(
        id="q1",
        text="climate summit",
        description="A keyword query",
        category="keyword",
        behaviour=Behaviour(match="all"),
        engines=[("pg-gin", InlineBlock(query="SELECT id FROM articles"))],
        narrative="Relevant articles report on a climate summit.",
        **fields,
    )
    suite = yaml.safe_load(render_suite(header="schema_version: 1", queries=[query]))
    return suite["queries"][0]


def test_an_orcas_query_is_written_with_its_origin() -> None:
    assert rendered_query(origin="orcas")["origin"] == "orcas"


@pytest.mark.parametrize("fields", [{}, {"origin": "editorial"}])
def test_an_editorial_query_is_written_without_an_origin(
    fields: dict[str, Origin],
) -> None:
    assert "origin" not in rendered_query(**fields)
