"""Writes a bench suite.yaml from queries whose engine blocks the adapters built."""

import json
import textwrap
from collections.abc import Mapping, Sequence
from dataclasses import dataclass

from query_adapters import Behaviour, Block, Param, Template, TemplateBlock


@dataclass(frozen=True, slots=True)
class SuiteQuery:
    id: str
    text: str
    description: str
    category: str
    behaviour: Behaviour
    engines: Sequence[tuple[str, Block]]


def render_suite(*, header: str, queries: Sequence[SuiteQuery]) -> str:
    """The suite: its header, every template a query uses in order of first use, then
    the queries. Two templates under one id fail, since a block would run the other."""
    templates: dict[str, Template] = {}
    for query in queries:
        for _, block in query.engines:
            if isinstance(block, TemplateBlock):
                known = templates.setdefault(block.template.id, block.template)
                if known != block.template:
                    raise ValueError(f"two templates are named {block.template.id}")
    sections = [
        header,
        "templates:\n" + "\n".join(_template(t) for t in templates.values()),
    ]
    sections.append("queries:\n" + "\n\n".join(_query(q) for q in queries) + "\n")
    return "\n".join(sections)


def _template(template: Template) -> str:
    lines = [
        f"  # {line}"
        for line in textwrap.wrap(" ".join(template.note.split()), width=86)
    ]
    lines += [
        f"  - id: {template.id}",
        f"    args: [{', '.join(template.args)}]",
        "    query: |",
    ]
    lines += [f"      {line}" for line in template.query.splitlines()]
    return "\n".join(lines) + "\n"


def _query(query: SuiteQuery) -> str:
    lines = [
        f"  - id: {query.id}",
        f"    text: {json.dumps(query.text)}",
        f"    description: {json.dumps(query.description)}",
        f"    category: {query.category}",
        f"    behaviour: {query.behaviour.as_yaml()}",
        "    engines:",
    ]
    for name, block in query.engines:
        lines += _block(name, block)
    return "\n".join(lines)


def _block(name: str, block: Block) -> list[str]:
    if isinstance(block, TemplateBlock):
        lines = [f"      {name}:", f"        template: {block.template.id}"]
    elif not block.args:
        return [f"      {name}: |"] + [
            f"        {line}" for line in block.query.splitlines()
        ]
    else:
        lines = [f"      {name}:", "        query: |"]
        lines += [f"          {line}" for line in block.query.splitlines()]
        lines.append(f"        args: [{', '.join(block.args)}]")
    if block.params:
        lines.append(f"        params: {_params(block.params)}")
    return lines


def _params(params: Mapping[str, Param]) -> str:
    return (
        "{ "
        + ", ".join(f"{key}: {json.dumps(value)}" for key, value in params.items())
        + " }"
    )
