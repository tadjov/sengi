-- Writes the duplicate groups novelty nDCG@10 counts copies by: one story syndicated on several
-- sites, read as articles that share their title and body, both non-empty after whitespace is
-- collapsed, on two or more publisher domains. One "id<TAB>group" line per article in a group of
-- two or more; the group is its members' smallest id. An article in no group is left out, and
-- bench scores it as a group of its own.
--
--   duckdb -bail -f scripts/cc_news_syndication_groups.sql
--
-- CANONICAL (default datasets/cc-news/canonical/v1) is the package to read, OUTPUT (default
-- datasets/cc-news/syndication-groups.tsv) the file to write; a spec names it under
-- metrics.duplicate_groups.
SET VARIABLE canonical = coalesce(nullif(getenv('CANONICAL'), ''), 'datasets/cc-news/canonical/v1');
SET VARIABLE output = coalesce(nullif(getenv('OUTPUT'), ''), 'datasets/cc-news/syndication-groups.tsv');

-- Go's whitespace collapse: trimmed, each run of unicode.IsSpace runes as one space.
CREATE MACRO collapse(x) AS trim(regexp_replace(x, '[\t\n\x0B\f\r \x{85}\x{A0}\x{1680}\x{2000}-\x{200A}\x{2028}\x{2029}\x{202F}\x{205F}\x{3000}]+', ' ', 'g'), ' ');

CREATE TEMP TABLE keyed AS
SELECT id, publisherDomain AS domain, collapse(title) AS title_key, collapse(content) AS body_key
FROM read_parquet(getvariable('canonical') || '/articles.parquet')
WHERE nullif(collapse(title), '') IS NOT NULL AND nullif(collapse(content), '') IS NOT NULL;

CREATE TEMP TABLE syndicated AS
SELECT title_key, body_key, min(id) AS group_id
FROM keyed
GROUP BY title_key, body_key
HAVING count(*) >= 2 AND count(DISTINCT domain) >= 2;

COPY (
    SELECT k.id, s.group_id
    FROM keyed k JOIN syndicated s USING (title_key, body_key)
    ORDER BY s.group_id, k.id
) TO (getvariable('output')) (FORMAT csv, DELIMITER '\t', HEADER false);

SELECT count(*) AS groups, sum(members) AS articles
FROM (SELECT count(*) AS members FROM keyed JOIN syndicated USING (title_key, body_key) GROUP BY group_id);
