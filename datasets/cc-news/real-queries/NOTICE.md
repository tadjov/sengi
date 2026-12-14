# Notice: ORCAS query strings

The query strings in `orcas-draw.yaml` come from ORCAS, the click log released with the TREC Deep Learning Track:

> Nick Craswell, Daniel Campos, Bhaskar Mitra, Emine Yilmaz and Bodo Billerbeck. 2020. ORCAS: 18 Million Clicked Query-Document Pairs for Analyzing Search. In Proceedings of CIKM 2020. arXiv:2006.05324.

They fall under the MS MARCO and ORCAS terms (https://microsoft.github.io/msmarco/ORCAS.html): for non-commercial research purposes only.

These query strings are not covered by this repository's Apache-2.0 license. Anyone reusing them takes them under the ORCAS terms and cites the paper above.

Everything else in `orcas-draw.yaml` (the counts, topic words and intended spellings) is this project's work, drawn by `scripts/cc_news_orcas_draw.py`. The ORCAS click file itself is not in this repository.
